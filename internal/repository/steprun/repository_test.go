package steprun

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var checkResultValuesRE = regexp.MustCompile(`CHECK\s*\(\s*result\s+IN\s*\(([^)]+)\)\s*\)`)

func openTestRepo(t *testing.T) (*sql.DB, *Repository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "steprun.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, NewRepository(dbconn.NewDB(sqlDB))
}

func newRunningStepRun(entityKey, sessionID string, recordedBy models.StepRunRecordedBy, attempt int) *models.StepRun {
	return &models.StepRun{
		EntityType:     models.EntityTypeTask,
		EntityKey:      entityKey,
		Step:           "development",
		Attempt:        attempt,
		Launcher:       "claude",
		RequestedModel: "sonnet",
		ModelClass:     "balanced",
		RouteSource:    "workflow_step",
		RecordedBy:     recordedBy,
		SessionID:      sessionID,
		RunID:          "run-1",
		Result:         models.StepRunResultRunning,
		Independence:   models.StepRunIndependenceNotRequired,
		StartedAt:      time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
	}
}

func intPtr(v int) *int { return &v }

// TC-SR-01: All values & legal transitions for step_runs.result (Insert, Finish, FinishBySession).
func TestTCSR01_StepRunLegalTransitions(t *testing.T) {
	ctx := context.Background()
	_, repo := openTestRepo(t)

	ids := make([]int64, 5)
	rows := []*models.StepRun{
		newRunningStepRun("T-E07-F46-001", "", models.StepRunRecordedByRun, 1),
		newRunningStepRun("T-E07-F46-002", "", models.StepRunRecordedByRun, 1),
		newRunningStepRun("T-E07-F46-003", "", models.StepRunRecordedByRun, 1),
		newRunningStepRun("T-E07-F46-004", "sess-ok", models.StepRunRecordedByClaim, 1),
		newRunningStepRun("T-E07-F46-005", "sess-unavail", models.StepRunRecordedByClaim, 1),
	}
	for i, sr := range rows {
		id, err := repo.Insert(ctx, sr)
		require.NoError(t, err, "insert row %d", i+1)
		require.Greater(t, id, int64(0))
		ids[i] = id

		got, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, models.StepRunResultRunning, got.Result)
		assert.Nil(t, got.EndedAt, "ended_at MUST remain NULL while result='running'")
	}

	assertFinishTransition(t, ctx, repo, ids[0], models.StepRunResultSucceeded, "", intPtr(420), "claude-sonnet-4-6")
	assertFinishTransition(t, ctx, repo, ids[1], models.StepRunResultPreworkFailed, "quota_exhausted", intPtr(0), "")
	assertFinishTransition(t, ctx, repo, ids[2], models.StepRunResultPartwayFailed, "unrecognized", nil, "")

	n1, err := repo.FinishBySession(ctx, models.EntityTypeTask, "T-E07-F46-004", "sess-ok", "completed")
	require.NoError(t, err)
	assert.Equal(t, int64(1), n1)
	assertRowClosedState(t, ctx, repo, ids[3], models.StepRunResultSucceeded)

	n2, err := repo.FinishBySession(ctx, models.EntityTypeTask, "T-E07-F46-005", "sess-unavail", "route_unavailable")
	require.NoError(t, err)
	assert.Equal(t, int64(1), n2)
	assertRowClosedState(t, ctx, repo, ids[4], models.StepRunResultPreworkFailed)
}

func assertFinishTransition(
	t *testing.T,
	ctx context.Context,
	repo *Repository,
	id int64,
	wantResult models.StepRunResult,
	failureClass string,
	tokens *int,
	reportedModel string,
) {
	t.Helper()
	updated, err := repo.Finish(ctx, id, wantResult, failureClass, tokens, reportedModel)
	require.NoError(t, err)
	assert.True(t, updated)

	got, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, wantResult, got.Result)
	assert.Equal(t, failureClass, got.FailureClass)
	assert.Equal(t, reportedModel, got.ReportedModel)
	assert.Equal(t, tokens, got.OutputTokens)
	assert.NotNil(t, got.EndedAt, "ended_at must be set on terminal transition")
}

