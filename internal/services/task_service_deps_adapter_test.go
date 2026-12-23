package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// ValidateDependencies Tests (T-E15-F04-002)
// ============================================================================

// TestTaskService_ValidateDependencies_NoDependencies tests tasks without dependencies
func TestTaskService_ValidateDependencies_NoDependencies(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetTaskDependenciesFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			return []*models.Task{}, nil // No dependencies
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Validate task with no dependencies
	err := svc.ValidateDependencies(context.Background(), "E15-F04-001", "in_development")

	// Assert: Validation passes
	assert.NoError(t, err)
}

func TestTaskService_ValidateDependencies_ChecksPrerequisites(t *testing.T) {
	dependentsCalled := false
	mockRepo := &MockTaskRepository{
		GetTaskDependenciesFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-000"}, Status: models.TaskStatus("todo")},
			}, nil
		},
		GetTaskDependentsFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			dependentsCalled = true
			return []*models.Task{}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	err := svc.ValidateDependencies(context.Background(), "E15-F04-001", "in_development")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "dependency not met")
	assert.False(t, dependentsCalled, "ValidateDependencies must inspect prerequisites, not dependents")
}

// TC-F09-045: makeResolveActionFn returns callback with task placeholders
func TestTaskService_makeResolveActionFn_TaskEntity(t *testing.T) {
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	fn := svc.makeResolveActionFn(context.Background())
	assert.NotNil(t, fn)

	task := &models.Task{
		BaseEntity: models.BaseEntity{ID: 28, Key: "T-E07-F01-028", Title: "Test Task"},
		Status:     "todo",
	}

	// Without configured actions, should return nil (no panic)
	result := fn(task, "in_progress")
	// Result is nil because no action is configured in the test workflow
	_ = result
}

// TC-F09-046: makeResolveActionFn callback handles non-Task entity
func TestTaskService_makeResolveActionFn_NonTaskEntity(t *testing.T) {
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	fn := svc.makeResolveActionFn(context.Background())
	assert.NotNil(t, fn)

	// Pass an Epic instead of Task
	epic := &models.Epic{
		BaseEntity: models.BaseEntity{ID: 1, Key: "E01"},
		Status:     "todo",
	}

	result := fn(epic, "in_progress")
	assert.Nil(t, result, "makeResolveActionFn should return nil for non-Task entity")
}

// TC-F09-048: GetNextStatus delegates to entitySvc.GetNextStatus
func TestTaskService_GetNextStatus_DelegatesToEntityService(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 30, Key: "T-E07-F01-030"},
				Status:     "todo",
				FeatureID:  10,
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	info, err := svc.GetNextStatus(context.Background(), "T-E07-F01-030")

	assert.NoError(t, err)
	assert.NotNil(t, info)
	assert.Equal(t, models.EntityTypeTask, info.EntityType)
	assert.Equal(t, "T-E07-F01-030", info.EntityKey)
	assert.Equal(t, "todo", info.CurrentStatus)
}

// TC-F09-050: GetNextStatus for terminal status
func TestTaskService_GetNextStatus_TerminalStatus(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 31, Key: "T-E07-F01-031"},
				Status:     "completed",
				FeatureID:  10,
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	info, err := svc.GetNextStatus(context.Background(), "T-E07-F01-031")

	assert.NoError(t, err)
	assert.NotNil(t, info)
	assert.True(t, info.IsTerminal)
	assert.Empty(t, info.AvailableTransitions)
}

func TestTaskService_GetNextStatus_BlocksUnmetDependencies(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 32, Key: "T-E07-F01-032"},
				Status:     "todo",
				FeatureID:  10,
			}, nil
		},
		GetTaskDependenciesFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "T-E07-F01-031"}, Status: models.TaskStatus("in_progress")},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	info, err := svc.GetNextStatus(context.Background(), "T-E07-F01-032")

	assert.Nil(t, info)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dependency not met")
}

// TestTaskEntityRepoAdapter_UpdateStatusIfCurrent_ProductionPathIsGuarded
// locks in the fix for the advance_guard bypass defect: taskEntityRepoAdapter
// is constructed with a non-nil opts field on every real TransitionStatus
// call (see makeTaskEntityAdapter), so UpdateStatusIfCurrent's opts != nil
// branch is what production always executes. That branch previously called
// StatusUpdateRaw unconditionally (no SQL-level status guard at all),
// silently degrading the compare-and-swap to a stale Go-level cache check.
// This test fails if that branch ever again calls StatusUpdateRaw without
// params.Guarded set, or with the wrong OldStatus.
func TestTaskEntityRepoAdapter_UpdateStatusIfCurrent_ProductionPathIsGuarded(t *testing.T) {
	var capturedParams models.StatusUpdateParams
	var captured bool
	mockRepo := &MockTaskRepository{
		StatusUpdateRawFunc: func(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
			capturedParams = params
			captured = true
			return nil, nil
		},
	}

	adapter := &taskEntityRepoAdapter{
		repo: mockRepo,
		opts: &statusTransitionOpts{}, // non-nil: mirrors makeTaskEntityAdapter's real construction
		lastTask: &models.Task{
			BaseEntity: models.BaseEntity{ID: 42, Key: "T-E07-F01-001"},
			Status:     "in_progress",
		},
	}

	ok, err := adapter.UpdateStatusIfCurrent(context.Background(), 42, "in_progress", "completed")

	require.NoError(t, err)
	assert.True(t, ok)
	require.True(t, captured, "StatusUpdateRaw must have been called")
	assert.True(t, capturedParams.Guarded,
		"production path (opts != nil) must set Guarded:true so the UPDATE's WHERE clause enforces the compare-and-swap atomically, not a prior Go-level read")
	assert.Equal(t, "in_progress", capturedParams.OldStatus,
		"OldStatus must be the caller's expected status so the SQL guard checks against it, not a possibly-stale cached read")
}

