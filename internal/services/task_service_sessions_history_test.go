package services

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/stretchr/testify/assert"
)

// ============================================================================
// MockWorkSessionRepository
// ============================================================================

// MockWorkSessionRepository implements WorkSessionRepository for testing.
type MockWorkSessionRepository struct {
	GetByTaskIDFunc                  func(ctx context.Context, taskID int64) ([]*models.WorkSession, error)
	GetSessionStatsByTaskIDFunc      func(ctx context.Context, taskID int64) (*WorkSessionStats, error)
	GetActiveSessionByTaskIDFunc     func(ctx context.Context, taskID int64) (*models.WorkSession, error)
	GetSessionAnalyticsByFeatureFunc func(ctx context.Context, featureID int64, agentType *string) (*SessionAnalytics, error)
	GetSessionAnalyticsByEpicFunc    func(ctx context.Context, epicID int64, agentType *string) (*SessionAnalytics, error)
}

func (m *MockWorkSessionRepository) GetByTaskID(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
	if m.GetByTaskIDFunc != nil {
		return m.GetByTaskIDFunc(ctx, taskID)
	}
	return nil, fmt.Errorf("GetByTaskID not implemented in mock")
}

func (m *MockWorkSessionRepository) GetSessionStatsByTaskID(ctx context.Context, taskID int64) (*WorkSessionStats, error) {
	if m.GetSessionStatsByTaskIDFunc != nil {
		return m.GetSessionStatsByTaskIDFunc(ctx, taskID)
	}
	return nil, fmt.Errorf("GetSessionStatsByTaskID not implemented in mock")
}

func (m *MockWorkSessionRepository) GetActiveSessionByTaskID(ctx context.Context, taskID int64) (*models.WorkSession, error) {
	if m.GetActiveSessionByTaskIDFunc != nil {
		return m.GetActiveSessionByTaskIDFunc(ctx, taskID)
	}
	return nil, fmt.Errorf("GetActiveSessionByTaskID not implemented in mock")
}

func (m *MockWorkSessionRepository) GetSessionAnalyticsByFeature(ctx context.Context, featureID int64, agentType *string) (*SessionAnalytics, error) {
	if m.GetSessionAnalyticsByFeatureFunc != nil {
		return m.GetSessionAnalyticsByFeatureFunc(ctx, featureID, agentType)
	}
	return nil, fmt.Errorf("GetSessionAnalyticsByFeature not implemented in mock")
}

func (m *MockWorkSessionRepository) GetSessionAnalyticsByEpic(ctx context.Context, epicID int64, agentType *string) (*SessionAnalytics, error) {
	if m.GetSessionAnalyticsByEpicFunc != nil {
		return m.GetSessionAnalyticsByEpicFunc(ctx, epicID, agentType)
	}
	return nil, fmt.Errorf("GetSessionAnalyticsByEpic not implemented in mock")
}

// ============================================================================
// GetWorkSessions Tests
// ============================================================================

func TestTaskService_GetWorkSessions_Happy_Path(t *testing.T) {
	// Arrange
	agentID := "agent-001"
	mockSessions := []*models.WorkSession{
		{ID: 1, TaskID: 42, AgentID: &agentID},
		{ID: 2, TaskID: 42, AgentID: &agentID},
	}
	mockStats := &WorkSessionStats{
		TotalSessions: 2,
		ActiveSession: false,
	}

	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			assert.Equal(t, "E07-F01-001", key)
			return &models.Task{BaseEntity: models.BaseEntity{ID: 42, Key: "E07-F01-001", Title: "Test Task"}}, nil
		},
	}
	mockSessionRepo := &MockWorkSessionRepository{
		GetByTaskIDFunc: func(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
			assert.Equal(t, int64(42), taskID)
			return mockSessions, nil
		},
		GetSessionStatsByTaskIDFunc: func(ctx context.Context, taskID int64) (*WorkSessionStats, error) {
			assert.Equal(t, int64(42), taskID)
			return mockStats, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	svc.SetSessionRepo(mockSessionRepo)

	// Act
	result, err := svc.GetWorkSessions(context.Background(), "E07-F01-001")

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "E07-F01-001", result.TaskKey)
	assert.Equal(t, "Test Task", result.TaskTitle)
	assert.Len(t, result.Sessions, 2)
	assert.NotNil(t, result.Stats)
	assert.Equal(t, 2, result.Stats.TotalSessions)
}

func TestTaskService_GetWorkSessions_Nil_Session_Repo(t *testing.T) {
	// Arrange: service constructed without session repo
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Act
	result, err := svc.GetWorkSessions(context.Background(), "E07-F01-001")

	// Assert: error returned because session repo is nil
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "work session repository not configured")
}

func TestTaskService_GetWorkSessions_Task_Not_Found(t *testing.T) {
	// Arrange
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return nil, fmt.Errorf("task not found")
		},
	}
	mockSessionRepo := &MockWorkSessionRepository{}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	svc.SetSessionRepo(mockSessionRepo)

	// Act
	result, err := svc.GetWorkSessions(context.Background(), "E07-F01-999")

	// Assert
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "task not found")
}

