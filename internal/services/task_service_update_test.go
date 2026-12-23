package services

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// UpdateTask Tests
// ============================================================================

func TestTaskService_UpdateTask_Update_Title(t *testing.T) {
	existingTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key:   "T-E07-F01-001",
		Title: "Old Title"}, Priority: 5,
		Status: models.TaskStatus("todo"),
	}

	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return existingTask, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			assert.Equal(t, "New Title", task.Title)
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newTitle := "New Title"
	updates := TaskUpdates{
		Title: &newTitle,
	}

	task, err := svc.UpdateTask(context.Background(), "E07-F01-001", updates)

	assert.NoError(t, err)
	assert.NotNil(t, task)
	assert.Equal(t, "New Title", task.Title)
	assert.Equal(t, 5, task.Priority) // Priority should not change
}

func TestTaskService_UpdateTask_Multiple_Fields(t *testing.T) {
	existingTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key:   "T-E07-F01-001",
		Title: "Old Title"}, Priority: 5,
		Status: models.TaskStatus("todo"),
	}

	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return existingTask, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newTitle := "New Title"
	newPriority := 8
	updates := TaskUpdates{
		Title:    &newTitle,
		Priority: &newPriority,
	}

	task, err := svc.UpdateTask(context.Background(), "E07-F01-001", updates)

	assert.NoError(t, err)
	assert.Equal(t, "New Title", task.Title)
	assert.Equal(t, 8, task.Priority)
}

// TestTaskService_UpdateTask_SkipResequence_DispatchesToNoResequence verifies that
// when TaskUpdates.SkipResequence is true (set by `--parallel`), the service calls
// repo.UpdateNoResequence instead of repo.Update, preserving sibling orders.
func TestTaskService_UpdateTask_SkipResequence_DispatchesToNoResequence(t *testing.T) {
	existingOrder := 1
	existingTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key: "T-E07-F01-002", Title: "B"},
		Priority:       5,
		Status:         models.TaskStatus("todo"),
		ExecutionOrder: &existingOrder,
	}

	updateCalled := false
	noResequenceCalled := false
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return existingTask, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			updateCalled = true
			return nil
		},
		UpdateNoResequenceFunc: func(ctx context.Context, task *models.Task) error {
			noResequenceCalled = true
			require.NotNil(t, task.ExecutionOrder)
			assert.Equal(t, 2, *task.ExecutionOrder)
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newOrder := 2
	_, err := svc.UpdateTask(context.Background(), "E07-F01-002", TaskUpdates{
		ExecutionOrder: &newOrder,
		SkipResequence: true,
	})
	assert.NoError(t, err)
	assert.True(t, noResequenceCalled, "expected UpdateNoResequence to be called when SkipResequence=true")
	assert.False(t, updateCalled, "expected Update to NOT be called when SkipResequence=true")
}

// TestTaskService_UpdateTask_DefaultDispatchesToUpdate verifies that the default
// (no --parallel) path still calls repo.Update so the existing cascade behavior
// is preserved.
func TestTaskService_UpdateTask_DefaultDispatchesToUpdate(t *testing.T) {
	existingOrder := 1
	existingTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key: "T-E07-F01-003", Title: "C"},
		Priority:       5,
		Status:         models.TaskStatus("todo"),
		ExecutionOrder: &existingOrder,
	}

	updateCalled := false
	noResequenceCalled := false
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return existingTask, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			updateCalled = true
			return nil
		},
		UpdateNoResequenceFunc: func(ctx context.Context, task *models.Task) error {
			noResequenceCalled = true
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newOrder := 2
	_, err := svc.UpdateTask(context.Background(), "E07-F01-003", TaskUpdates{
		ExecutionOrder: &newOrder,
		// SkipResequence intentionally omitted
	})
	assert.NoError(t, err)
	assert.True(t, updateCalled, "expected Update to be called when SkipResequence is false")
	assert.False(t, noResequenceCalled, "expected UpdateNoResequence to NOT be called when SkipResequence is false")
}

func TestTaskService_UpdateTask_Partial_Update(t *testing.T) {
	existingTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key:   "T-E07-F01-001",
		Title: "Old Title"}, Priority: 5,
		Status: models.TaskStatus("todo"),
	}

	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return existingTask, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newTitle := "New Title"
	updates := TaskUpdates{
		Title: &newTitle,
		// Priority is nil - should not be updated
	}

	task, err := svc.UpdateTask(context.Background(), "E07-F01-001", updates)

	assert.NoError(t, err)
	assert.Equal(t, "New Title", task.Title)
	assert.Equal(t, 5, task.Priority) // Original priority preserved
}

func TestTaskService_UpdateTask_FilePath(t *testing.T) {
	existingTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key:   "T-E07-F01-001",
		Title: "Task With File"}, Priority: 5,
		Status: models.TaskStatus("todo"),
	}

	var capturedTask *models.Task
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return existingTask, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newPath := "docs/plan/E07/F01/tasks/custom-path.md"
	updates := TaskUpdates{
		FilePath: &newPath,
	}

	task, err := svc.UpdateTask(context.Background(), "E07-F01-001", updates)

	assert.NoError(t, err)
	assert.NotNil(t, task)
	assert.NotNil(t, task.FilePath)
	assert.Equal(t, newPath, *task.FilePath)
	assert.NotNil(t, capturedTask)
	assert.Equal(t, newPath, *capturedTask.FilePath)
	assert.Equal(t, "Task With File", task.Title) // Other fields unchanged
}

func TestTaskService_UpdateTask_Not_Found(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return nil, fmt.Errorf("not found")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newTitle := "New Title"
	updates := TaskUpdates{
		Title: &newTitle,
	}

	task, err := svc.UpdateTask(context.Background(), "E07-F01-999", updates)

	assert.Error(t, err)
	assert.Nil(t, task)
}

func TestTaskService_UpdateTask_Invalid_Priority(t *testing.T) {
	// Arrange: Update with invalid priority
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key:   "T-E07-F01-001",
				Title: "Test Task"}, Priority: 5,
				Status: models.TaskStatus("todo"),
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	invalidPriority := 15 // > 10
	updates := TaskUpdates{
		Priority: &invalidPriority,
	}

	// Act: Attempt to update with invalid priority
	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", updates)

	// Assert: Validation error
	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "priority")
}

func TestTaskService_UpdateTask_Update_Error(t *testing.T) {
	// Arrange: Repository update fails
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key:   "T-E07-F01-001",
				Title: "Old Title"}, Priority: 5,
				Status: models.TaskStatus("todo"),
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			return fmt.Errorf("database error")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newTitle := "New Title"
	updates := TaskUpdates{
		Title: &newTitle,
	}

	// Act: Attempt to update
	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", updates)

	// Assert: Database error returned
	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "database error")
}
