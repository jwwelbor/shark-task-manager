package sprint

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openIsolatedAnalyticsDB(t *testing.T) (*sql.DB, *SprintAnalyticsRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "analytics.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, NewSprintAnalyticsRepository(dbconn.NewDB(sqlDB))
}

func seedMixedEntitySprint(t *testing.T, ctx context.Context, sqlDB *sql.DB, start, end time.Time) int64 {
	t.Helper()

	_, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic 1', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feature 1', 'active')`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (id, feature_id, key, title, status, size) VALUES (1, 1, 'E01-F01-001', 'Task 1', 'completed', 5)`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO bugs (id, key, title, status, severity, size) VALUES (1, 'B001', 'Bug 1', 'completed', 'medium', 3)`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO change_cards (id, key, title, status, size) VALUES (1, 'CC-001', 'Change 1', 'completed', 2)`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tech_debts (id, key, title, status, size) VALUES (1, 'TD-001', 'Tech Debt 1', 'completed', 8)`)
	require.NoError(t, err)

	res, err := sqlDB.ExecContext(ctx, `
		INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug)
		VALUES ('S-MIXED', 'Mixed Sprint', 'Goal', ?, ?, 'completed', 'mixed-sprint')
	`, dbconn.FormatTime(start), dbconn.FormatTime(end))
	require.NoError(t, err)
	sprintID, err := res.LastInsertId()
	require.NoError(t, err)

	for _, et := range []string{"task", "bug", "change_card", "tech_debt", "epic"} {
		_, err = sqlDB.ExecContext(ctx, `
			INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at)
			VALUES (?, ?, 1, ?)
		`, sprintID, et, dbconn.FormatTime(start))
		require.NoError(t, err)
	}
	return sprintID
}

func insertEH(t *testing.T, ctx context.Context, sqlDB *sql.DB, entityType string, entityID int64, fromStatus *string, toStatus, changedAt string) {
	t.Helper()
	_, err := sqlDB.ExecContext(ctx, `
		INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at)
		VALUES (?, ?, ?, ?, ?)
	`, entityType, entityID, fromStatus, toStatus, changedAt)
	require.NoError(t, err)
}

func strPtr(s string) *string { return &s }

// TC-F02-012: GetCompletionEvents covers all 4 sprint-eligible entity types,
// translates change_card -> 'change' on join, emits 'change_card', and excludes 'epic'.
func TestGetCompletionEvents_MultiEntity_AndChangeCardMapping(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, start, end)

	insertEH(t, ctx, sqlDB, "task", 1, strPtr("in_progress"), "completed", dbconn.FormatTime(start.Add(24*time.Hour)))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("in_progress"), "completed", dbconn.FormatTime(start.Add(48*time.Hour)))
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("in_progress"), "completed", dbconn.FormatTime(start.Add(72*time.Hour)))
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("in_progress"), "completed", dbconn.FormatTime(start.Add(96*time.Hour)))
	insertEH(t, ctx, sqlDB, "epic", 1, strPtr("active"), "completed", dbconn.FormatTime(start.Add(12*time.Hour)))

	events, err := repo.GetCompletionEvents(ctx, sprintID, start, end)
	require.NoError(t, err)
	require.Len(t, events, 4, "must include task, bug, change_card, tech_debt and exclude epic")

	gotTypes := make([]string, len(events))
	for i, ev := range events {
		assert.Equal(t, int64(1), ev.EntityID)
		assert.NotEqual(t, "change", ev.EntityType, "must emit sa.entity_type 'change_card', never 'change'")
		gotTypes[i] = ev.EntityType
	}
	assert.Equal(t, []string{"task", "bug", "change_card", "tech_debt"}, gotTypes)
}

// TC-F02-013: Mixed timestamp layouts (dbconn.FormatTime, CURRENT_TIMESTAMP, legacy +0000 UTC)
// at exact [startDate, endDate] boundaries and ±1s outside.
func TestGetCompletionEvents_MixedTimestampFormats(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, start, end)

	// Inside / exact boundaries (out of insertion order to prove chronological sort):
	endLegacy := end.Format("2006-01-02 15:04:05") + " +0000 UTC"
	midBare := start.Add(24 * time.Hour).Format("2006-01-02 15:04:05")
	startCanon := dbconn.FormatTime(start)
	// Outside boundaries:
	beforeCanon := dbconn.FormatTime(start.Add(-1 * time.Second))
	afterLegacy := end.Add(1*time.Second).Format("2006-01-02 15:04:05") + " +0000 UTC"
	afterBare := end.Add(1 * time.Second).Format("2006-01-02 15:04:05")

	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("review"), "completed", endLegacy)
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("review"), "completed", beforeCanon)
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("review"), "completed", afterLegacy)
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("review"), "completed", afterBare)
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("dev"), "review", midBare)
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("todo"), "dev", startCanon)

	events, err := repo.GetCompletionEvents(ctx, sprintID, start, end)
	require.NoError(t, err)
	require.Len(t, events, 3, "must include exact boundaries across all 3 formats and exclude ±1s outside")

	assert.Equal(t, []string{"task", "bug", "tech_debt"}, []string{
		events[0].EntityType, events[1].EntityType, events[2].EntityType,
	})
	assert.True(t, events[0].Timestamp.Equal(start), "got %v want %v", events[0].Timestamp, start)
	assert.True(t, events[1].Timestamp.Equal(start.Add(24*time.Hour)), "got %v", events[1].Timestamp)
	assert.True(t, events[2].Timestamp.Equal(end), "got %v want %v", events[2].Timestamp, end)
}

// TC-F02-014: Overlapping id = 1 across all 4 sprint entity types with distinct phase
// durations, mixed timestamp formats, and NULL from_status creation row excluded.
// Counterfactual: omitting entity_type from either self-join or MIN subquery alters averages.
func TestGetCycleTimeByPhase_OverlappingIDs_IndependentTimelines(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	base := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, base, base.AddDate(0, 0, 30))

	// task (id=1): dev 1d -> review 2d -> completed (base+24h collides with bug's dev->review)
	insertEH(t, ctx, sqlDB, "task", 1, nil, "development", dbconn.FormatTime(base.Add(-24*time.Hour)))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("development"), "review", dbconn.FormatTime(base))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("review"), "completed", dbconn.FormatTime(base.Add(24*time.Hour)))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("completed"), "archived", dbconn.FormatTime(base.Add(72*time.Hour)))

	// bug (id=1): dev 3d -> review 4d -> completed (bare CURRENT_TIMESTAMP layout)
	// Asymmetric collision: bug's development->review shares exact instant base+24h with task's review->completed.
	insertEH(t, ctx, sqlDB, "bug", 1, nil, "development", base.Add(-12*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("development"), "review", base.Add(24*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("review"), "completed", base.Add(96*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("completed"), "archived", base.Add(192*time.Hour).Format("2006-01-02 15:04:05"))

	// change (id=1): dev 5d -> review 6d -> completed (legacy +0000 UTC layout)
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("development"), "review", base.Add(-42*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("review"), "completed", base.Add(78*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("completed"), "archived", base.Add(222*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")

	// tech_debt (id=1): dev 7d -> review 8d -> completed
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("development"), "review", dbconn.FormatTime(base.Add(-108*time.Hour)))
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("review"), "completed", dbconn.FormatTime(base.Add(60*time.Hour)))
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("completed"), "archived", dbconn.FormatTime(base.Add(252*time.Hour)))

	// epic (id=1) noise row: must be excluded
	insertEH(t, ctx, sqlDB, "epic", 1, strPtr("development"), "review", dbconn.FormatTime(base.Add(1*time.Hour)))
	insertEH(t, ctx, sqlDB, "epic", 1, strPtr("review"), "completed", dbconn.FormatTime(base.Add(100*24*time.Hour)))

	// Verify exact means:
	// development: (1 + 3 + 5 + 7) / 4 = 4.0
	// review:      (2 + 4 + 6 + 8) / 4 = 5.0
	// (Note: 'completed' is excluded from output? No, 'completed'->'archived' has no next transition so it is NOT paired!)
	phases, err := repo.GetCycleTimeByPhase(ctx, sprintID)
	require.NoError(t, err)
	require.Len(t, phases, 2, "must contain only development and review (NULL creation excluded, final row unpaired)")

	assert.Equal(t, "development", phases[0].Phase)
	assert.InDelta(t, 4.0, phases[0].AverageDays, 1e-6)
	assert.Equal(t, "review", phases[1].Phase)
	assert.InDelta(t, 5.0, phases[1].AverageDays, 1e-6)
}

// Case 3b: single creation row only (no paired transitions) returns empty slice, not error.
func TestGetCycleTimeByPhase_CreationRowOnlyReturnsEmptySlice(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	base := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, base, base.AddDate(0, 0, 14))

	insertEH(t, ctx, sqlDB, "task", 1, nil, "draft", dbconn.FormatTime(base))

	phases, err := repo.GetCycleTimeByPhase(ctx, sprintID)
	require.NoError(t, err)
	assert.NotNil(t, phases)
	assert.Empty(t, phases)
}

// Duplicate same-timestamp transition must not produce a zero-duration self-loop.
func TestGetCycleTimeByPhase_SameTimestampNoSelfLoop(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	base := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, base, base.AddDate(0, 0, 14))

	ts := dbconn.FormatTime(base.Add(2 * time.Hour))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("development"), "review", ts)
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("review"), "completed", ts)

	phases, err := repo.GetCycleTimeByPhase(ctx, sprintID)
	require.NoError(t, err)
	assert.Empty(t, phases, "strictly greater timestamp comparison must prevent zero-duration self-loops")
}

// TC-F02-016 (repo layer): PhaseTimeRow preserves exact Phase + AverageDays fields (no entity_type).
func TestPhaseTimeRow_DTOShapePreserved(t *testing.T) {
	rt := reflect.TypeOf(PhaseTimeRow{})
	require.Equal(t, 2, rt.NumField())
	assert.Equal(t, "Phase", rt.Field(0).Name)
	assert.Equal(t, "AverageDays", rt.Field(1).Name)
	_, hasEntityType := rt.FieldByName("EntityType")
	assert.False(t, hasEntityType, "PhaseTimeRow must not add EntityType field")
}

// TC-F02-017: EXPLAIN QUERY PLAN verifies composite index seeks on entity_history
// (idx_entity_history_lookup or idx_entity_history_entity_time), no unindexed full-table SCAN.
func TestExplainQueryPlan_EntityHistoryIndexes(t *testing.T) {
	ctx := context.Background()
	sqlDB, _ := openIsolatedAnalyticsDB(t)

	checkPlan := func(name, query string, args ...any) {
		t.Run(name, func(t *testing.T) {
			rows, err := sqlDB.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
			require.NoError(t, err)
			defer rows.Close()

			var lines []string
			hasEHSeek := false
			hasEHScan := false
			for rows.Next() {
				var id, parent, notUsed int
				var detail string
				require.NoError(t, rows.Scan(&id, &parent, &notUsed, &detail))
				lines = append(lines, detail)
				if strings.Contains(detail, "entity_history") {
					if strings.Contains(detail, "SEARCH") &&
						(strings.Contains(detail, "idx_entity_history_lookup") || strings.Contains(detail, "idx_entity_history_entity_time")) {
						hasEHSeek = true
					}
					if strings.Contains(detail, "SCAN") && strings.Contains(detail, "entity_history") {
						hasEHScan = true
					}
				}
			}
			require.NoError(t, rows.Err())
			t.Logf("%s plan:\n%s", name, strings.Join(lines, "\n"))
			assert.True(t, hasEHSeek, "expected SEARCH on idx_entity_history_lookup or idx_entity_history_entity_time, got:\n%s", strings.Join(lines, "\n"))
			assert.False(t, hasEHScan, "unexpected full-table SCAN on entity_history, got:\n%s", strings.Join(lines, "\n"))
		})
	}

	now := dbconn.FormatTime(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
	checkPlan("GetCompletionEvents", completionEventsQuery(), int64(1), now, now)
	checkPlan("GetCycleTimeByPhase", cycleTimeByPhaseQuery(), int64(1))
}

func seedMultiEntityPerfData(t *testing.T, ctx context.Context, sqlDB *sql.DB, base time.Time) []int64 {
	t.Helper()
	tx, err := sqlDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'P-E1', 'Perf Epic', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'P-E1-F1', 'Perf Feature', 'active')`)
	require.NoError(t, err)

	sprintIDs := make([]int64, 50)
	for i := 0; i < 50; i++ {
		s := base.AddDate(0, 0, i*14)
		res, err := tx.ExecContext(ctx, `INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug) VALUES (?, ?, 'G', ?, ?, 'completed', ?)`,
			fmt.Sprintf("PS-%03d", i), fmt.Sprintf("Perf %d", i), dbconn.FormatTime(s), dbconn.FormatTime(s.AddDate(0, 0, 14)), fmt.Sprintf("ps-%03d", i))
		require.NoError(t, err)
		sprintIDs[i], err = res.LastInsertId()
		require.NoError(t, err)
	}
	seedPerfTasksAndBugs(t, ctx, tx, base, sprintIDs)
	require.NoError(t, tx.Commit())
	return sprintIDs
}

