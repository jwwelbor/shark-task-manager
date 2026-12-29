//go:build sqld

package db

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sqldStepRunSeed struct {
	entityType     models.EntityType
	entityKey      string
	step           string
	attempt        int
	launcher       string
	requestedModel string
	reportedModel  string
	result         models.StepRunResult
}

// TC-19b: Schema 38 Turso / sqld dual-backend fresh vs upgraded v37->v38 parity
// and steprun.Repository CRUD, batched ListAuthorsForHierarchy, guarded transitions,
// CHECK constraints, and cascade deletes over real sqld.
func TestSQLD_TC19b_SchemaV38StepRunsParityAndCRUD(t *testing.T) {
	freshDB := startEphemeralSQLD(t)
	require.NoError(t, ApplySchemaAndMigrations(freshDB))
	freshEntries := readSQLiteMasterEntries(t, freshDB)
	assertV38StepRunsShape(t, freshDB, freshEntries)

	upgradedDB := startEphemeralSQLD(t)
	seedPopulatedV37Fixture(t, upgradedDB)
	require.NoError(t, ApplySchemaAndMigrations(upgradedDB))
	upgradedEntries := readSQLiteMasterEntries(t, upgradedDB)
	assertMasterParity(t, freshEntries, upgradedEntries)
	assertV38StepRunsShape(t, upgradedDB, upgradedEntries)
	assertIntegrityAndFKClean(t, upgradedDB)

	t.Run("fresh_v38", func(t *testing.T) {
		verifySQLDStepRunSuite(t, freshDB)
	})
	t.Run("upgraded_v37_to_v38", func(t *testing.T) {
		verifySQLDStepRunSuite(t, upgradedDB)
	})
}

func verifySQLDStepRunSuite(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	ctx := context.Background()
	repo := steprun.NewRepository(dbconn.NewDB(sqlDB))

	taskID := verifySQLDStepRunCRUD(t, ctx, sqlDB, repo)
	verifySQLDStepRunHierarchyAuthors(t, ctx, sqlDB, repo)
	verifySQLDStepRunSessionAndCascade(t, ctx, sqlDB, repo, taskID)
}

func verifySQLDStepRunCRUD(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) int64 {
	t.Helper()
	taskID := seedSQLDTask(t, sqlDB)
	tokens := 128
	id1, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E01-F01-001", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", ModelClass: "balanced",
		RouteSource: "workflow_step", RecordedBy: models.StepRunRecordedByRun,
		Result: models.StepRunResultRunning, Independence: models.StepRunIndependenceNotRequired,
	})
	require.NoError(t, err)

	ok, err := repo.Finish(ctx, id1, models.StepRunResultSucceeded, "", &tokens, "claude-sonnet-4-6")
	require.NoError(t, err)
	assert.True(t, ok)

	// Guarded no-op on already-terminal row over sqld.
	okAgain, err := repo.Finish(ctx, id1, models.StepRunResultPartwayFailed, "unrecognized", nil, "")
	require.NoError(t, err)
	assert.False(t, okAgain)

	got, err := repo.GetByID(ctx, id1)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultSucceeded, got.Result)
	assert.Equal(t, "claude-sonnet-4-6", got.ReportedModel)
	require.NotNil(t, got.OutputTokens)
	assert.Equal(t, 128, *got.OutputTokens)
	assert.NotNil(t, got.EndedAt)
	return taskID
}

func verifySQLDStepRunHierarchyAuthors(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	seedSQLDHierarchyFixture(t, ctx, sqlDB, repo)

	// 1. Feature-scoped query returns exact 3 included rows (running, succeeded,
	// partway_failed) and excludes prework_failed, other steps, sibling features,
	// and other epics.
	featAuthors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "E46-F01", []string{"task.development"})
	require.NoError(t, err)
	assertSQLDAuthorsExact(t, featAuthors, []string{
		"task:T-E46-F01-001:development:claude:sonnet:",
		"task:T-E46-F01-002:development:claude:sonnet:claude-sonnet-4-6",
		"task:T-E46-F01-003:development:codex:gpt-5.3-codex:",
	})

	// 2. Epic-scoped multi-level UNION ALL query returns exact feature + task
	// authors under E46 and excludes other epics, other steps, and prework_failed.
	epicAuthors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeEpic, "E46", []string{"feature.specification", "task.development"})
	require.NoError(t, err)
	assertSQLDAuthorsExact(t, epicAuthors, []string{
		"feature:E46-F01:specification:claude:opus:claude-opus-4-6",
		"task:T-E46-F01-001:development:claude:sonnet:",
		"task:T-E46-F01-002:development:claude:sonnet:claude-sonnet-4-6",
		"task:T-E46-F01-003:development:codex:gpt-5.3-codex:",
		"task:T-E46-F02-001:development:codex:gpt-5.3-codex:",
	})

	// 3. Self-level query with lowercase key verifies canonical uppercase seek
	// and prework_failed exclusion on root entity over sqld.
	selfAuthors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "e46-f01", []string{"feature.specification"})
	require.NoError(t, err)
	assertSQLDAuthorsExact(t, selfAuthors, []string{
		"feature:E46-F01:specification:claude:opus:claude-opus-4-6",
	})
}