func TestTaskService_GetWorkSessions_Sessions_Repository_Error(t *testing.T) {
	// Arrange
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Task"}}, nil
		},
	}
	mockSessionRepo := &MockWorkSessionRepository{
		GetByTaskIDFunc: func(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
			return nil, fmt.Errorf("database error")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	svc.SetSessionRepo(mockSessionRepo)

	// Act
	result, err := svc.GetWorkSessions(context.Background(), "E07-F01-001")

	// Assert
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "failed to get work sessions")
}

func TestTaskService_GetWorkSessions_Stats_Repository_Error(t *testing.T) {
	// Arrange
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Task"}}, nil
		},
	}
	mockSessionRepo := &MockWorkSessionRepository{
		GetByTaskIDFunc: func(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
			return []*models.WorkSession{}, nil
		},
		GetSessionStatsByTaskIDFunc: func(ctx context.Context, taskID int64) (*WorkSessionStats, error) {
			return nil, fmt.Errorf("stats query failed")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	svc.SetSessionRepo(mockSessionRepo)

	// Act
	result, err := svc.GetWorkSessions(context.Background(), "E07-F01-001")

	// Assert
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "failed to get session stats")
}

func TestTaskService_GetWorkSessions_Empty_Sessions(t *testing.T) {
	// Arrange: task exists but has no sessions
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 5, Key: key, Title: "New Task"}}, nil
		},
	}
	mockSessionRepo := &MockWorkSessionRepository{
		GetByTaskIDFunc: func(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
			return []*models.WorkSession{}, nil
		},
		GetSessionStatsByTaskIDFunc: func(ctx context.Context, taskID int64) (*WorkSessionStats, error) {
			return &WorkSessionStats{TotalSessions: 0, ActiveSession: false}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	svc.SetSessionRepo(mockSessionRepo)

	// Act
	result, err := svc.GetWorkSessions(context.Background(), "E07-F01-001")

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Empty(t, result.Sessions)
	assert.Equal(t, 0, result.Stats.TotalSessions)
	assert.False(t, result.Stats.ActiveSession)
}

// MockTaskHistoryRepository implements TaskHistoryRepository for testing.
type MockTaskHistoryRepository struct {
	GetHistoryByTaskKeyFunc func(ctx context.Context, taskKey string) ([]*models.TaskHistory, error)
	ListWithFiltersFunc     func(ctx context.Context, filters HistoryFilters) ([]*models.TaskHistory, error)
}

func (m *MockTaskHistoryRepository) GetHistoryByTaskKey(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
	if m.GetHistoryByTaskKeyFunc != nil {
		return m.GetHistoryByTaskKeyFunc(ctx, taskKey)
	}
	return nil, fmt.Errorf("GetHistoryByTaskKey not implemented in mock")
}

func (m *MockTaskHistoryRepository) ListWithFilters(ctx context.Context, filters HistoryFilters) ([]*models.TaskHistory, error) {
	if m.ListWithFiltersFunc != nil {
		return m.ListWithFiltersFunc(ctx, filters)
	}
	return nil, fmt.Errorf("ListWithFilters not implemented in mock")
}

func TestTaskService_GetTaskHistory_Happy_Path(t *testing.T) {
	// Arrange
	oldStatus1 := "todo"
	oldStatus2 := "in_progress"
	expectedHistory := []*models.TaskHistory{
		{ID: 1, TaskID: 10, OldStatus: &oldStatus1, NewStatus: "in_progress"},
		{ID: 2, TaskID: 10, OldStatus: &oldStatus2, NewStatus: "ready_for_review"},
	}
	mockHistoryRepo := &MockTaskHistoryRepository{
		GetHistoryByTaskKeyFunc: func(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
			assert.Equal(t, "E07-F01-001", taskKey)
			return expectedHistory, nil
		},
	}

	svc := NewTaskService(&MockTaskRepository{}, NewEntityService(newMockWorkflowService()), nil)
	svc.SetHistoryRepo(mockHistoryRepo)

	// Act
	result, err := svc.GetTaskHistory(context.Background(), "E07-F01-001")

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 2)
	assert.Equal(t, "todo", *result[0].OldStatus)
	assert.Equal(t, "in_progress", result[0].NewStatus)
	assert.Equal(t, "in_progress", *result[1].OldStatus)
	assert.Equal(t, "ready_for_review", result[1].NewStatus)
}

func TestTaskService_GetTaskHistory_Nil_History_Repo(t *testing.T) {
	// Arrange: service constructed without history repo and SetHistoryRepo not called
	svc := NewTaskService(&MockTaskRepository{}, NewEntityService(newMockWorkflowService()), nil)

	// Act
	result, err := svc.GetTaskHistory(context.Background(), "E07-F01-001")

	// Assert
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "history repository not configured")
}

func TestTaskService_GetTaskHistory_Repository_Error(t *testing.T) {
	// Arrange
	mockHistoryRepo := &MockTaskHistoryRepository{
		GetHistoryByTaskKeyFunc: func(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
			return nil, fmt.Errorf("database query failed")
		},
	}

	svc := NewTaskService(&MockTaskRepository{}, NewEntityService(newMockWorkflowService()), nil)
	svc.SetHistoryRepo(mockHistoryRepo)

	// Act
	result, err := svc.GetTaskHistory(context.Background(), "E07-F01-001")

	// Assert
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "failed to get task history for E07-F01-001")
	assert.Contains(t, err.Error(), "database query failed")
}

