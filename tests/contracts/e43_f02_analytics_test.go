package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pterm/pterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	_ "github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

func e43F02SetupCLIProject(t *testing.T) (string, *sql.DB) {
	t.Helper()
	e43F02ClearDBEnv(t)
	projectRoot := t.TempDir()
	dbPath := filepath.Join(projectRoot, "shark-tasks.db")
	cfg := `{"database":{"backend":"sqlite","url":"` + filepath.ToSlash(dbPath) + `"}}`
	require.NoError(t, os.WriteFile(filepath.Join(projectRoot, ".sharkconfig.json"), []byte(cfg), 0o644))

	sqlDB, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	prevJSON := cli.GlobalConfig.JSON
	prevCfgFile := cli.GlobalConfig.ConfigFile
	prevDBPath := cli.GlobalConfig.DBPath
	cli.GlobalConfig.JSON = false
	cli.GlobalConfig.ConfigFile = ""
	cli.GlobalConfig.DBPath = ""
	cli.ResetDB()
	cli.ResetServices()
	t.Chdir(projectRoot)
	t.Cleanup(func() {
		cli.ResetDB()
		cli.ResetServices()
		cli.GlobalConfig.JSON = prevJSON
		cli.GlobalConfig.ConfigFile = prevCfgFile
		cli.GlobalConfig.DBPath = prevDBPath
	})

	return projectRoot, sqlDB
}

func e43F02InsertEH(t *testing.T, sqlDB *sql.DB, entityType string, entityID int64, fromStatus *string, toStatus, changedAt string) {
	t.Helper()
	_, err := sqlDB.Exec(
		`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES (?, ?, ?, ?, ?)`,
		entityType, entityID, fromStatus, toStatus, changedAt,
	)
	require.NoError(t, err)
}

func e43F02StrPtr(s string) *string { return &s }

// e43F02SeedMixedSprint seeds a completed sprint spanning 2026-05-01..2026-05-10
// containing overlapping id = 1 across task (size 5), bug (size 3), change_card
// (stored as 'change' in entity_history, size 2), tech_debt (size 8), and an
// epic noise row (id = 1). Total sprint size excluding epic = 18.
func e43F02SeedMixedSprint(t *testing.T, sqlDB *sql.DB) int64 {
	t.Helper()
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)

	e43ExecID(t, sqlDB, `INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic 1', 'active', 'medium')`)
	e43ExecID(t, sqlDB, `INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feature 1', 'active')`)
	e43ExecID(t, sqlDB, `INSERT INTO tasks (id, feature_id, key, title, status, size) VALUES (1, 1, 'T-E01-F01-001', 'Task 1', 'completed', 5)`)
	e43ExecID(t, sqlDB, `INSERT INTO bugs (id, key, title, status, severity, size) VALUES (1, 'B001', 'Bug 1', 'completed', 'medium', 3)`)
	e43ExecID(t, sqlDB, `INSERT INTO change_cards (id, key, title, status, size) VALUES (1, 'CC-001', 'Change 1', 'completed', 2)`)
	e43ExecID(t, sqlDB, `INSERT INTO tech_debts (id, key, title, status, size) VALUES (1, 'TD-001', 'Tech Debt 1', 'resolved', 8)`)

	sprintID := e43ExecID(t, sqlDB,
		`INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S-MIXED', 'Mixed Sprint', 'Goal', ?, ?, 'completed', 'mixed-sprint', '')`,
		dbconn.FormatTime(start), dbconn.FormatTime(end),
	)
	for _, et := range []string{"task", "bug", "change_card", "tech_debt", "epic"} {
		e43ExecID(t, sqlDB,
			`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (?, ?, 1, ?)`,
			sprintID, et, dbconn.FormatTime(start),
		)
	}
	e43F02SeedMixedCycleTimelines(t, sqlDB, start)
	return sprintID
}

