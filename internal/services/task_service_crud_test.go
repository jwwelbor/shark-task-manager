package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
)

// ============================================================================
// CreateTask Tests
// ============================================================================

func TestTaskService_CreateTask_Happy_Path(t *testing.T) {
	// Arrange: Create mocks
	var capturedTask *models.Task
	mockRepo := &MockTaskRepository{
		CreateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			task.ID = 1 // Simulate DB assigning ID
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "Test Task",
		AgentType:  "backend",
		Priority:   5,
	}

	// Act: Create task
	task, _, err := svc.CreateTask(context.Background(), input)

	// Assert: Success
	assert.NoError(t, err)
	assert.NotNil(t, task)
	assert.Equal(t, "Test Task", task.Title)
	assert.Equal(t, 5, task.Priority)
	assert.NotNil(t, capturedTask)
}

func TestTaskService_CreateTask_Empty_Title(t *testing.T) {
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "", // Empty title
		AgentType:  "backend",
		Priority:   5,
	}

	task, _, err := svc.CreateTask(context.Background(), input)

	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "title")
}

func TestTaskService_CreateTask_Missing_Epic_Key(t *testing.T) {
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "", // Missing epic key
		FeatureKey: "F01",
		Title:      "Test Task",
		AgentType:  "backend",
		Priority:   5,
	}

	task, _, err := svc.CreateTask(context.Background(), input)

	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "epic")
}

func TestTaskService_CreateTask_Missing_Feature_Key(t *testing.T) {
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "", // Missing feature key
		Title:      "Test Task",
		AgentType:  "backend",
		Priority:   5,
	}

	task, _, err := svc.CreateTask(context.Background(), input)

	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "feature")
}

func TestTaskService_CreateTask_Invalid_Priority(t *testing.T) {
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "Test Task",
		AgentType:  "backend",
		Priority:   15, // Invalid: > 10
	}

	task, _, err := svc.CreateTask(context.Background(), input)

	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "priority")
}

func TestTaskService_CreateTask_Default_Priority(t *testing.T) {
	mockRepo := &MockTaskRepository{
		CreateFunc: func(ctx context.Context, task *models.Task) error {
			task.ID = 1
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "Test Task",
		AgentType:  "backend",
		// Priority not set - should default
	}

	task, _, err := svc.CreateTask(context.Background(), input)

	assert.NoError(t, err)
	assert.Equal(t, 5, task.Priority) // Default priority
}

func TestTaskService_CreateTask_Repository_Error(t *testing.T) {
	mockRepo := &MockTaskRepository{
		CreateFunc: func(ctx context.Context, task *models.Task) error {
			return errors.New("database error")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	input := CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "Test Task",
		AgentType:  "backend",
		Priority:   5,
	}

	task, _, err := svc.CreateTask(context.Background(), input)

	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "failed to create")
}

// ============================================================================
// GetTask Tests
// ============================================================================

func TestTaskService_GetTask_Found(t *testing.T) {
	expectedTask := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key:   "T-E07-F01-001",
		Title: "Test Task"}, Status: models.TaskStatus("todo"),
	}

	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			// Service passes key as-is, without modifying it
			return expectedTask, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, err := svc.GetTask(context.Background(), "E07-F01-001")

	assert.NoError(t, err)
	assert.NotNil(t, task)
	assert.Equal(t, "Test Task", task.Title)
	assert.Equal(t, int64(1), task.ID)
}

func TestTaskService_GetTask_NotFound(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return nil, sql.ErrNoRows
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, err := svc.GetTask(context.Background(), "E07-F01-999")

	assert.Error(t, err)
	assert.Nil(t, task)
	assert.Contains(t, err.Error(), "failed to get task")
}

// ============================================================================
// DeleteTask Tests
// ============================================================================

func TestTaskService_DeleteTask_Success(t *testing.T) {
	taskToDelete := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
		Key: "E07-F01-001"},
	}

	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return taskToDelete, nil
		},
		GetTaskDependentsFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			return []*models.Task{}, nil // No dependents
		},
		DeleteFunc: func(ctx context.Context, id int64) error {
			assert.Equal(t, int64(1), id)
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	err := svc.DeleteTask(context.Background(), "E07-F01-001")

	assert.NoError(t, err)
}

func TestTaskService_DeleteTask_Not_Found(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return nil, fmt.Errorf("not found")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	err := svc.DeleteTask(context.Background(), "E07-F01-999")

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to delete")
}

func TestTaskService_DeleteTask_Has_Dependents(t *testing.T) {
	// Arrange: Task has dependents
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key: "T-E07-F01-001"},
			}, nil
		},
		GetTaskDependentsFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			// Return dependent tasks
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "T-E07-F01-002"}, Status: models.TaskStatus("todo")},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Attempt to delete task with dependents
	err := svc.DeleteTask(context.Background(), "T-E07-F01-001")

	// Assert: Error returned (has dependents)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "dependent")
}

func TestTaskService_DeleteTask_Delete_Error(t *testing.T) {
	// Arrange: Delete operation fails
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key: "E07-F01-001"},
			}, nil
		},
		GetTaskDependentsFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			return []*models.Task{}, nil // No dependents
		},
		DeleteFunc: func(ctx context.Context, id int64) error {
			return fmt.Errorf("database error")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Attempt to delete
	err := svc.DeleteTask(context.Background(), "E07-F01-001")

	// Assert: Database error returned
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to delete")
}
