package sprint

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func findVelocityRow(rows []VelocityRow, key string) *VelocityRow {
	for i := range rows {
		if rows[i].SprintKey == key {
			return &rows[i]
		}
	}
	return nil
}

func findAssignedEntity(entities []AssignedEntity, entityType string, entityID int64) *AssignedEntity {
	for i := range entities {
		if entities[i].EntityType == entityType && entities[i].EntityID == entityID {
			return &entities[i]
		}
	}
	return nil
}

func seedCompletedVelocityFixtures(t *testing.T, ctx context.Context, rawDB *sql.DB) func() {
	t.Helper()
	_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprints WHERE key IN ('S901', 'S902')`)

	now := time.Now().UTC()
	size5, size8, size10 := 5, 8, 10
	taskID1 := seedTaskWithSize(t, ctx, 1, &size5)
	taskID2 := seedTaskWithSize(t, ctx, 2, &size8)
	taskID3 := seedTaskWithSize(t, ctx, 3, nil) // unsized
	taskID4 := seedTaskWithSize(t, ctx, 4, &size10)

	sprintID1 := seedSprintWithAssignments(t, nil, ctx, "S901", "completed", now.AddDate(0, -3, 0), now.AddDate(0, -2, 0), []seedEntity{
		{EntityType: "task", EntityID: taskID1, Size: &size5},
		{EntityType: "task", EntityID: taskID2, Size: &size8},
		{EntityType: "task", EntityID: taskID3, Size: nil},
	})
	sprintID2 := seedSprintWithAssignments(t, nil, ctx, "S902", "completed", now.AddDate(0, -2, 0), now.AddDate(0, -1, 0), []seedEntity{
		{EntityType: "task", EntityID: taskID4, Size: &size10},
	})
	return func() {
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprint_assignments WHERE sprint_id IN (?, ?)`, sprintID1, sprintID2)
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprints WHERE key IN ('S901', 'S902')`)
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM tasks WHERE key IN ('TEST-E99-F01-001','TEST-E99-F01-002','TEST-E99-F01-003','TEST-E99-F01-004')`)
	}
}

func seedAssignedEntitiesFixture(t *testing.T, ctx context.Context, rawDB *sql.DB) (int64, int64, int64) {
	t.Helper()
	_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprints WHERE key = 'S931'`)

	size5 := 5
	taskID10 := seedTaskWithSize(t, ctx, 10, &size5)
	taskID11 := seedTaskWithSize(t, ctx, 11, nil) // unsized

	now := time.Now().UTC()
	start := now.AddDate(0, -1, 0)
	removedAt := now.AddDate(0, 0, -3)
	sprintID := seedSprintWithAssignments(t, nil, ctx, "S931", "active", start, now.AddDate(0, 0, 14), []seedEntity{
		{EntityType: "task", EntityID: taskID10, Size: &size5, AssignedAt: start},
		{EntityType: "task", EntityID: taskID11, Size: nil, AssignedAt: start, RemovedAt: &removedAt},
	})

	extra := []struct{ entityType, key string }{
		{"bug", "B931"},
		{"change_card", "CC-931"},
		{"tech_debt", "TD-931"},
	}
	for _, tc := range extra {
		entityID := seedEntityRow(t, rawDB, tc.entityType, tc.key, "B061 canonical key coverage", "active")
		_, err := rawDB.ExecContext(ctx, `
			INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at)
			VALUES (?, ?, ?, ?)`, sprintID, tc.entityType, entityID, start)
		require.NoError(t, err)
	}
	t.Cleanup(func() { cleanupAssignedEntitiesFixture(t, ctx, rawDB, sprintID) })
	return sprintID, taskID10, taskID11
}

func cleanupAssignedEntitiesFixture(t *testing.T, ctx context.Context, rawDB *sql.DB, sprintID int64) {
	t.Helper()
	stmts := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM sprint_assignments WHERE sprint_id = ?`, []any{sprintID}},
		{`DELETE FROM sprints WHERE key = 'S931'`, nil},
		{`DELETE FROM tasks WHERE key IN ('TEST-E99-F01-010','TEST-E99-F01-011')`, nil},
		{`DELETE FROM bugs WHERE key = 'B931'`, nil},
		{`DELETE FROM change_cards WHERE key = 'CC-931'`, nil},
		{`DELETE FROM tech_debts WHERE key = 'TD-931'`, nil},
	}
	for _, s := range stmts {
		_, err := rawDB.ExecContext(ctx, s.query, s.args...)
		require.NoError(t, err)
	}
}

func seedCompletionEventsFixture(t *testing.T, ctx context.Context, rawDB *sql.DB) (int64, int64, int64, time.Time, time.Time) {
	t.Helper()
	_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprints WHERE key = 'S951'`)

	size5 := 5
	taskID12 := seedTaskWithSize(t, ctx, 12, &size5)
	taskID13 := seedTaskWithSize(t, ctx, 13, &size5)
	now := time.Now().UTC()
	start, end := now.AddDate(0, -1, -7), now.AddDate(0, -1, 7)

	sprintID := seedSprintWithAssignments(t, nil, ctx, "S951", "completed", start, end, []seedEntity{
		{EntityType: "task", EntityID: taskID12, Size: &size5, AssignedAt: start},
		{EntityType: "task", EntityID: taskID13, Size: &size5, AssignedAt: start},
	})
	t.Cleanup(func() {
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (?, ?)`, taskID12, taskID13)
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprint_assignments WHERE sprint_id = ?`, sprintID)
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprints WHERE key = 'S951'`)
		_, _ = rawDB.ExecContext(ctx, `DELETE FROM tasks WHERE key IN ('TEST-E99-F01-012','TEST-E99-F01-013')`)
	})
	return sprintID, taskID12, taskID13, start, end
}

func seedAnalyticsPerfFixtures(t *testing.T, ctx context.Context, rawDB *sql.DB, now time.Time, numSprints, numTasks int) ([]int64, func()) {
	t.Helper()
	sprintIDs := make([]int64, 0, numSprints)
	sprintKeys := make([]string, 0, numSprints)
	for i := 0; i < numSprints; i++ {
		key := fmt.Sprintf("PERFTEST-S%03d", i)
		start := now.AddDate(0, -(numSprints - i), 0)
		sprintIDs = append(sprintIDs, seedSprintForAnalytics(t, ctx, key, "completed", start, start.AddDate(0, 0, 14)))
		sprintKeys = append(sprintKeys, key)
	}
	taskNums := make([]int, 0, numTasks)
	for i := 0; i < numTasks; i++ {
		taskNum := 5000 + i
		taskID := seedTaskForAnalytics(t, ctx, taskNum, nil)
		addAssignment(t, ctx, sprintIDs[i%numSprints], "task", taskID, now.AddDate(0, -(numSprints-(i%numSprints)), 0), nil)
		taskNums = append(taskNums, taskNum)
	}
	cleanup := func() {
		for _, key := range sprintKeys {
			_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprint_assignments WHERE sprint_id IN (SELECT id FROM sprints WHERE key = ?)`, key)
			_, _ = rawDB.ExecContext(ctx, `DELETE FROM sprints WHERE key = ?`, key)
		}
		for _, n := range taskNums {
			taskKey := fmt.Sprintf("ANTEST-E99-F01-%03d", n)
			_, _ = rawDB.ExecContext(ctx, `DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key = ?)`, taskKey)
			_, _ = rawDB.ExecContext(ctx, `DELETE FROM tasks WHERE key = ?`, taskKey)
		}
	}
	return sprintIDs, cleanup
}