// e43F02SeedMixedCycleTimelines seeds independent overlapping id = 1 timelines
// with mixed timestamp layouts and an asymmetric collision between task's
// review->completed (May 2 00:00) and bug's development->review (May 2 00:00)
// so exact means are:
//
//	development: (1 + 3 + 5 + 7) / 4 = 4.0 days
//	review:      (2 + 4 + 6 + 8) / 4 = 5.0 days
//
// Completion timestamps fall on distinct days: May 2 (task, 5), May 3
// (tech_debt, 8), May 4 (change_card, 2), and May 5 (bug, 3).
func e43F02SeedMixedCycleTimelines(t *testing.T, sqlDB *sql.DB, start time.Time) {
	t.Helper()
	// task (id=1, size=5): NULL creation excluded; dev 1d -> review 2d -> completed (May 2 00:00).
	e43F02InsertEH(t, sqlDB, "task", 1, nil, "development", dbconn.FormatTime(start.Add(-24*time.Hour)))
	e43F02InsertEH(t, sqlDB, "task", 1, e43F02StrPtr("development"), "review", dbconn.FormatTime(start))
	e43F02InsertEH(t, sqlDB, "task", 1, e43F02StrPtr("review"), "completed", dbconn.FormatTime(start.Add(24*time.Hour)))
	e43F02InsertEH(t, sqlDB, "task", 1, e43F02StrPtr("completed"), "archived", dbconn.FormatTime(start.Add(72*time.Hour)))

	// bug (id=1, size=3): bare CURRENT_TIMESTAMP; dev 3d -> review 4d -> completed (May 5 00:00).
	// Asymmetric collision: bug's development->review shares exact instant May 2 00:00 with task's review->completed.
	e43F02InsertEH(t, sqlDB, "bug", 1, nil, "development", start.Add(-12*time.Hour).Format("2006-01-02 15:04:05"))
	e43F02InsertEH(t, sqlDB, "bug", 1, e43F02StrPtr("development"), "review", start.Add(24*time.Hour).Format("2006-01-02 15:04:05"))
	e43F02InsertEH(t, sqlDB, "bug", 1, e43F02StrPtr("review"), "completed", start.Add(96*time.Hour).Format("2006-01-02 15:04:05"))
	e43F02InsertEH(t, sqlDB, "bug", 1, e43F02StrPtr("completed"), "archived", start.Add(192*time.Hour).Format("2006-01-02 15:04:05"))

	// change (id=1, change_card size=2): legacy +0000 UTC; dev 5d -> review 6d -> completed (May 4 06:00).
	e43F02InsertEH(t, sqlDB, "change", 1, e43F02StrPtr("development"), "review", start.Add(-42*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	e43F02InsertEH(t, sqlDB, "change", 1, e43F02StrPtr("review"), "completed", start.Add(78*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	e43F02InsertEH(t, sqlDB, "change", 1, e43F02StrPtr("completed"), "archived", start.Add(222*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")

	// tech_debt (id=1, size=8): dbconn.FormatTime; dev 7d -> review 8d -> resolved (May 3 12:00; embedded tech-debt.yaml terminal status).
	e43F02InsertEH(t, sqlDB, "tech_debt", 1, e43F02StrPtr("development"), "review", dbconn.FormatTime(start.Add(-108*time.Hour)))
	e43F02InsertEH(t, sqlDB, "tech_debt", 1, e43F02StrPtr("review"), "resolved", dbconn.FormatTime(start.Add(60*time.Hour)))
	e43F02InsertEH(t, sqlDB, "tech_debt", 1, e43F02StrPtr("resolved"), "archived", dbconn.FormatTime(start.Add(252*time.Hour)))

	// epic (id=1) noise rows: must be excluded from both burndown and cycle time.
	e43F02InsertEH(t, sqlDB, "epic", 1, e43F02StrPtr("development"), "review", dbconn.FormatTime(start))
	e43F02InsertEH(t, sqlDB, "epic", 1, e43F02StrPtr("review"), "completed", dbconn.FormatTime(start.AddDate(0, 0, 100)))
}

func e43F02RunCLICapture(t *testing.T, args ...string) string {
	t.Helper()
	oldStdout := os.Stdout
	r, w, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	os.Stdout = w
	pterm.SetDefaultOutput(w)

	cli.RootCmd.SetArgs(args)
	execErr := cli.RootCmd.Execute()
	_ = w.Close()
	pterm.SetDefaultOutput(oldStdout)
	os.Stdout = oldStdout
	outBytes, readErr := io.ReadAll(r)
	_ = r.Close()
	require.NoError(t, readErr)
	out := string(outBytes)
	require.NoError(t, execErr, "CLI args %v failed; stdout=%s", args, out)
	return out
}

// TestE43F02_X16_CompletionEventsAndBurndownCallerPaths drives the real
// service_accessors.go and viewer/server/wire.go caller paths for TC-F02-012.
func TestE43F02_X16_CompletionEventsAndBurndownCallerPaths(t *testing.T) {
	projectRoot, sqlDB := e43F02SetupCLIProject(t)
	e43F02SeedMixedSprint(t, sqlDB)
	ctx := context.Background()

	// Verify entity_history stores 'change' (never 'change_card') for the change card.
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='change_card'`))
	assert.Greater(t, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='change'`), 0)

	// 1. CLI caller path (internal/cli/service_accessors.go).
	cliBurndown, err := cli.GetSprintAnalyticsService().GetBurndown(ctx, "S-MIXED")
	require.NoError(t, err)
	assert.Equal(t, 18, cliBurndown.TotalSize, "epic must be excluded; 5+3+2+8=18")
	require.Len(t, cliBurndown.DataPoints, 10)
	// Day 0 (May 1): nothing completed -> 18.
	// Day 1 (May 2): task (5) completed -> 13.
	// Day 2 (May 3): tech_debt (8) resolved -> 5.
	// Day 3 (May 4): change_card (2) completed -> 3.
	// Day 4 (May 5): bug (3) completed -> 0.
	wantRemaining := []float64{18.0, 13.0, 5.0, 3.0, 0.0}
	for i, want := range wantRemaining {
		require.NotNil(t, cliBurndown.DataPoints[i].ActualRemaining)
		assert.InDelta(t, want, *cliBurndown.DataPoints[i].ActualRemaining, 1e-6, "cli day %d", i)
	}

	// 2. Viewer caller path (internal/viewer/server/wire.go + wire_helpers.go).
	repoDB := repository.NewDB(sqlDB)
	container := viewerserver.WireServices(repoDB, projectRoot)
	report, err := container.ViewerService.SprintReport(ctx, "S-MIXED")
	require.NoError(t, err)
	require.NotNil(t, report.Burndown)
	assert.Equal(t, 18, report.Burndown.TotalSize)
	require.Len(t, report.Burndown.DataPoints, 10)
	for i, want := range wantRemaining {
		require.NotNil(t, report.Burndown.DataPoints[i].ActualRemaining)
		assert.InDelta(t, want, *report.Burndown.DataPoints[i].ActualRemaining, 1e-6, "viewer day %d", i)
	}
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM task_history`))
}

// TestE43F02_X16_CycleTimeOverlappingIDsCallerPaths verifies TC-F02-014 through
// the real service_accessors.go and viewer/server/wire.go caller paths.
func TestE43F02_X16_CycleTimeOverlappingIDsCallerPaths(t *testing.T) {
	projectRoot, sqlDB := e43F02SetupCLIProject(t)
	e43F02SeedMixedSprint(t, sqlDB)
	ctx := context.Background()

	summary, err := cli.GetSprintAnalyticsService().GetSummary(ctx, "S-MIXED", true)
	require.NoError(t, err)
	require.Len(t, summary.CycleTimeByPhase, 2, "only development and review paired (NULL creation excluded)")
	assert.Equal(t, "development", summary.CycleTimeByPhase[0].Phase)
	assert.InDelta(t, 4.0, summary.CycleTimeByPhase[0].AverageDays, 1e-6)
	assert.Equal(t, "review", summary.CycleTimeByPhase[1].Phase)
	assert.InDelta(t, 5.0, summary.CycleTimeByPhase[1].AverageDays, 1e-6)

	// Viewer caller path returns detailed=false summary with null cycle_time_by_phase.
	container := viewerserver.WireServices(repository.NewDB(sqlDB), projectRoot)
	report, err := container.ViewerService.SprintReport(ctx, "S-MIXED")
	require.NoError(t, err)
	require.NotNil(t, report.Summary)
	assert.Nil(t, report.Summary.CycleTimeByPhase)
	raw, err := json.Marshal(report.Summary)
	require.NoError(t, err)
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &m))
	v, exists := m["cycle_time_by_phase"]
	require.True(t, exists, "cycle_time_by_phase key must be present when detailed=false")
	assert.Equal(t, "null", string(v))
}

func e43F02SeedEmptyAndCreateOnlySprints(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	start := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC)

	e43ExecID(t, sqlDB,
		`INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S-EMPTY', 'Empty Sprint', 'G', ?, ?, 'completed', 'empty-sprint', '')`,
		dbconn.FormatTime(start), dbconn.FormatTime(end),
	)
	sCreate := e43ExecID(t, sqlDB,
		`INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S-CREATE-ONLY', 'Create Only', 'G', ?, ?, 'completed', 'create-only', '')`,
		dbconn.FormatTime(start), dbconn.FormatTime(end),
	)
	t2 := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status, size) VALUES (1, 'T-E01-F01-002', 'Create Only Task', 'draft', 2)`)
	e43ExecID(t, sqlDB,
		`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (?, 'task', ?, ?)`,
		sCreate, t2, dbconn.FormatTime(start),
	)
	e43F02InsertEH(t, sqlDB, "task", t2, nil, "draft", dbconn.FormatTime(start))
}

func e43F02AssertNullCycleTimeJSON(t *testing.T, out string) {
	t.Helper()
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(out), &m), "invalid JSON: %s", out)
	v, exists := m["cycle_time_by_phase"]
	require.True(t, exists, "cycle_time_by_phase key must be present, not omitted")
	assert.Equal(t, "null", strings.TrimSpace(string(v)), "expected null, not []")
}

// TestE43F02_X16_Case3aAndCase3b_CLISprintReports verifies TC-F02-015 (Case 3a
// & Case 3b) and TC-F02-016 JSON contract shapes through internal/cli/commands/sprint_reports.go.
func TestE43F02_X16_Case3aAndCase3b_CLISprintReports(t *testing.T) {
	_, sqlDB := e43F02SetupCLIProject(t)
	e43F02SeedMixedSprint(t, sqlDB)
	e43F02SeedEmptyAndCreateOnlySprints(t, sqlDB)
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM work_sessions`))

	// Case 3a ASCII: paired entity_history + empty work_sessions.
	ascii3a := e43F02RunCLICapture(t, "sprint", "summary", "S-MIXED", "--detailed")
	assert.Contains(t, ascii3a, "Cycle Time by Phase")
	assert.Contains(t, ascii3a, "development")
	assert.Contains(t, ascii3a, "4.0")
	assert.Contains(t, ascii3a, "review")
	assert.Contains(t, ascii3a, "5.0")

	// Case 3a JSON: cycle_time_by_phase elements contain only phase & average_days.
	json3a := e43F02RunCLICapture(t, "sprint", "summary", "S-MIXED", "--detailed", "--json")
	var sumMap map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(json3a), &sumMap))
	var phases []map[string]any
	require.NoError(t, json.Unmarshal(sumMap["cycle_time_by_phase"], &phases))
	require.Len(t, phases, 2)
	for _, p := range phases {
		assert.Len(t, p, 2)
		assert.Contains(t, p, "phase")
		assert.Contains(t, p, "average_days")
		assert.NotContains(t, p, "entity_type")
	}

	// TC-F02-016 burndown JSON contract keys.
	burndownJSON := e43F02RunCLICapture(t, "sprint", "burndown", "S-MIXED", "--json")
	var bdMap map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(burndownJSON), &bdMap))
	for _, k := range []string{"sprint_key", "sprint_name", "total_size", "unsized_total", "data_points"} {
		assert.Contains(t, bdMap, k)
	}

	// Case 3a detailed=false JSON: cycle_time_by_phase is null (not omitted).
	jsonFalse := e43F02RunCLICapture(t, "sprint", "summary", "S-MIXED", "--detailed=false", "--json")
	e43F02AssertNullCycleTimeJSON(t, jsonFalse)

	// Case 3b: no history and creation-row-only subcase.
	const wantNoData = "No session data available (install E13 for cycle-time tracking)"
	for _, key := range []string{"S-EMPTY", "S-CREATE-ONLY"} {
		ascii3b := e43F02RunCLICapture(t, "sprint", "summary", key, "--detailed", "--json=false")
		assert.Contains(t, ascii3b, wantNoData, "sprint %s", key)
		json3b := e43F02RunCLICapture(t, "sprint", "summary", key, "--detailed", "--json")
		e43F02AssertNullCycleTimeJSON(t, json3b)
	}
}

