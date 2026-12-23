package services

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
)

// ============================================================================
// ListTasks Tests
// ============================================================================

func TestTaskService_ListTasks_No_Filters(t *testing.T) {
	allTasks := []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "E07-F01-001", Title: "Task 1"}, Status: models.TaskStatus("todo"), Priority: 5},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-002", Title: "Task 2"}, Status: models.TaskStatus("in_progress"), Priority: 8},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-003", Title: "Task 3"}, Status: models.TaskStatus("completed"), Priority: 3},
	}

	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return allTasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tasks, err := svc.ListTasks(context.Background(), TaskFilters{})

	assert.NoError(t, err)
	assert.NotNil(t, tasks)
	// Completed tasks excluded by default
	assert.Equal(t, 2, len(tasks))
}

func TestTaskService_ListTasks_CompletedFeatureReturnsJSONEmptyArray(t *testing.T) {
	mockRepo := &MockTaskRepository{
		ListByFeatureKeyFunc: func(ctx context.Context, featureKey string) ([]*models.Task, error) {
			assert.Equal(t, "E04-F01", featureKey)
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "T-E04-F01-001"}, Status: models.TaskStatus("completed")},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tasks, err := svc.ListTasks(context.Background(), TaskFilters{FeatureKey: "E04-F01"})

	assert.NoError(t, err)
	assert.NotNil(t, tasks, "B074: a populated feature filtered to no visible tasks must return an empty slice")
	assert.Empty(t, tasks)

	encoded, err := json.Marshal(tasks)
	assert.NoError(t, err)
	assert.Equal(t, "[]", string(encoded), "B074: JSON list output must be an empty collection, not null")
}

func TestTaskService_ListTasks_CompletedFeatureShowAllPreservesCompletedTask(t *testing.T) {
	mockRepo := &MockTaskRepository{
		ListByFeatureKeyFunc: func(ctx context.Context, featureKey string) ([]*models.Task, error) {
			assert.Equal(t, "E04-F01", featureKey)
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "T-E04-F01-001"}, Status: models.TaskStatus("completed")},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tasks, err := svc.ListTasks(context.Background(), TaskFilters{FeatureKey: "E04-F01", ShowAll: true})

	assert.NoError(t, err)
	assert.Len(t, tasks, 1, "B074: feature-scoped --all must preserve completed tasks")
	encoded, err := json.Marshal(tasks)
	assert.NoError(t, err)
	assert.NotEqual(t, "null", string(encoded))
	assert.Contains(t, string(encoded), "T-E04-F01-001")
	assert.Contains(t, string(encoded), "completed")
}

func TestTaskService_ListTasks_Show_All(t *testing.T) {
	allTasks := []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "E07-F01-001", Title: "Task 1"}, Status: models.TaskStatus("todo"), Priority: 5},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-002", Title: "Task 2"}, Status: models.TaskStatus("completed"), Priority: 8},
	}

	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return allTasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tasks, err := svc.ListTasks(context.Background(), TaskFilters{ShowAll: true})

	assert.NoError(t, err)
	assert.Equal(t, 2, len(tasks))
}

func TestTaskService_ListTasks_Filter_By_Status(t *testing.T) {
	allTasks := []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "E07-F01-001", Title: "Task 1"}, Status: models.TaskStatus("todo"), Priority: 5},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-002", Title: "Task 2"}, Status: models.TaskStatus("in_progress"), Priority: 8},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-003", Title: "Task 3"}, Status: models.TaskStatus("todo"), Priority: 3},
	}

	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return allTasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tasks, err := svc.ListTasks(context.Background(), TaskFilters{Status: "todo"})

	assert.NoError(t, err)
	assert.Equal(t, 2, len(tasks))
	for _, task := range tasks {
		assert.Equal(t, models.TaskStatus("todo"), task.Status)
	}
}

func TestTaskService_ListTasks_Sorting(t *testing.T) {
	ord1 := 1
	ord2 := 2
	allTasks := []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "E07-F01-001", Title: "Task 1"}, Status: models.TaskStatus("todo"), Priority: 3, ExecutionOrder: &ord2},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-002", Title: "Task 2"}, Status: models.TaskStatus("todo"), Priority: 8, ExecutionOrder: &ord1},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-003", Title: "Task 3"}, Status: models.TaskStatus("todo"), Priority: 5, ExecutionOrder: &ord1},
	}

	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return allTasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tasks, err := svc.ListTasks(context.Background(), TaskFilters{ShowAll: true})

	assert.NoError(t, err)
	// Should be sorted by execution order (1, 1, 2), then priority (8, 5, 3)
	assert.Equal(t, "E07-F01-002", tasks[0].Key) // Order 1, Priority 8
	assert.Equal(t, "E07-F01-003", tasks[1].Key) // Order 1, Priority 5
	assert.Equal(t, "E07-F01-001", tasks[2].Key) // Order 2, Priority 3
}

// ============================================================================
// ListTasks Additional Tests
// ============================================================================

func TestTaskService_ListTasks_Filter_By_Agent(t *testing.T) {
	// Arrange: Tasks with different agent types
	backend := "backend"
	frontend := "frontend"
	allTasks := []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "E07-F01-001"}, Status: models.TaskStatus("todo"), AgentType: &backend},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-002"}, Status: models.TaskStatus("todo"), AgentType: &frontend},
		{BaseEntity: models.BaseEntity{Key: "E07-F01-003"}, Status: models.TaskStatus("todo"), AgentType: &backend},
	}

	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return allTasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: List tasks filtered by agent
	tasks, err := svc.ListTasks(context.Background(), TaskFilters{AgentType: "backend"})

	// Assert: Only backend tasks returned
	assert.NoError(t, err)
	assert.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Equal(t, "backend", *task.AgentType)
	}
}