func assertRowClosedState(t *testing.T, ctx context.Context, repo *Repository, id int64, want models.StepRunResult) {
	t.Helper()
	got, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, want, got.Result)
	assert.NotNil(t, got.EndedAt)
}

// TC-SR-01 negative: running row with non-nil EndedAt is rejected; FinishBySession
// never touches run-recorded rows sharing a session_id.
func TestTCSR01_RunningEndedAtRejectedAndSessionIsolation(t *testing.T) {
	ctx := context.Background()
	_, repo := openTestRepo(t)

	now := time.Now().UTC()
	bad := newRunningStepRun("T-E07-F46-010", "", models.StepRunRecordedByRun, 1)
	bad.EndedAt = &now
	_, err := repo.Insert(ctx, bad)
	require.Error(t, err, "running row with non-nil EndedAt must be rejected")

	runRow := newRunningStepRun("T-E07-F46-011", "shared-sess", models.StepRunRecordedByRun, 1)
	runID, err := repo.Insert(ctx, runRow)
	require.NoError(t, err)

	claimRow := newRunningStepRun("T-E07-F46-011", "shared-sess", models.StepRunRecordedByClaim, 2)
	claimID, err := repo.Insert(ctx, claimRow)
	require.NoError(t, err)

	closed, err := repo.FinishBySession(ctx, models.EntityTypeTask, "T-E07-F46-011", "shared-sess", "completed")
	require.NoError(t, err)
	assert.Equal(t, int64(1), closed, "only claim-recorded row should close")

	gotRun, err := repo.GetByID(ctx, runID)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultRunning, gotRun.Result)
	assert.Nil(t, gotRun.EndedAt)

	assertRowClosedState(t, ctx, repo, claimID, models.StepRunResultSucceeded)
}

// TC-SR-01 entity-scope isolation: FinishBySession must match entity_type,
// canonical entity_key, and session_id so two entities sharing a session never
// close each other's step_runs rows.
func TestTCSR01_FinishBySessionScopesToEntity(t *testing.T) {
	ctx := context.Background()
	_, repo := openTestRepo(t)

	idTaskA, err := repo.Insert(ctx, newRunningStepRun("T-E07-F46-012", "sess-shared", models.StepRunRecordedByClaim, 1))
	require.NoError(t, err)
	idTaskB, err := repo.Insert(ctx, newRunningStepRun("T-E07-F46-013", "sess-shared", models.StepRunRecordedByClaim, 1))
	require.NoError(t, err)
	featRow := newRunningStepRun("E07-F46", "sess-shared", models.StepRunRecordedByClaim, 1)
	featRow.EntityType = models.EntityTypeFeature
	idFeat, err := repo.Insert(ctx, featRow)
	require.NoError(t, err)

	// Lowercase key is normalized; only task A closes as prework_failed.
	closed, err := repo.FinishBySession(ctx, models.EntityTypeTask, "t-e07-f46-012", "sess-shared", OutcomeRouteUnavailable)
	require.NoError(t, err)
	assert.Equal(t, int64(1), closed)
	assertRowClosedState(t, ctx, repo, idTaskA, models.StepRunResultPreworkFailed)

	gotB, err := repo.GetByID(ctx, idTaskB)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultRunning, gotB.Result, "sibling task sharing session must remain running")
	gotFeat, err := repo.GetByID(ctx, idFeat)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultRunning, gotFeat.Result, "other entity type sharing session must remain running")

	closed, err = repo.FinishBySession(ctx, models.EntityTypeTask, "T-E07-F46-013", "sess-shared", "completed")
	require.NoError(t, err)
	assert.Equal(t, int64(1), closed)
	assertRowClosedState(t, ctx, repo, idTaskB, models.StepRunResultSucceeded)
	assertRowClosedState(t, ctx, repo, idTaskA, models.StepRunResultPreworkFailed)
}