func seedSQLDHierarchyFixture(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	insertSQLDHierarchyEntities(t, ctx, sqlDB)
	seeds := []sqldStepRunSeed{
		// Target feature E46-F01: succeeded + prework_failed on feature.specification.
		{models.EntityTypeFeature, "E46-F01", "specification", 1, "agy", "gemini-4-neon", "", models.StepRunResultPreworkFailed},
		{models.EntityTypeFeature, "E46-F01", "specification", 2, "claude", "opus", "claude-opus-4-6", models.StepRunResultSucceeded},
		// Target feature E46-F01 child tasks: running, succeeded, partway_failed, prework_failed, plus another step.
		{models.EntityTypeTask, "T-E46-F01-001", "development", 1, "claude", "sonnet", "", models.StepRunResultRunning},
		{models.EntityTypeTask, "T-E46-F01-002", "development", 1, "claude", "sonnet", "claude-sonnet-4-6", models.StepRunResultSucceeded},
		{models.EntityTypeTask, "T-E46-F01-003", "development", 1, "codex", "gpt-5.3-codex", "", models.StepRunResultPartwayFailed},
		{models.EntityTypeTask, "T-E46-F01-004", "development", 1, "agy", "gemini-4-neon", "", models.StepRunResultPreworkFailed},
		{models.EntityTypeTask, "T-E46-F01-002", "code_review", 1, "agy", "claude-opus-5-5", "claude-opus-5-5", models.StepRunResultSucceeded},
		// Sibling feature E46-F02 under same epic E46.
		{models.EntityTypeFeature, "E46-F02", "specification", 1, "claude", "opus", "", models.StepRunResultPreworkFailed},
		{models.EntityTypeTask, "T-E46-F02-001", "development", 1, "codex", "gpt-5.3-codex", "", models.StepRunResultSucceeded},
		// Unrelated epic E47 and feature/task (must be excluded from E46 & E46-F01).
		{models.EntityTypeFeature, "E47-F01", "specification", 1, "claude", "opus", "claude-opus-4-6", models.StepRunResultSucceeded},
		{models.EntityTypeTask, "T-E47-F01-001", "development", 1, "claude", "sonnet", "claude-sonnet-4-6", models.StepRunResultSucceeded},
	}
	for _, s := range seeds {
		insertSQLDStepRunSeed(t, ctx, repo, s)
	}
}

func insertSQLDHierarchyEntities(t *testing.T, ctx context.Context, sqlDB *sql.DB) {
	t.Helper()
	e46 := insertSQLDEpic(t, ctx, sqlDB, "E46")
	f461 := insertSQLDFeature(t, ctx, sqlDB, e46, "E46-F01")
	f462 := insertSQLDFeature(t, ctx, sqlDB, e46, "E46-F02")
	for _, k := range []string{"T-E46-F01-001", "T-E46-F01-002", "T-E46-F01-003", "T-E46-F01-004"} {
		insertSQLDTaskRow(t, ctx, sqlDB, f461, k)
	}
	insertSQLDTaskRow(t, ctx, sqlDB, f462, "T-E46-F02-001")

	e47 := insertSQLDEpic(t, ctx, sqlDB, "E47")
	f471 := insertSQLDFeature(t, ctx, sqlDB, e47, "E47-F01")
	insertSQLDTaskRow(t, ctx, sqlDB, f471, "T-E47-F01-001")
}

func insertSQLDEpic(t *testing.T, ctx context.Context, sqlDB *sql.DB, key string) int64 {
	t.Helper()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES (?, ?, 'active', 'medium')`, key, "Epic "+key)
	require.NoError(t, err)
	id, err := res.LastInsertId()
	require.NoError(t, err)
	return id
}

func insertSQLDFeature(t *testing.T, ctx context.Context, sqlDB *sql.DB, epicID int64, key string) int64 {
	t.Helper()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, ?, ?, 'active')`, epicID, key, "Feature "+key)
	require.NoError(t, err)
	id, err := res.LastInsertId()
	require.NoError(t, err)
	return id
}