func TestTaskService_ListTasks_Repository_Error(t *testing.T) {
	// Arrange: Repository returns error
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return nil, fmt.Errorf("database error")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Attempt to list tasks
	tasks, err := svc.ListTasks(context.Background(), TaskFilters{})

	// Assert: Error propagated
	assert.Error(t, err)
	assert.Nil(t, tasks)
	assert.Contains(t, err.Error(), "failed to list")
}

// ============================================================================
// Pagination Tests (T-E15-F04-001)
// ============================================================================

// TestTaskService_ListTasks_Pagination tests pagination support in ListTasks
func TestTaskService_ListTasks_Pagination(t *testing.T) {
	// Arrange: Create 100 tasks for pagination testing
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			tasks := make([]*models.Task, 100)
			for i := 0; i < 100; i++ {
				agentType := "backend"
				tasks[i] = &models.Task{BaseEntity: models.BaseEntity{Key: fmt.Sprintf("E15-F04-%03d", i+1),
					Title: fmt.Sprintf("Task %d", i+1)}, Status: "todo",
					Priority:  5,
					AgentType: &agentType,
				}
			}
			return tasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	tests := []struct {
		name         string
		limit        int
		offset       int
		wantCount    int
		wantTotal    int
		wantFirstKey string
	}{
		{name: "first page", limit: 10, offset: 0, wantCount: 10, wantTotal: 100, wantFirstKey: "E15-F04-001"},
		{name: "second page", limit: 10, offset: 10, wantCount: 10, wantTotal: 100, wantFirstKey: "E15-F04-011"},
		{name: "last page partial", limit: 10, offset: 95, wantCount: 5, wantTotal: 100, wantFirstKey: "E15-F04-096"},
		{name: "offset beyond total", limit: 10, offset: 100, wantCount: 0, wantTotal: 100},
		{name: "limit zero returns all", limit: 0, offset: 0, wantCount: 100, wantTotal: 100, wantFirstKey: "E15-F04-001"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filters := TaskFilters{
				Limit:  tt.limit,
				Offset: tt.offset,
			}

			tasks, total, err := svc.ListTasksWithPagination(context.Background(), filters)

			assert.NoError(t, err)
			assert.Equal(t, tt.wantTotal, total, "total count should match")
			assert.Equal(t, tt.wantCount, len(tasks), "returned tasks count should match")

			if tt.wantCount > 0 && tt.wantFirstKey != "" {
				assert.Equal(t, tt.wantFirstKey, tasks[0].Key, "first task key should match")
			}
		})
	}
}

// ============================================================================
// Aggregation Tests (T-E15-F04-001)
// ============================================================================

// TestTaskService_GetTasksByStatus tests status aggregation
func TestTaskService_GetTasksByStatus(t *testing.T) {
	// Arrange: Create tasks with various statuses
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001"}, Status: "todo", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002"}, Status: "todo", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003"}, Status: "in_development", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-004"}, Status: "completed", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-005"}, Status: "blocked", AgentType: &agentType},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Get tasks by status
	statusMap, err := svc.GetTasksByStatus(context.Background(), TaskFilters{})

	// Assert: Correct counts per status
	assert.NoError(t, err)
	assert.Equal(t, 2, statusMap["todo"])
	assert.Equal(t, 1, statusMap["in_development"])
	assert.Equal(t, 1, statusMap["completed"])
	assert.Equal(t, 1, statusMap["blocked"])
}

// TestTaskService_GetTasksByAgent tests agent workload aggregation
func TestTaskService_GetTasksByAgent(t *testing.T) {
	// Arrange: Create tasks assigned to different agents
	backend := "backend"
	frontend := "frontend"
	qa := "qa"

	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001"}, Status: "todo", Priority: 5, AgentType: &backend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002"}, Status: "todo", Priority: 8, AgentType: &backend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003"}, Status: "in_development", Priority: 7, AgentType: &frontend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-004"}, Status: "completed", Priority: 6, AgentType: &qa},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Get tasks by agent
	agentMap, err := svc.GetTasksByAgent(context.Background(), TaskFilters{})

	// Assert: Correct counts per agent (excluding completed by default)
	assert.NoError(t, err)
	assert.Equal(t, 2, agentMap["backend"])
	assert.Equal(t, 1, agentMap["frontend"])
	// QA task is completed, should be excluded by default
	_, exists := agentMap["qa"]
	assert.False(t, exists, "completed tasks should be excluded by default")
}

// TestTaskService_GetBlockedTasks tests blocked task retrieval
func TestTaskService_GetBlockedTasks(t *testing.T) {
	// Arrange: Create some blocked tasks
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001"}, Status: "todo", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002"}, Status: "blocked", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003"}, Status: "in_development", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-004"}, Status: "blocked", AgentType: &agentType},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Get blocked tasks
	blockedTasks, err := svc.GetBlockedTasks(context.Background(), TaskFilters{})

	// Assert: Only blocked tasks returned
	assert.NoError(t, err)
	assert.Len(t, blockedTasks, 2)
	for _, task := range blockedTasks {
		assert.Equal(t, models.TaskStatus("blocked"), task.Status)
	}
}
