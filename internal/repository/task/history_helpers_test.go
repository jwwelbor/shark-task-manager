package task

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type historyFilterFixture struct {
	task1    *models.Task
	task2    *models.Task
	agent1   string
	agent2   string
	history2 *models.TaskHistory
}

func cleanupHistoryEpicData(ctx context.Context, database *sql.DB, epicKey string) {
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-"+epicKey+"-%')")
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-"+epicKey+"-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE '"+epicKey+"-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = ?", epicKey)
}

func createHistoryTestTask(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	taskRepo *TaskRepository,
	key, title, filePath string,
	featureID int64,
	status, agentType string,
) *models.Task {
	t.Helper()
	dependsOn := "[]"
	tk := &models.Task{
		BaseEntity: models.BaseEntity{Key: key, Title: title, FilePath: &filePath},
		FeatureID:  featureID,
		Status:     models.TaskStatus(status),
		AgentType:  &agentType,
		Priority:   5,
		DependsOn:  &dependsOn,
	}
	require.NoError(t, taskRepo.Create(ctx, tk))
	t.Cleanup(func() { _, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", tk.ID) })
	return tk
}

func createHistoryRecord(
	t *testing.T,
	ctx context.Context,
	historyRepo *TaskHistoryRepository,
	taskID int64,
	oldStatus *string,
	newStatus string,
	agent, notes, rejectionReason *string,
) *models.TaskHistory {
	t.Helper()
	h := &models.TaskHistory{
		TaskID:          taskID,
		OldStatus:       oldStatus,
		NewStatus:       newStatus,
		Agent:           agent,
		Notes:           notes,
		RejectionReason: rejectionReason,
	}
	require.NoError(t, historyRepo.Create(ctx, h))
	return h
}

func seedHistoryFilterFixture(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	historyRepo *TaskHistoryRepository,
	taskRepo *TaskRepository,
) historyFilterFixture {
	t.Helper()
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND changed_by LIKE 'test-agent%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E99-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key IN ('E99-F99')")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key IN ('E99')")

	_, featureID := test.SeedTestData()
	require.NotZero(t, featureID, "featureID should not be zero after seeding")

	task1 := createHistoryTestTask(t, ctx, database, taskRepo, "T-E99-F99-901", "History Test Task 1", "docs/test/task1.md", featureID, "todo", "backend")
	task2 := createHistoryTestTask(t, ctx, database, taskRepo, "T-E99-F99-902", "History Test Task 2", "docs/test/task2.md", featureID, "todo", "frontend")

	agent1, agent2 := "test-agent-1", "test-agent-2"
	notes1, notes2 := "First transition", "Second transition"
	todo, inProgress := "todo", "in_progress"

	createHistoryRecord(t, ctx, historyRepo, task1.ID, nil, "todo", &agent1, &notes1, nil)
	time.Sleep(10 * time.Millisecond)
	history2 := createHistoryRecord(t, ctx, historyRepo, task1.ID, &todo, "in_progress", &agent1, &notes2, nil)
	time.Sleep(10 * time.Millisecond)
	createHistoryRecord(t, ctx, historyRepo, task1.ID, &inProgress, "completed", &agent1, nil, nil)
	time.Sleep(10 * time.Millisecond)
	createHistoryRecord(t, ctx, historyRepo, task2.ID, nil, "todo", &agent2, nil, nil)
	time.Sleep(10 * time.Millisecond)
	createHistoryRecord(t, ctx, historyRepo, task2.ID, &todo, "in_progress", &agent2, nil, nil)

	return historyFilterFixture{task1: task1, task2: task2, agent1: agent1, agent2: agent2, history2: history2}
}

func runBasicHistoryFilterSubtests(t *testing.T, ctx context.Context, historyRepo *TaskHistoryRepository, fx historyFilterFixture) {
	t.Helper()
	t.Run("NoFilters", func(t *testing.T) {
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Limit: 50})
		require.NoError(t, err)
		assert.GreaterOrEqual(t, len(histories), 5, "Should have at least 5 history records")
	})
	t.Run("FilterByAgent", func(t *testing.T) {
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Agent: &fx.agent1, Limit: 50})
		require.NoError(t, err)
		assert.Equal(t, 3, len(histories), "Should have 3 records for agent1")
		for _, h := range histories {
			require.NotNil(t, h.Agent)
			assert.Equal(t, fx.agent1, *h.Agent)
		}
	})
	t.Run("FilterBySince", func(t *testing.T) {
		since := fx.history2.Timestamp
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Since: &since, Limit: 50})
		require.NoError(t, err)
		assert.GreaterOrEqual(t, len(histories), 4, "Should have at least 4 records since timestamp")
		for _, h := range histories {
			assert.True(t, h.Timestamp.After(since) || h.Timestamp.Equal(since), "All timestamps should be >= since")
		}
	})
	t.Run("FilterByEpic", func(t *testing.T) {
		epicKey := "E99"
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{EpicKey: &epicKey, Limit: 50})
		require.NoError(t, err)
		assert.Equal(t, 5, len(histories), "Should have 5 records for E99")
	})
}

