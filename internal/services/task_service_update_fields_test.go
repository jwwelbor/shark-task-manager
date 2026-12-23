package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// TC-SVC-A through TC-SVC-E: Size field propagation (E07-F42-005)
// ============================================================================

// svcSizeIntPtr is a local helper for creating *int pointers in size tests.
func svcSizeIntPtr(n int) *int { return &n }

func TestTaskService_UpdateTask_SetsSize(t *testing.T) {
	// TC-SVC-C: UpdateTask with Size=ptr(8) updates the field.
	var capturedTask *models.Task
	agentType := "developer"
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task", Size: svcSizeIntPtr(3)},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	size := 8
	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{
		Size: &size,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	require.NotNil(t, capturedTask.Size)
	assert.Equal(t, 8, *capturedTask.Size)
}

func TestTaskService_UpdateTask_ClearSize(t *testing.T) {
	// TC-SVC-B: UpdateTask with ClearSize=true sets model.Size = nil.
	var capturedTask *models.Task
	agentType := "developer"
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task", Size: svcSizeIntPtr(5)},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{
		ClearSize: true,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	assert.Nil(t, capturedTask.Size, "ClearSize=true should set Size to nil")
}

func TestTaskService_UpdateTask_NoSizeChange(t *testing.T) {
	// TC-SVC-D: UpdateTask with neither Size nor ClearSize leaves size unchanged.
	var capturedTask *models.Task
	existingSize := 3
	agentType := "developer"
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task", Size: &existingSize},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	require.NotNil(t, capturedTask.Size, "size should remain unchanged")
	assert.Equal(t, 3, *capturedTask.Size)
}

// TestTaskService_UpdateTask_ClearSizePrecedence verifies spec D5:
// ClearSize=true takes precedence over a simultaneously-set Size value.
// When both ClearSize=true and Size=ptr(8) are provided, the entity.Size is nil.
func TestTaskService_UpdateTask_ClearSizePrecedence(t *testing.T) {
	// TC-SVC-B (extended): ClearSize=true wins over a non-nil Size input.
	var capturedTask *models.Task
	existingSize := 3
	agentType := "developer"
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task", Size: &existingSize},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Set BOTH ClearSize=true AND Size=ptr(8) simultaneously — ClearSize must win (spec D5)
	newSize := 8
	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{
		ClearSize: true,
		Size:      &newSize,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	assert.Nil(t, capturedTask.Size,
		"ClearSize=true must take precedence over Size=ptr(8) — spec D5 contract")
}

// ============================================================================
// B048: task update --depends-on is a no-op — regression tests
// ============================================================================
//
// Prior to the fix, UpdateTask never applied updates.DependsOn to the task
// model at all (the field didn't even exist on TaskUpdates), so the repo's
// Update() was called with the dependency column silently unchanged despite
// the command reporting success. These tests exercise UpdateTask directly
// (the production entry point used by `shark task update --depends-on`),
// not the repository layer, so they would fail against the pre-fix service.

func TestTaskService_UpdateTask_SetsDependsOn(t *testing.T) {
	var capturedTask *models.Task
	agentType := "developer"
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task"},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	deps := `["T-E07-F01-002"]`
	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{
		DependsOn: &deps,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	require.NotNil(t, capturedTask.DependsOn, "DependsOn must be persisted to the task passed to the repository")
	assert.Equal(t, deps, *capturedTask.DependsOn)
}

func TestTaskService_UpdateTask_ClearDependsOn(t *testing.T) {
	var capturedTask *models.Task
	clearCalled := false
	agentType := "developer"
	existingDeps := `["T-E07-F01-002"]`
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task"},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
				DependsOn:  &existingDeps,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
		UpdateClearingDependenciesFunc: func(ctx context.Context, task *models.Task, skipResequence bool) error {
			clearCalled = true
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{
		ClearDependsOn: true,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	assert.True(t, clearCalled, "ClearDependsOn must use the relationship-clearing repository path")
	assert.Nil(t, capturedTask.DependsOn, "ClearDependsOn=true should set DependsOn to nil")
}

func TestTaskService_UpdateTask_NoDependsOnChange(t *testing.T) {
	var capturedTask *models.Task
	agentType := "developer"
	existingDeps := `["T-E07-F01-002"]`
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task"},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
				DependsOn:  &existingDeps,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	require.NotNil(t, capturedTask.DependsOn, "depends_on should remain unchanged")
	assert.Equal(t, existingDeps, *capturedTask.DependsOn)
}

func TestTaskService_UpdateTask_ClearDependsOnPrecedence(t *testing.T) {
	var capturedTask *models.Task
	agentType := "developer"
	existingDeps := `["T-E07-F01-002"]`
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Existing Task"},
				Status:     "todo",
				AgentType:  &agentType,
				Priority:   5,
				DependsOn:  &existingDeps,
			}, nil
		},
		UpdateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	newDeps := `["T-E07-F01-003"]`
	task, err := svc.UpdateTask(context.Background(), "T-E07-F01-001", TaskUpdates{
		ClearDependsOn: true,
		DependsOn:      &newDeps,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Update must be called")
	assert.Nil(t, capturedTask.DependsOn,
		"ClearDependsOn=true must take precedence over a simultaneously-set DependsOn value")
}
