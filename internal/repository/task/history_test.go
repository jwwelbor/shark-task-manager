package task

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTaskHistoryRepository_ListWithFilters tests filtering history records
func TestTaskHistoryRepository_ListWithFilters(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)
	taskRepo := NewTaskRepository(db)

	fx := seedHistoryFilterFixture(t, ctx, database, historyRepo, taskRepo)
	runBasicHistoryFilterSubtests(t, ctx, historyRepo, fx)
	runStatusAndPaginationFilterSubtests(t, ctx, historyRepo, fx)
}

// TestTaskHistoryRepository_ListWithFilters_EmptyResults tests that empty results are handled correctly
func TestTaskHistoryRepository_ListWithFilters_EmptyResults(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewTaskHistoryRepository(db)

	// Filter by non-existent agent
	nonExistentAgent := "non-existent-agent-xyz"
	filters := HistoryFilters{
		Agent: &nonExistentAgent,
		Limit: 50,
	}

	histories, err := repo.ListWithFilters(ctx, filters)
	require.NoError(t, err)
	assert.Empty(t, histories, "Should return empty slice for non-existent agent")
}

// TestGetHistoryByTaskKey tests retrieving task history by task key
func TestGetHistoryByTaskKey(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)
	taskRepo := NewTaskRepository(db)

	cleanupHistoryEpicData(ctx, database, "E99")
	epicID, featureID := test.SeedTestData()
	require.NotZero(t, epicID, "epicID should not be zero after seeding")
	require.NotZero(t, featureID, "featureID should not be zero after seeding")

	tk, err := taskRepo.GetByKey(ctx, "T-E99-F99-001")
	require.NoError(t, err, "Failed to get test task")
	t.Cleanup(func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", tk.ID)
	})

	agent1, notes1 := "test-agent-1", "Started working on the task"
	agent2, notes2 := "test-agent-2", "Completed the implementation"
	oldStatus := "in_progress"
	createHistoryRecord(t, ctx, historyRepo, tk.ID, nil, "in_progress", &agent1, &notes1, nil)
	time.Sleep(10 * time.Millisecond)
	createHistoryRecord(t, ctx, historyRepo, tk.ID, &oldStatus, "ready_for_review", &agent2, &notes2, nil)

	histories, err := historyRepo.GetHistoryByTaskKey(ctx, "T-E99-F99-001")
	require.NoError(t, err, "Failed to get history by task key")
	require.Len(t, histories, 2, "Expected 2 history records")

	assert.Equal(t, "in_progress", histories[0].NewStatus)
	assert.Equal(t, "ready_for_review", histories[1].NewStatus)
	require.NotNil(t, histories[0].Agent)
	assert.Equal(t, agent1, *histories[0].Agent)
	require.NotNil(t, histories[0].Notes)
	assert.Equal(t, notes1, *histories[0].Notes)
	require.NotNil(t, histories[1].Agent)
	assert.Equal(t, agent2, *histories[1].Agent)
	require.NotNil(t, histories[1].Notes)
	assert.Equal(t, notes2, *histories[1].Notes)
}

// TestGetHistoryByTaskKeyNotFound tests getting history for non-existent task
func TestGetHistoryByTaskKeyNotFound(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)

	// Try to get history for non-existent task
	histories, err := historyRepo.GetHistoryByTaskKey(ctx, "T-E99-F99-999")

	// Should not error, just return empty slice
	assert.NoError(t, err)
	assert.Empty(t, histories)
}

// TestGetHistoryByTaskKeyEmptyHistory tests getting history for task with no history
func TestGetHistoryByTaskKeyEmptyHistory(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)
	taskRepo := NewTaskRepository(db)

	// Seed test data first
	test.SeedTestData()

	// Clean up existing test data (history only, not the task)
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key = 'T-E99-F99-002')")

	// Get the existing test task
	task, err := taskRepo.GetByKey(ctx, "T-E99-F99-002")
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Get history - should be empty
	histories, err := historyRepo.GetHistoryByTaskKey(ctx, "T-E99-F99-002")
	assert.NoError(t, err)
	assert.Empty(t, histories)

	// No cleanup needed - using seeded data
	_ = task
}