type e43F02EQPCase struct {
	name  string
	query string
	args  []any
}

func e43F02ExplainQueryPlanCases() []e43F02EQPCase {
	return []e43F02EQPCase{
		{
			name:  "GetCompletionEvents",
			query: sprint.CompletionEventsSQL(),
			args:  []any{int64(1), "2026-05-01T00:00:00Z", "2026-05-10T00:00:00Z"},
		},
		{
			name:  "GetCycleTimeByPhase",
			query: sprint.CycleTimeByPhaseSQL(),
			args:  []any{int64(1)},
		},
	}
}

func e43F02IsCompositeIndexSeek(detail string) bool {
	if !strings.Contains(detail, "entity_history") || !strings.Contains(detail, "SEARCH") {
		return false
	}
	return strings.Contains(detail, "idx_entity_history_lookup") ||
		strings.Contains(detail, "idx_entity_history_entity_time")
}

func e43F02AssertExplainUsesCompositeIndex(t *testing.T, sqlDB *sql.DB, tc e43F02EQPCase) {
	t.Helper()
	rows, err := sqlDB.Query("EXPLAIN QUERY PLAN "+tc.query, tc.args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var lines []string
	hasSeek := false
	hasScan := false
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notUsed, &detail))
		lines = append(lines, detail)
		if e43F02IsCompositeIndexSeek(detail) {
			hasSeek = true
		}
		if strings.Contains(detail, "SCAN entity_history") {
			hasScan = true
		}
	}
	require.NoError(t, rows.Err())
	assert.True(t, hasSeek, "expected composite index seek, got:\n%s", strings.Join(lines, "\n"))
	assert.False(t, hasScan, "unexpected full-table scan, got:\n%s", strings.Join(lines, "\n"))
}