func seedPerfTasksAndBugs(t *testing.T, ctx context.Context, tx *sql.Tx, base time.Time, sprintIDs []int64) {
	t.Helper()
	for i := 1; i <= 1000; i++ {
		sid, s := sprintIDs[i%50], base.AddDate(0, 0, (i%50)*14)
		_, err := tx.ExecContext(ctx, `INSERT INTO tasks (id, feature_id, key, title, status, size) VALUES (?, 1, ?, 'T', 'completed', 3)`, i, fmt.Sprintf("P-T-%04d", i))
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (?, 'task', ?, ?)`, sid, i, dbconn.FormatTime(s))
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'todo', 'dev', ?), ('task', ?, 'dev', 'completed', ?)`,
			i, dbconn.FormatTime(s.Add(24*time.Hour)), i, dbconn.FormatTime(s.Add(72*time.Hour)))
		require.NoError(t, err)
	}
	for i := 1; i <= 100; i++ {
		sid, s := sprintIDs[i%50], base.AddDate(0, 0, (i%50)*14)
		_, err := tx.ExecContext(ctx, `INSERT INTO bugs (id, key, title, status, severity, size) VALUES (?, ?, 'B', 'completed', 'medium', 2)`, i, fmt.Sprintf("P-B-%04d", i))
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (?, 'bug', ?, ?)`, sid, i, dbconn.FormatTime(s))
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('bug', ?, 'dev', 'completed', ?)`, i, dbconn.FormatTime(s.Add(48*time.Hour)))
		require.NoError(t, err)
	}
}

