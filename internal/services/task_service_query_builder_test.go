package services

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
)

// ============================================================================
// TaskQueryBuilder Tests (T-E15-F04-001)
// ============================================================================

// TestTaskQueryBuilder_WithStatus tests filtering by status
func TestTaskQueryBuilder_WithStatus(t *testing.T) {
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001"}, Status: "todo", Priority: 5, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002"}, Status: "in_development", Priority: 8, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003"}, Status: "todo", Priority: 3, AgentType: &agentType},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Query with status filter
	tasks, total, err := svc.Query().
		WithStatus("todo").
		Build(context.Background())

	// Assert: Only todo tasks returned
	assert.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Equal(t, models.TaskStatus("todo"), task.Status)
	}
}

// TestTaskQueryBuilder_WithAgent tests filtering by agent type
func TestTaskQueryBuilder_WithAgent(t *testing.T) {
	backend := "backend"
	frontend := "frontend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001"}, Status: "todo", AgentType: &backend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002"}, Status: "todo", AgentType: &frontend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003"}, Status: "todo", AgentType: &backend},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Query with agent filter
	tasks, total, err := svc.Query().
		WithAgent("backend").
		Build(context.Background())

	// Assert: Only backend tasks returned
	assert.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Equal(t, "backend", *task.AgentType)
	}
}

// TestTaskQueryBuilder_WithPriorityRange tests priority filtering
func TestTaskQueryBuilder_WithPriorityRange(t *testing.T) {
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001"}, Status: "todo", Priority: 3, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002"}, Status: "todo", Priority: 5, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003"}, Status: "todo", Priority: 8, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-004"}, Status: "todo", Priority: 10, AgentType: &agentType},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Query with priority range 5-8
	tasks, total, err := svc.Query().
		WithPriorityRange(5, 8).
		Build(context.Background())

	// Assert: Only tasks with priority 5-8 returned
	assert.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.GreaterOrEqual(t, task.Priority, 5)
		assert.LessOrEqual(t, task.Priority, 8)
	}
}

// TestTaskQueryBuilder_WithTitleSearch tests fuzzy title search
func TestTaskQueryBuilder_WithTitleSearch(t *testing.T) {
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001", Title: "Implement user authentication"}, Status: "todo", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002", Title: "Add database migration"}, Status: "todo", AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003", Title: "Implement JWT token validation"}, Status: "todo", AgentType: &agentType},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Query with title search
	tasks, total, err := svc.Query().
		WithTitleSearch("implement").
		Build(context.Background())

	// Assert: Only tasks with "implement" in title
	assert.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Contains(t, strings.ToLower(task.Title), "implement")
	}
}

// TestTaskQueryBuilder_SortBy tests multi-field sorting
func TestTaskQueryBuilder_SortBy(t *testing.T) {
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001", Title: "Task A"}, Status: "todo", Priority: 5, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002", Title: "Task B"}, Status: "todo", Priority: 8, AgentType: &agentType},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003", Title: "Task C"}, Status: "todo", Priority: 3, AgentType: &agentType},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Query with priority DESC sort
	tasks, _, err := svc.Query().
		SortBy("priority", "DESC").
		Build(context.Background())

	// Assert: Tasks sorted by priority descending
	assert.NoError(t, err)
	assert.Equal(t, 8, tasks[0].Priority)
	assert.Equal(t, 5, tasks[1].Priority)
	assert.Equal(t, 3, tasks[2].Priority)
}

// TestTaskQueryBuilder_Paginate tests pagination
func TestTaskQueryBuilder_Paginate(t *testing.T) {
	agentType := "backend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			tasks := make([]*models.Task, 50)
			for i := 0; i < 50; i++ {
				tasks[i] = &models.Task{BaseEntity: models.BaseEntity{Key: fmt.Sprintf("E15-F04-%03d", i+1)}, Status: "todo",
					Priority:  5,
					AgentType: &agentType,
				}
			}
			return tasks, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Query with pagination (offset 10, limit 10)
	tasks, total, err := svc.Query().
		Paginate(10, 10).
		Build(context.Background())

	// Assert: Correct page returned
	assert.NoError(t, err)
	assert.Equal(t, 50, total)                   // Total count
	assert.Len(t, tasks, 10)                     // Page size
	assert.Equal(t, "E15-F04-011", tasks[0].Key) // First task on page 2
}

// TestTaskQueryBuilder_ChainedFilters tests method chaining
func TestTaskQueryBuilder_ChainedFilters(t *testing.T) {
	backend := "backend"
	frontend := "frontend"
	mockRepo := &MockTaskRepository{
		ListFunc: func(ctx context.Context) ([]*models.Task, error) {
			return []*models.Task{
				{BaseEntity: models.BaseEntity{Key: "E15-F04-001", Title: "Implement API"}, Status: "todo", Priority: 5, AgentType: &backend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-002", Title: "Implement UI"}, Status: "todo", Priority: 8, AgentType: &frontend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-003", Title: "Add tests"}, Status: "in_development", Priority: 7, AgentType: &backend},
				{BaseEntity: models.BaseEntity{Key: "E15-F04-004", Title: "Implement auth"}, Status: "todo", Priority: 9, AgentType: &backend},
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act: Chain multiple filters
	tasks, total, err := svc.Query().
		WithStatus("todo").
		WithAgent("backend").
		WithPriorityRange(5, 8).
		WithTitleSearch("implement").
		SortBy("priority", "DESC").
		Build(context.Background())

	// Assert: All filters applied correctly
	assert.NoError(t, err)
	assert.Equal(t, 1, total)
	assert.Len(t, tasks, 1)
	assert.Equal(t, "E15-F04-001", tasks[0].Key) // Only task matching all criteria
}