// TC-SR-02: Invalid transitions, guarded terminal immutability + DEBUG log,
// CHECK constraint enforcement, and attempt-2 insert without reopening row 1.
func TestTCSR02_InvalidTransitionsAndTerminalImmutability(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openTestRepo(t)

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	terminals := []struct {
		result       models.StepRunResult
		failureClass string
		tryNext      models.StepRunResult
	}{
		{models.StepRunResultSucceeded, "", models.StepRunResultPartwayFailed},
		{models.StepRunResultPreworkFailed, "quota_exhausted", models.StepRunResultSucceeded},
		{models.StepRunResultPartwayFailed, "unrecognized", models.StepRunResultSucceeded},
	}

	for i, tc := range terminals {
		id, err := repo.Insert(ctx, newRunningStepRun("T-E07-F46-020", "", models.StepRunRecordedByRun, i+1))
		require.NoError(t, err)
		ok, err := repo.Finish(ctx, id, tc.result, tc.failureClass, intPtr(0), "claude-sonnet-4-6")
		require.NoError(t, err)
		require.True(t, ok)

		before, err := repo.GetByID(ctx, id)
		require.NoError(t, err)

		// Attempt guarded transition to another terminal value -> 0-row no-op + DEBUG log.
		updated, err := repo.Finish(ctx, id, tc.tryNext, "other", intPtr(99), "other-model")
		require.NoError(t, err)
		assert.False(t, updated, "terminal row %s must not transition to %s", tc.result, tc.tryNext)

		// Attempt transition back to running -> rejected.
		updatedRun, err := repo.Finish(ctx, id, models.StepRunResultRunning, "", nil, "")
		require.Error(t, err)
		assert.False(t, updatedRun)

		after, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, before.Result, after.Result)
		assert.Equal(t, before.FailureClass, after.FailureClass)
		assert.Equal(t, before.EndedAt, after.EndedAt)
	}
	assert.Contains(t, logBuf.String(), "level=DEBUG", "guarded 0-row finish must log at DEBUG level")

	assertCheckConstraintAndRetryRow(t, ctx, sqlDB, repo)
}

func assertCheckConstraintAndRetryRow(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *Repository) {
	t.Helper()
	// Invalid Insert values rejected.
	for _, badResult := range []models.StepRunResult{"invalid_state", ""} {
		sr := newRunningStepRun("T-E07-F46-021", "", models.StepRunRecordedByRun, 1)
		sr.Result = badResult
		_, err := repo.Insert(ctx, sr)
		require.Error(t, err, "Insert with result=%q must fail", badResult)
	}

	// Raw SQL INSERT and UPDATE with invalid states rejected by SQLite CHECK constraint.
	id, err := repo.Insert(ctx, newRunningStepRun("T-E07-F46-022", "", models.StepRunRecordedByRun, 1))
	require.NoError(t, err)
	for _, bad := range []string{"invalid_state", ""} {
		_, err := sqlDB.ExecContext(ctx, `UPDATE step_runs SET result = ? WHERE id = ?`, bad, id)
		require.Error(t, err, "SQLite CHECK must reject UPDATE result=%q", bad)
		_, err = sqlDB.ExecContext(ctx,
			`INSERT INTO step_runs (entity_type, entity_key, step, attempt, launcher, route_source, recorded_by, result) VALUES ('task','T-X','dev',1,'claude','flag','run',?)`,
			bad,
		)
		require.Error(t, err, "SQLite CHECK must reject INSERT result=%q", bad)
	}

	// Fallback/rerun inserts attempt 2 without reopening row 1.
	updated, err := repo.Finish(ctx, id, models.StepRunResultPreworkFailed, "quota_exhausted", intPtr(0), "")
	require.NoError(t, err)
	require.True(t, updated)

	id2, err := repo.Insert(ctx, newRunningStepRun("T-E07-F46-022", "", models.StepRunRecordedByRun, 2))
	require.NoError(t, err)
	assert.NotEqual(t, id, id2)
	row1, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	row2, err := repo.GetByID(ctx, id2)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultPreworkFailed, row1.Result)
	assert.Equal(t, 2, row2.Attempt)
	assert.Equal(t, models.StepRunResultRunning, row2.Result)
}