func insertSQLDTaskRow(t *testing.T, ctx context.Context, sqlDB *sql.DB, featureID int64, key string) {
	t.Helper()
	_, err := sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, ?, ?, 'development')`, featureID, key, "Task "+key)
	require.NoError(t, err)
}

func insertSQLDStepRunSeed(t *testing.T, ctx context.Context, repo *steprun.Repository, s sqldStepRunSeed) {
	t.Helper()
	id, err := repo.Insert(ctx, &models.StepRun{
		EntityType: s.entityType, EntityKey: s.entityKey, Step: s.step, Attempt: s.attempt,
		Launcher: s.launcher, RequestedModel: s.requestedModel, ModelClass: "balanced",
		RouteSource: "workflow_step", RecordedBy: models.StepRunRecordedByRun,
		Result: models.StepRunResultRunning, Independence: models.StepRunIndependenceNotRequired,
	})
	require.NoError(t, err)
	if s.result == models.StepRunResultRunning {
		return
	}
	ok, err := repo.Finish(ctx, id, s.result, "", nil, s.reportedModel)
	require.NoError(t, err)
	require.True(t, ok)
}

func assertSQLDAuthorsExact(t *testing.T, got []routing.Author, want []string) {
	t.Helper()
	actual := make([]string, len(got))
	for i, a := range got {
		actual[i] = fmt.Sprintf("%s:%s:%s:%s:%s:%s", a.EntityType, a.EntityKey, a.Step, a.Launcher, a.RequestedModel, a.ReportedModel)
	}
	assert.ElementsMatch(t, want, actual)
}

func verifySQLDStepRunSessionAndCascade(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository, taskID int64) {
	t.Helper()
	id2 := verifySQLDStepRunSessionIsolation(t, ctx, repo)
	verifySQLDStepRunCheckAndCascade(t, ctx, sqlDB, repo, taskID, id2)
}

func verifySQLDStepRunSessionIsolation(t *testing.T, ctx context.Context, repo *steprun.Repository) int64 {
	t.Helper()
	id2, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E01-F01-001", Step: "development",
		Attempt: 2, Launcher: "claude", RequestedModel: "sonnet", RouteSource: "flag",
		RecordedBy: models.StepRunRecordedByClaim, SessionID: "sqld-sess-1",
		Result: models.StepRunResultRunning, Independence: models.StepRunIndependenceNotRequired,
	})
	require.NoError(t, err)

	idOther, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E01-F01-002", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", RouteSource: "flag",
		RecordedBy: models.StepRunRecordedByClaim, SessionID: "sqld-sess-1",
		Result: models.StepRunResultRunning, Independence: models.StepRunIndependenceNotRequired,
	})
	require.NoError(t, err)

	n, err := repo.FinishBySession(ctx, models.EntityTypeTask, "T-E01-F01-001", "sqld-sess-1", steprun.OutcomeRouteUnavailable)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	got2, err := repo.GetByID(ctx, id2)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultPreworkFailed, got2.Result)
	gotOther, err := repo.GetByID(ctx, idOther)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultRunning, gotOther.Result)
	return id2
}

func verifySQLDStepRunCheckAndCascade(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository, taskID, id2 int64) {
	t.Helper()
	// CHECK constraint enforced over sqld.
	_, err := sqlDB.ExecContext(ctx, `UPDATE step_runs SET result = 'bogus' WHERE id = ?`, id2)
	require.Error(t, err)

	// Cascade delete trigger removes step_runs rows on task delete over sqld.
	_, err = sqlDB.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, taskID)
	require.NoError(t, err)
	var rem int
	require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM step_runs WHERE entity_type='task' AND entity_key='T-E01-F01-001'`).Scan(&rem))
	assert.Equal(t, 0, rem)

	// Deleting a hierarchy task cascades its step_runs row so ListAuthorsForHierarchy drops it.
	_, err = sqlDB.ExecContext(ctx, `DELETE FROM tasks WHERE key = 'T-E46-F01-001'`)
	require.NoError(t, err)
	afterDel, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "E46-F01", []string{"task.development"})
	require.NoError(t, err)
	assertSQLDAuthorsExact(t, afterDel, []string{
		"task:T-E46-F01-002:development:claude:sonnet:claude-sonnet-4-6",
		"task:T-E46-F01-003:development:codex:gpt-5.3-codex:",
	})
}