// TC-F02-017: Scale benchmark (50 sprints / 1000 tasks + non-task entities) under 2s budget.
func TestPerformance_MultiEntityAnalytics(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping performance test in short mode")
	}

	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	sprintIDs := seedMultiEntityPerfData(t, ctx, sqlDB, base)

	t0 := time.Now()
	events, err := repo.GetCompletionEvents(ctx, sprintIDs[0], base, base.AddDate(0, 0, 14))
	evElapsed := time.Since(t0)
	require.NoError(t, err)
	assert.NotEmpty(t, events)
	assert.Less(t, evElapsed, 2*time.Second)

	t1 := time.Now()
	phases, err := repo.GetCycleTimeByPhase(ctx, sprintIDs[0])
	phElapsed := time.Since(t1)
	require.NoError(t, err)
	assert.NotEmpty(t, phases)
	assert.Less(t, phElapsed, 2*time.Second)

	t.Logf("GetCompletionEvents=%s (%d rows), GetCycleTimeByPhase=%s (%d phases)", evElapsed, len(events), phElapsed, len(phases))
}

func TestSprintAnalytics_ReassignedItemDeduplicated(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)

	_, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic 1', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feature 1', 'active')`)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (id, feature_id, key, title, status, size) VALUES (1, 1, 'T-DUP-1', 'Dup', 'completed', 5)`)
	require.NoError(t, err)
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S-DUP', 'Dup', 'G', ?, ?, 'completed', 's-dup', '')`, dbconn.FormatTime(start), dbconn.FormatTime(end))
	require.NoError(t, err)
	sid, err := res.LastInsertId()
	require.NoError(t, err)
	// First assignment soft-removed, then re-assigned to the same sprint.
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, removed_at) VALUES (?, 'task', 1, ?, ?)`, sid, dbconn.FormatTime(start), dbconn.FormatTime(start.Add(time.Hour)))
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (?, 'task', 1, ?)`, sid, dbconn.FormatTime(start.Add(2*time.Hour)))
	require.NoError(t, err)
	// Single transition pair: development -> review (1d) -> completed (3d).
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES
		('task', 1, 'development', 'review', ?),
		('task', 1, 'review', 'completed', ?)`, dbconn.FormatTime(start), dbconn.FormatTime(start.AddDate(0, 0, 1)))
	require.NoError(t, err)

	events, err := repo.GetCompletionEvents(ctx, sid, start, end)
	require.NoError(t, err)
	require.Len(t, events, 2, "re-assigned entity must not emit duplicate completion events")

	phases, err := repo.GetCycleTimeByPhase(ctx, sid)
	require.NoError(t, err)
	require.Len(t, phases, 1)
	assert.Equal(t, "development", phases[0].Phase)
	assert.InDelta(t, 1.0, phases[0].AverageDays, 1e-6)
}

func TestGetCycleTimeByPhase_EmptyStringFromStatusExcluded(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openIsolatedAnalyticsDB(t)
	base := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, base, base.AddDate(0, 0, 14))

	empty := ""
	insertEH(t, ctx, sqlDB, "task", 1, &empty, "development", dbconn.FormatTime(base))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("development"), "review", dbconn.FormatTime(base.Add(24*time.Hour)))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("review"), "completed", dbconn.FormatTime(base.Add(72*time.Hour)))

	phases, err := repo.GetCycleTimeByPhase(ctx, sprintID)
	require.NoError(t, err)
	require.Len(t, phases, 1, "legacy empty-string from_status must not emit a blank phase")
	assert.Equal(t, "development", phases[0].Phase)
	assert.InDelta(t, 2.0, phases[0].AverageDays, 1e-6)
}

func queryPhaseAveragesSQL(t *testing.T, ctx context.Context, sqlDB *sql.DB, query string, sprintID int64) map[string]float64 {
	t.Helper()
	rows, err := sqlDB.QueryContext(ctx, query, sprintID)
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

func queryCompletionEntityTypesSQL(t *testing.T, ctx context.Context, sqlDB *sql.DB, query string, sprintID int64, start, end time.Time) []string {
	t.Helper()
	rows, err := sqlDB.QueryContext(ctx, query, sprintID, dbconn.FormatTime(start), dbconn.FormatTime(end))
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

// TestSprintAnalytics_AC04CounterfactualMutationsGoRed enforces the AC-04
// counterfactual requirement: dropping entity_type from either cycle-time
// clause or breaking completion-event type mapping/coverage must fail.
func TestSprintAnalytics_AC04CounterfactualMutationsGoRed(t *testing.T) {
	ctx := context.Background()
	sqlDB, _ := openIsolatedAnalyticsDB(t)
	base := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	sprintID := seedMixedEntitySprint(t, ctx, sqlDB, base, base.AddDate(0, 0, 30))

	insertEH(t, ctx, sqlDB, "task", 1, nil, "development", dbconn.FormatTime(base.Add(-24*time.Hour)))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("development"), "review", dbconn.FormatTime(base))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("review"), "completed", dbconn.FormatTime(base.Add(24*time.Hour)))
	insertEH(t, ctx, sqlDB, "task", 1, strPtr("completed"), "archived", dbconn.FormatTime(base.Add(72*time.Hour)))
	insertEH(t, ctx, sqlDB, "bug", 1, nil, "development", base.Add(-12*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("development"), "review", base.Add(24*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("review"), "completed", base.Add(96*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "bug", 1, strPtr("completed"), "archived", base.Add(192*time.Hour).Format("2006-01-02 15:04:05"))
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("development"), "review", base.Add(-42*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("review"), "completed", base.Add(78*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	insertEH(t, ctx, sqlDB, "change", 1, strPtr("completed"), "archived", base.Add(222*time.Hour).Format("2006-01-02 15:04:05")+" +0000 UTC")
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("development"), "review", dbconn.FormatTime(base.Add(-108*time.Hour)))
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("review"), "completed", dbconn.FormatTime(base.Add(60*time.Hour)))
	insertEH(t, ctx, sqlDB, "tech_debt", 1, strPtr("completed"), "archived", dbconn.FormatTime(base.Add(252*time.Hour)))

	ctSQL := CycleTimeByPhaseSQL()
	prodPhases := queryPhaseAveragesSQL(t, ctx, sqlDB, ctSQL, sprintID)
	assert.InDelta(t, 4.0, prodPhases["development"], 1e-6)
	assert.InDelta(t, 5.0, prodPhases["review"], 1e-6)

	require.Contains(t, ctSQL, "ON eh2.entity_type = eh1.entity_type")
	selfJoinMut := strings.Replace(ctSQL, "ON eh2.entity_type = eh1.entity_type", "ON 1=1", 1)
	mutSelf := queryPhaseAveragesSQL(t, ctx, sqlDB, selfJoinMut, sprintID)
	assert.InDelta(t, 3.4, mutSelf["development"], 1e-6, "dropping self-join entity_type must skew development mean from 4.0 to 3.4")

	require.Contains(t, ctSQL, "WHERE eh3.entity_type = eh1.entity_type")
	minSubMut := strings.Replace(ctSQL, "WHERE eh3.entity_type = eh1.entity_type", "WHERE 1=1", 1)
	mutMin := queryPhaseAveragesSQL(t, ctx, sqlDB, minSubMut, sprintID)
	devDelta := mutMin["development"] - 4.0
	assert.True(t, devDelta < -1e-6 || devDelta > 1e-6, "dropping MIN subquery entity_type must alter development mean (got %v)", mutMin["development"])

	assertCompletionEventCounterfactuals(t, ctx, sqlDB, sprintID, base.Add(-24*time.Hour), base.Add(15*24*time.Hour))
}

func assertCompletionEventCounterfactuals(t *testing.T, ctx context.Context, sqlDB *sql.DB, sprintID int64, start, end time.Time) {
	t.Helper()
	ceSQL := CompletionEventsSQL()
	require.Contains(t, ceSQL, "SELECT eh.entity_id, si.sa_type")
	mutEmit := strings.Replace(ceSQL, "SELECT eh.entity_id, si.sa_type", "SELECT eh.entity_id, si.eh_type", 1)
	emitted := queryCompletionEntityTypesSQL(t, ctx, sqlDB, mutEmit, sprintID, start, end)
	assert.Contains(t, emitted, "change")
	assert.NotContains(t, emitted, "change_card")

	const inClause = "IN ('task', 'bug', 'change_card', 'tech_debt')"
	require.Contains(t, ceSQL, inClause)
	for _, et := range []string{"task", "bug", "change_card", "tech_debt"} {
		mutIn := strings.Replace(inClause, "'"+et+"'", "'__omitted__'", 1)
		mutSQL := strings.Replace(ceSQL, inClause, mutIn, 1)
		got := queryCompletionEntityTypesSQL(t, ctx, sqlDB, mutSQL, sprintID, start, end)
		assert.NotContains(t, got, et, "omitting %s must drop its events", et)
	}
}