func runStatusAndPaginationFilterSubtests(t *testing.T, ctx context.Context, historyRepo *TaskHistoryRepository, fx historyFilterFixture) {
	t.Helper()
	t.Run("FilterByStatusChange", func(t *testing.T) {
		oldSt, newSt := "todo", "in_progress"
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{OldStatus: &oldSt, NewStatus: &newSt, Limit: 50})
		require.NoError(t, err)
		assert.Equal(t, 2, len(histories), "Should have 2 todo->in_progress transitions")
		for _, h := range histories {
			require.NotNil(t, h.OldStatus)
			assert.Equal(t, oldSt, *h.OldStatus)
			assert.Equal(t, newSt, h.NewStatus)
		}
	})
	t.Run("CombinedFilters", func(t *testing.T) {
		epicKey := "E99"
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Agent: &fx.agent1, EpicKey: &epicKey, Limit: 50})
		require.NoError(t, err)
		assert.Equal(t, 3, len(histories), "Should have 3 records for agent1 in E99")
	})
	t.Run("Pagination", func(t *testing.T) {
		page1, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Limit: 2})
		require.NoError(t, err)
		assert.LessOrEqual(t, len(page1), 2, "First page should have at most 2 records")

		page2, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Offset: 2, Limit: 2})
		require.NoError(t, err)
		if len(page1) > 0 && len(page2) > 0 {
			assert.NotEqual(t, page1[0].ID, page2[0].ID, "Pages should have different records")
		}
	})
	t.Run("DefaultLimit", func(t *testing.T) {
		histories, err := historyRepo.ListWithFilters(ctx, HistoryFilters{})
		require.NoError(t, err)
		assert.LessOrEqual(t, len(histories), 50, "Should respect default limit of 50")
	})
}

func seedRejectionHistoryEntries(t *testing.T, ctx context.Context, historyRepo *TaskHistoryRepository, taskID int64) (string, string) {
	t.Helper()
	agent1, agent2, agent3 := "developer-agent", "qa-agent", "test-agent"
	oldStatus := "ready_for_review"
	reason2 := "Code quality issues: missing test coverage"
	reason3 := "Tests fail on empty input validation"

	createHistoryRecord(t, ctx, historyRepo, taskID, nil, "in_progress", &agent1, nil, nil)
	time.Sleep(10 * time.Millisecond)
	createHistoryRecord(t, ctx, historyRepo, taskID, &oldStatus, "in_progress", &agent2, nil, &reason2)
	time.Sleep(10 * time.Millisecond)
	createHistoryRecord(t, ctx, historyRepo, taskID, &oldStatus, "in_progress", &agent3, nil, &reason3)
	return reason2, reason3
}
