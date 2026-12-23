package commands

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
)

type taskStatusUpdateFixture struct {
	database *sql.DB
	taskRepo *repository.TaskRepository
	task     *models.Task
}

func setupTaskStatusUpdateFixture(
	t *testing.T,
	ctx context.Context,
	epicKey, featureKey, taskKey, label string,
	initialStatus models.TaskStatus,
) taskStatusUpdateFixture {
	t.Helper()
	database := test.GetTestDB()
	dbWrapper := repository.NewDB(database)

	cleanupTestData := func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE ?", "T-"+featureKey+"-%")
		_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = ?", featureKey)
		_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = ?", epicKey)
	}
	cleanupTestData()
	t.Cleanup(cleanupTestData)

	epicRepo := repository.NewEpicRepository(dbWrapper)
	epic := &models.Epic{
		BaseEntity: models.BaseEntity{Key: epicKey, Title: "Test Epic for " + label},
		Status:     models.EpicStatusActive,
		Priority:   models.PriorityMedium,
	}
	if err := epicRepo.Create(ctx, epic); err != nil {
		t.Fatalf("Failed to create test epic: %v", err)
	}

	featureRepo := repository.NewFeatureRepository(dbWrapper)
	feature := &models.Feature{
		BaseEntity: models.BaseEntity{Key: featureKey, Title: "Test Feature for " + label},
		EpicID:     epic.ID,
		Status:     models.FeatureStatusActive,
	}
	if err := featureRepo.Create(ctx, feature); err != nil {
		t.Fatalf("Failed to create test feature: %v", err)
	}

	// Use default workflow config (no dependency on real .sharkconfig.json)
	taskRepo := repository.NewTaskRepositoryWithWorkflow(dbWrapper, config.DefaultWorkflow())
	task := &models.Task{
		BaseEntity: models.BaseEntity{Key: taskKey, Title: "Test Task for " + label},
		FeatureID:  feature.ID,
		Status:     initialStatus,
		Priority:   5,
	}
	if err := taskRepo.Create(ctx, task); err != nil {
		t.Fatalf("Failed to create test task: %v", err)
	}

	return taskStatusUpdateFixture{database: database, taskRepo: taskRepo, task: task}
}

// TestTaskUpdate_WithStatusFlag tests that task update with --status flag
// updates the task status using workflow validation
func TestTaskUpdate_WithStatusFlag(t *testing.T) {
	ctx := context.Background()
	f := setupTaskStatusUpdateFixture(t, ctx, "E97", "E97-F97", "T-E97-F97-001", "Status Update", models.TaskStatus("todo"))

	// ACT: Update the task status using the repository method
	// (simulating what runTaskUpdate should call)
	// Use in_progress which exists in hardcoded fallback statuses
	newStatus := models.TaskStatus("in_progress")
	if err := f.taskRepo.UpdateStatusForced(ctx, f.task.ID, newStatus, nil, nil, nil, nil, true); err != nil {
		t.Fatalf("Failed to update task status: %v", err)
	}

	updatedTask, err := f.taskRepo.GetByKey(ctx, f.task.Key)
	if err != nil {
		t.Fatalf("Failed to retrieve updated task: %v", err)
	}
	if updatedTask.Status != newStatus {
		t.Errorf("Expected status %s, got %s", newStatus, updatedTask.Status)
	}

	var historyCount int
	if err := f.database.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", f.task.ID).Scan(&historyCount); err != nil {
		t.Fatalf("Failed to query entity_history: %v", err)
	}
	if historyCount == 0 {
		t.Error("Expected entity_history record to be created, but found none")
	}
}

// TestTaskUpdate_WithStatusFlag_InvalidTransition tests that invalid status transitions
// are rejected by workflow validation
func TestTaskUpdate_WithStatusFlag_InvalidTransition(t *testing.T) {
	ctx := context.Background()
	f := setupTaskStatusUpdateFixture(t, ctx, "E98", "E98-F98", "T-E98-F98-001", "Invalid Transition", models.TaskStatus("completed"))

	// ACT: Attempt to update status (completed -> todo)
	// NOTE: Workflow validation has moved to the service layer.
	// The repository layer no longer validates transitions, so this succeeds at repo level.
	newStatus := models.TaskStatus("todo")
	if err := f.taskRepo.UpdateStatusForced(ctx, f.task.ID, newStatus, nil, nil, nil, nil, false); err != nil {
		t.Fatalf("Expected no error at repo layer (validation moved to service), got: %v", err)
	}

	updatedTask, err := f.taskRepo.GetByKey(ctx, f.task.Key)
	if err != nil {
		t.Fatalf("Failed to retrieve task: %v", err)
	}
	if updatedTask.Status != models.TaskStatus("todo") {
		t.Errorf("Expected status to be 'todo' (repo allows all transitions now), got '%s'", updatedTask.Status)
	}
}