// TestE43F02_X16_ExplainQueryPlanCompositeIndexes verifies NFR-001 composite
// index seeks on entity_history for GetCompletionEvents and GetCycleTimeByPhase.
func TestE43F02_X16_ExplainQueryPlanCompositeIndexes(t *testing.T) {
	sqlDB, _ := e43InitV37(t, "f02_eqp.db")
	for _, tc := range e43F02ExplainQueryPlanCases() {
		t.Run(tc.name, func(t *testing.T) {
			e43F02AssertExplainUsesCompositeIndex(t, sqlDB, tc)
		})
	}
}

func e43F02QueryPhaseMap(t *testing.T, sqlDB *sql.DB, query string, sprintID int64) map[string]float64 {
	t.Helper()
	rows, err := sqlDB.Query(query, sprintID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	out := map[string]float64{}
	for rows.Next() {
		var phase string
		var avg float64
		require.NoError(t, rows.Scan(&phase, &avg))
		out[phase] = avg
	}
	require.NoError(t, rows.Err())
	return out
}

func e43F02QueryEventTypes(t *testing.T, sqlDB *sql.DB, query string, sprintID int64, start, end time.Time) []string {
	t.Helper()
	rows, err := sqlDB.Query(query, sprintID, dbconn.FormatTime(start), dbconn.FormatTime(end))
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var eid int64
		var et, toStatus, changedAt string
		require.NoError(t, rows.Scan(&eid, &et, &toStatus, &changedAt))
		out = append(out, et)
	}
	require.NoError(t, rows.Err())
	return out
}