func TestTaskService_GetTaskHistory_Empty_History(t *testing.T) {
	// Arrange: task exists but has no history entries
	mockHistoryRepo := &MockTaskHistoryRepository{
		GetHistoryByTaskKeyFunc: func(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
			return []*models.TaskHistory{}, nil
		},
	}

	svc := NewTaskService(&MockTaskRepository{}, NewEntityService(newMockWorkflowService()), nil)
	svc.SetHistoryRepo(mockHistoryRepo)

	// Act
	result, err := svc.GetTaskHistory(context.Background(), "E07-F01-001")

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Empty(t, result)
}

// ============================================================================
// GetTaskDisplayData Tests
// ============================================================================

func TestTaskService_GetTaskDisplayData_ValidJSON(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetTaskDisplayDataRawFunc: func(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error) {
			assert.Equal(t, int64(42), taskID)
			return &repository.TaskDisplayDataRaw{
				BlockedByJSON:    `[{"relationship_type":"depends_on","direction":"outgoing","task_key":"E01-F01-001","task_title":"Setup DB","task_status":"completed"}]`,
				BlocksJSON:       `[{"relationship_type":"depends_on","direction":"incoming","task_key":"E01-F01-003","task_title":"Write tests","task_status":"todo"}]`,
				DependenciesJSON: `[{"key":"E01-F01-001","title":"Setup DB","status":"completed"},{"key":"E01-F01-003","title":"Write tests","status":"todo"}]`,
				DocumentsJSON:    `[{"id":10,"title":"Design Doc","file_path":"docs/design.md"}]`,
				NotesJSON:        `[{"id":1,"note_type":"progress","content":"halfway done","created_by":null,"metadata":null,"created_at":"2026-01-01T00:00:00Z"}]`,
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	task := &models.Task{BaseEntity: models.BaseEntity{ID: 42, Key: "E01-F01-002"}}

	data, err := svc.GetTaskDisplayData(context.Background(), task)

	assert.NoError(t, err)
	assert.NotNil(t, data)

	// Blocked by
	assert.Len(t, data.BlockedBy, 1)
	assert.Equal(t, "E01-F01-001", data.BlockedBy[0].TaskKey)
	assert.Equal(t, "depends_on", data.BlockedBy[0].RelationshipType)

	// Blocks
	assert.Len(t, data.Blocks, 1)
	assert.Equal(t, "E01-F01-003", data.Blocks[0].TaskKey)
	assert.Equal(t, "incoming", data.Blocks[0].Direction)

	// Dependencies
	assert.Len(t, data.Dependencies, 2)
	assert.Equal(t, "E01-F01-001", data.Dependencies[0].Key)
	assert.Equal(t, models.TaskStatus("completed"), data.Dependencies[0].Status)

	// Documents
	assert.Len(t, data.RelatedDocs, 1)
	assert.Equal(t, "Design Doc", data.RelatedDocs[0].Title)
	assert.Equal(t, "docs/design.md", data.RelatedDocs[0].FilePath)

	// Notes
	assert.Len(t, data.Notes, 1)
	assert.Equal(t, "halfway done", data.Notes[0].Content)
	assert.Equal(t, models.NoteType("progress"), data.Notes[0].NoteType)
}

func TestTaskService_GetTaskDisplayData_EmptyArrays(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetTaskDisplayDataRawFunc: func(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error) {
			return &repository.TaskDisplayDataRaw{
				BlockedByJSON:    "[]",
				BlocksJSON:       "[]",
				DependenciesJSON: "[]",
				DocumentsJSON:    "[]",
				NotesJSON:        "[]",
			}, nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	task := &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: "E01-F01-001"}}

	data, err := svc.GetTaskDisplayData(context.Background(), task)

	assert.NoError(t, err)
	assert.NotNil(t, data)
	assert.Empty(t, data.BlockedBy)
	assert.Empty(t, data.Blocks)
	assert.Empty(t, data.Dependencies)
	assert.Empty(t, data.RelatedDocs)
	assert.Empty(t, data.Notes)
	// Verify non-nil (empty slices, not nil)
	assert.NotNil(t, data.BlockedBy)
	assert.NotNil(t, data.Blocks)
	assert.NotNil(t, data.Dependencies)
	assert.NotNil(t, data.RelatedDocs)
	assert.NotNil(t, data.Notes)
}

func TestTaskService_GetTaskDisplayData_RepoError(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetTaskDisplayDataRawFunc: func(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error) {
			return nil, fmt.Errorf("database connection lost")
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)
	task := &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: "E01-F01-001"}}

	data, err := svc.GetTaskDisplayData(context.Background(), task)

	assert.Error(t, err)
	assert.Nil(t, data)
	assert.Contains(t, err.Error(), "failed to get display data for task E01-F01-001")
	assert.Contains(t, err.Error(), "database connection lost")
}