// TestTaskEntityRepoAdapter_UpdateStatusIfCurrent_StaleRejectionPropagates
// proves that when the repository reports the guarded update lost the race
// (models.ErrGuardedUpdateStale), the adapter reports (false, nil) rather
// than surfacing the sentinel as a hard error or — worse — reporting success.
func TestTaskEntityRepoAdapter_UpdateStatusIfCurrent_StaleRejectionPropagates(t *testing.T) {
	mockRepo := &MockTaskRepository{
		StatusUpdateRawFunc: func(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
			return nil, models.ErrGuardedUpdateStale
		},
	}

	adapter := &taskEntityRepoAdapter{
		repo: mockRepo,
		opts: &statusTransitionOpts{},
		lastTask: &models.Task{
			BaseEntity: models.BaseEntity{ID: 42, Key: "T-E07-F01-001"},
			Status:     "in_progress",
		},
	}

	ok, err := adapter.UpdateStatusIfCurrent(context.Background(), 42, "in_progress", "completed")

	require.NoError(t, err, "a lost CAS race is a normal (false, nil) outcome, not an error")
	assert.False(t, ok)
}

// ---------------------------------------------------------------------------
// ValidateDependencies terminal-status regression tests
//
// "Is this dependency satisfied?" must be answered by
// workflow.Service.IsTerminalStatus for the *task* level, not by a hardcoded
// completed/archived pair. These tests fail if the literal is reintroduced.
// ---------------------------------------------------------------------------

// taskShippedWorkflowConfig renames the task terminal status to "shipped" and
// deliberately leaves "completed" a non-terminal status, so a hardcoded
// completed/archived check gives the opposite answer to the configured one.
const taskShippedWorkflowConfig = `{
  "task_workflow": {
    "statuses": ["todo", "completed", "shipped"],
    "status_flow": {
      "todo": ["completed"],
      "completed": ["shipped"],
      "shipped": []
    },
    "special_statuses": {
      "_start_": ["todo"],
      "_complete_": ["shipped"]
    },
    "status_metadata": {
      "todo": {"color": "gray", "phase": "planning"},
      "completed": {"color": "blue", "phase": "review"},
      "shipped": {"color": "green", "phase": "done"}
    }
  }
}`

func newValidateDepsService(t *testing.T, wf *workflow.Service, depStatus string) *TaskService {
	t.Helper()
	mockRepo := &MockTaskRepository{
		GetTaskDependenciesFunc: func(ctx context.Context, taskKey string) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-000"}, Status: models.TaskStatus(depStatus)},
			}, nil
		},
	}
	return NewTaskService(mockRepo, NewEntityService(wf), nil)
}

// TestTaskService_ValidateDependencies_CustomTerminalStatus proves the terminal
// set is read from the workflow config: under a workflow whose only terminal
// task status is "shipped", a "shipped" dependency satisfies and a "completed"
// dependency does not. The hardcoded completed/archived check answers both
// backwards.
func TestTaskService_ValidateDependencies_CustomTerminalStatus(t *testing.T) {
	wf := newTaskReopenWorkflowService(t, taskShippedWorkflowConfig)

	err := newValidateDepsService(t, wf, "shipped").
		ValidateDependencies(context.Background(), "E15-F04-001", "in_progress")
	assert.NoError(t, err, "dependency in the configured terminal status %q must satisfy", "shipped")

	err = newValidateDepsService(t, wf, "completed").
		ValidateDependencies(context.Background(), "E15-F04-001", "in_progress")
	require.Error(t, err, `"completed" is NOT terminal in this workflow, so the dependency must block`)
	assert.Contains(t, err.Error(), "dependency not met")
}

// TestTaskService_ValidateDependencies_DefaultWorkflowTerminalSet pins the
// shipped default task workflow, whose terminal steps are "cancelled" and
// "completed" — notably NOT "archived". The old literal set (completed +
// archived) is wrong in both directions here.
func TestTaskService_ValidateDependencies_DefaultWorkflowTerminalSet(t *testing.T) {
	cases := []struct {
		depStatus string
		satisfied bool
		why       string
	}{
		{"completed", true, "terminal in the default task workflow"},
		{"cancelled", true, "terminal in the default task workflow; the old literal set omitted it"},
		{"archived", false, "NOT a step in the default task workflow; the old literal set wrongly accepted it"},
		{"todo", false, "non-terminal"},
		{"in_progress", false, "non-terminal"},
	}

	for _, tc := range cases {
		t.Run(tc.depStatus, func(t *testing.T) {
			err := newValidateDepsService(t, newMockWorkflowService(), tc.depStatus).
				ValidateDependencies(context.Background(), "E15-F04-001", "in_progress")
			if tc.satisfied {
				assert.NoError(t, err, "dependency status %q should satisfy: %s", tc.depStatus, tc.why)
				return
			}
			require.Error(t, err, "dependency status %q should block: %s", tc.depStatus, tc.why)
			assert.Contains(t, err.Error(), "dependency not met")
		})
	}
}