// TestTaskHistoryRepository_CreateWithRejectionReason tests creating history with rejection reason
func TestTaskHistoryRepository_CreateWithRejectionReason(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)
	taskRepo := NewTaskRepository(db)

	cleanupHistoryEpicData(ctx, database, "E98")
	epicID, featureID := test.SeedTestDataWithKeys("E98", "E98-F98")
	require.NotZero(t, epicID)
	require.NotZero(t, featureID)

	tk := createHistoryTestTask(t, ctx, database, taskRepo, "T-E98-F98-101", "Task to be rejected", "docs/test/rejection_task.md", featureID, "ready_for_review", "backend")

	oldStatus := "ready_for_review"
	rejectionReason := "Missing error handling on line 67. Add null check and return error to caller."
	agent := "code-reviewer-agent"
	history := createHistoryRecord(t, ctx, historyRepo, tk.ID, &oldStatus, "in_progress", &agent, nil, &rejectionReason)
	require.NotZero(t, history.ID, "history ID should be set after creation")

	retrieved, err := historyRepo.GetByID(ctx, history.ID)
	require.NoError(t, err)
	require.NotNil(t, retrieved)
	assert.Equal(t, tk.ID, retrieved.TaskID)
	assert.Equal(t, oldStatus, *retrieved.OldStatus)
	assert.Equal(t, "in_progress", retrieved.NewStatus)
	assert.NotNil(t, retrieved.RejectionReason)
	assert.Equal(t, rejectionReason, *retrieved.RejectionReason)
}

// TestTaskHistoryRepository_CreateWithoutRejectionReason tests creating history without rejection reason
func TestTaskHistoryRepository_CreateWithoutRejectionReason(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)
	taskRepo := NewTaskRepository(db)

	// Clean up existing test data
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E97-%')")
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E97-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E97-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E97'")

	// Seed test data
	epicID, featureID := test.SeedTestDataWithKeys("E97", "E97-F97")
	require.NotZero(t, epicID)
	require.NotZero(t, featureID)

	// Create test task
	agentBackend := "backend"
	filePath := "docs/test/normal_task.md"
	dependsOn := "[]"
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E97-F97-101",
		Title: "Normal task",

		FilePath: &filePath}, FeatureID: featureID,

		Status:    models.TaskStatus("todo"),
		AgentType: &agentBackend,
		Priority:  5,
		DependsOn: &dependsOn,
	}
	err := taskRepo.Create(ctx, task)
	require.NoError(t, err)
	defer func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", task.ID)
	}()

	// Create history WITHOUT rejection reason (forward transition)
	agent := "developer-agent"
	history := &models.TaskHistory{
		TaskID:    task.ID,
		OldStatus: nil,
		NewStatus: string(models.TaskStatus("in_progress")),
		Agent:     &agent,
		// RejectionReason is nil - not a rejection
	}

	err = historyRepo.Create(ctx, history)
	require.NoError(t, err)
	require.NotZero(t, history.ID)

	// Verify the history record was created without rejection reason
	retrieved, err := historyRepo.GetByID(ctx, history.ID)
	require.NoError(t, err)
	require.NotNil(t, retrieved)
	assert.Nil(t, retrieved.RejectionReason, "rejection reason should be nil for non-rejection transitions")
}

// TestTaskHistoryRepository_GetRejectionHistoryForTask tests retrieving only rejection records for a task
func TestTaskHistoryRepository_GetRejectionHistoryForTask(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	historyRepo := NewTaskHistoryRepository(db)
	taskRepo := NewTaskRepository(db)

	cleanupHistoryEpicData(ctx, database, "E96")
	epicID, featureID := test.SeedTestDataWithKeys("E96", "E96-F96")
	require.NotZero(t, epicID)
	require.NotZero(t, featureID)

	tk := createHistoryTestTask(t, ctx, database, taskRepo, "T-E96-F96-101", "Task with rejection history", "docs/test/rejection_history_task.md", featureID, "in_progress", "backend")
	reason2, reason3 := seedRejectionHistoryEntries(t, ctx, historyRepo, tk.ID)

	rejections, err := historyRepo.GetRejectionHistoryForTask(ctx, tk.ID)
	require.NoError(t, err)
	require.NotNil(t, rejections)
	require.Len(t, rejections, 2, "should have exactly 2 rejection records")
	assert.NotNil(t, rejections[0].RejectionReason)
	assert.NotNil(t, rejections[1].RejectionReason)

	reasons := make(map[string]bool)
	for _, r := range rejections {
		if r.RejectionReason != nil {
			reasons[*r.RejectionReason] = true
		}
	}
	assert.Contains(t, reasons, reason2)
	assert.Contains(t, reasons, reason3)
}