// TC-SR-03 (P1 exhaustiveness guard): AllStepRunResults, live CHECK DDL, and
// StepRunAuthorClassification match with no catch-all.
func TestTCSR03_StateAdditionExhaustivenessGuard(t *testing.T) {
	sqlDB, _ := openTestRepo(t)
	var ddl string
	require.NoError(t, sqlDB.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='step_runs'`).Scan(&ddl))
	m := checkResultValuesRE.FindStringSubmatch(ddl)
	require.Len(t, m, 2)

	ddlSet := make(map[models.StepRunResult]bool)
	for _, raw := range strings.Split(m[1], ",") {
		ddlSet[models.StepRunResult(strings.Trim(strings.TrimSpace(raw), "'"))] = true
	}

	all := models.AllStepRunResults()
	modelSet := make(map[models.StepRunResult]bool, len(all))
	for _, r := range all {
		modelSet[r] = true
	}
	classMap := models.StepRunAuthorClassification()
	classSet := make(map[models.StepRunResult]bool, len(classMap))
	for r := range classMap {
		classSet[r] = true
	}

	assert.Equal(t, 4, len(all))
	assert.Equal(t, modelSet, ddlSet)
	assert.Equal(t, modelSet, classSet)
	assert.False(t, models.StepRunResult("unknown_state").IsValid())
	assert.False(t, models.StepRunResultRunning.IsTerminal())
}

// Boundary & validation checks for StepRunRepository and models.StepRun.
func TestStepRunRepository_ValidationAndBoundaries(t *testing.T) {
	ctx := context.Background()
	_, repo := openTestRepo(t)

	_, err := repo.GetByID(ctx, 999999)
	require.Error(t, err)
	assert.ErrorIs(t, err, repoerr.ErrNotFound)

	_, err = repo.FinishBySession(ctx, models.EntityTypeTask, "T-E07-F46-099", "", "completed")
	require.Error(t, err, "empty session_id must be rejected")
	_, err = repo.FinishBySession(ctx, models.EntityType("bogus"), "T-E07-F46-099", "sess-1", "completed")
	require.Error(t, err, "invalid entity_type must be rejected")
	_, err = repo.FinishBySession(ctx, models.EntityTypeTask, "  ", "sess-1", "completed")
	require.Error(t, err, "empty entity_key must be rejected")

	// Canonical uppercase entity_key normalization.
	sr := newRunningStepRun("t-e07-f46-099", "", models.StepRunRecordedByRun, 1)
	id, err := repo.Insert(ctx, sr)
	require.NoError(t, err)
	got, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "T-E07-F46-099", got.EntityKey)

	invalidCases := []struct {
		name   string
		mutate func(*models.StepRun)
	}{
		{"invalid_entity_type", func(s *models.StepRun) { s.EntityType = "bogus" }},
		{"empty_entity_key", func(s *models.StepRun) { s.EntityKey = "  " }},
		{"empty_step", func(s *models.StepRun) { s.Step = "" }},
		{"zero_attempt", func(s *models.StepRun) { s.Attempt = 0 }},
		{"negative_attempt", func(s *models.StepRun) { s.Attempt = -1 }},
		{"invalid_launcher", func(s *models.StepRun) { s.Launcher = "copilot" }},
		{"invalid_model_class", func(s *models.StepRun) { s.ModelClass = "bogus" }},
		{"invalid_route_source", func(s *models.StepRun) { s.RouteSource = "unknown" }},
		{"invalid_recorded_by", func(s *models.StepRun) { s.RecordedBy = "manual" }},
		{"invalid_independence", func(s *models.StepRun) { s.Independence = "bogus" }},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			row := newRunningStepRun("T-E07-F46-100", "", models.StepRunRecordedByRun, 1)
			tc.mutate(row)
			_, insErr := repo.Insert(ctx, row)
			require.Error(t, insErr)
		})
	}
}