// TestE43F02_X16_CounterfactualClauseMutationsGoRed verifies AC-04 / TC-F02-014
// counterfactual clauses directly on the mixed-entity contract fixture.
func TestE43F02_X16_CounterfactualClauseMutationsGoRed(t *testing.T) {
	_, sqlDB := e43F02SetupCLIProject(t)
	sprintID := e43F02SeedMixedSprint(t, sqlDB)
	start := time.Date(2026, 4, 25, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC)

	ctSQL := sprint.CycleTimeByPhaseSQL()
	prod := e43F02QueryPhaseMap(t, sqlDB, ctSQL, sprintID)
	assert.InDelta(t, 4.0, prod["development"], 1e-6)
	assert.InDelta(t, 5.0, prod["review"], 1e-6)

	require.Contains(t, ctSQL, "ON eh2.entity_type = eh1.entity_type")
	selfMut := e43F02QueryPhaseMap(t, sqlDB, strings.Replace(ctSQL, "ON eh2.entity_type = eh1.entity_type", "ON 1=1", 1), sprintID)
	assert.InDelta(t, 3.4, selfMut["development"], 1e-6)

	require.Contains(t, ctSQL, "WHERE eh3.entity_type = eh1.entity_type")
	minMut := e43F02QueryPhaseMap(t, sqlDB, strings.Replace(ctSQL, "WHERE eh3.entity_type = eh1.entity_type", "WHERE 1=1", 1), sprintID)
	devDelta := minMut["development"] - 4.0
	assert.True(t, devDelta < -1e-6 || devDelta > 1e-6, "dropping MIN subquery entity_type must alter development mean (got %v)", minMut["development"])

	ceSQL := sprint.CompletionEventsSQL()
	require.Contains(t, ceSQL, "SELECT eh.entity_id, si.sa_type")
	emitted := e43F02QueryEventTypes(t, sqlDB, strings.Replace(ceSQL, "SELECT eh.entity_id, si.sa_type", "SELECT eh.entity_id, si.eh_type", 1), sprintID, start, end)
	assert.Contains(t, emitted, "change")
	assert.NotContains(t, emitted, "change_card")

	const inClause = "IN ('task', 'bug', 'change_card', 'tech_debt')"
	require.Contains(t, ceSQL, inClause)
	for _, et := range []string{"task", "bug", "change_card", "tech_debt"} {
		mutSQL := strings.Replace(ceSQL, inClause, strings.Replace(inClause, "'"+et+"'", "'__omitted__'", 1), 1)
		assert.NotContains(t, e43F02QueryEventTypes(t, sqlDB, mutSQL, sprintID, start, end), et)
	}
}
