package services

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// Mock Repositories
// ============================================================================

// MockTaskRepository implements TaskRepository interface for testing
type MockTaskRepository struct {
	CreateFunc                        func(ctx context.Context, task *models.Task) error
	GetByKeyFunc                      func(ctx context.Context, key string) (*models.Task, error)
	GetByIDFunc                       func(ctx context.Context, id int64) (*models.Task, error)
	UpdateFunc                        func(ctx context.Context, task *models.Task) error
	UpdateNoResequenceFunc            func(ctx context.Context, task *models.Task) error
	UpdateClearingDependenciesFunc    func(ctx context.Context, task *models.Task, skipResequence bool) error
	DeleteFunc                        func(ctx context.Context, id int64) error
	ListFunc                          func(ctx context.Context) ([]*models.Task, error)
	ListByFeatureFunc                 func(ctx context.Context, featureID int64) ([]*models.Task, error)
	ListByFeatureKeyFunc              func(ctx context.Context, featureKey string) ([]*models.Task, error)
	ListByEpicFunc                    func(ctx context.Context, epicKey string) ([]*models.Task, error)
	GetTaskDependenciesFunc           func(ctx context.Context, taskKey string) ([]*models.Task, error)
	GetTaskDependentsFunc             func(ctx context.Context, taskKey string) ([]*models.Task, error)
	UpdateStatusFunc                  func(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) error
	UpdateStatusIfCurrentFunc         func(ctx context.Context, taskID int64, expectedStatus models.TaskStatus, newStatus models.TaskStatus) (bool, error)
	UpdateStatusForcedFunc            func(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) error
	UpdateStatusForcedWithUnblockFunc func(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) ([]string, error)
	StatusUpdateRawFunc               func(ctx context.Context, params models.StatusUpdateParams) ([]string, error)
	ListByKeyPrefixFunc               func(ctx context.Context, prefix string) ([]*models.Task, error)
	GetTaskDisplayDataRawFunc         func(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error)
	GetRejectionCountsFunc            func(ctx context.Context, taskIDs []int64) (map[int64]int, map[int64]*time.Time, error)
}

func (m *MockTaskRepository) Create(ctx context.Context, task *models.Task) error {
	if m.CreateFunc != nil {
		return m.CreateFunc(ctx, task)
	}
	return fmt.Errorf("Create not implemented in mock")
}

func (m *MockTaskRepository) GetByKey(ctx context.Context, key string) (*models.Task, error) {
	if m.GetByKeyFunc != nil {
		return m.GetByKeyFunc(ctx, key)
	}
	return nil, fmt.Errorf("GetByKey not implemented in mock")
}

func (m *MockTaskRepository) GetByID(ctx context.Context, id int64) (*models.Task, error) {
	if m.GetByIDFunc != nil {
		return m.GetByIDFunc(ctx, id)
	}
	return nil, fmt.Errorf("GetByID not implemented in mock")
}

func (m *MockTaskRepository) Update(ctx context.Context, task *models.Task) error {
	if m.UpdateFunc != nil {
		return m.UpdateFunc(ctx, task)
	}
	return fmt.Errorf("Update not implemented in mock")
}

func (m *MockTaskRepository) UpdateNoResequence(ctx context.Context, task *models.Task) error {
	if m.UpdateNoResequenceFunc != nil {
		return m.UpdateNoResequenceFunc(ctx, task)
	}
	return fmt.Errorf("UpdateNoResequence not implemented in mock")
}

func (m *MockTaskRepository) UpdateClearingDependencies(ctx context.Context, task *models.Task, skipResequence bool) error {
	if m.UpdateClearingDependenciesFunc != nil {
		return m.UpdateClearingDependenciesFunc(ctx, task, skipResequence)
	}
	return m.Update(ctx, task)
}

func (m *MockTaskRepository) Delete(ctx context.Context, id int64) error {
	if m.DeleteFunc != nil {
		return m.DeleteFunc(ctx, id)
	}
	return fmt.Errorf("Delete not implemented in mock")
}

func (m *MockTaskRepository) List(ctx context.Context) ([]*models.Task, error) {
	if m.ListFunc != nil {
		return m.ListFunc(ctx)
	}
	return nil, fmt.Errorf("List not implemented in mock")
}

func (m *MockTaskRepository) ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error) {
	if m.ListByFeatureFunc != nil {
		return m.ListByFeatureFunc(ctx, featureID)
	}
	return nil, fmt.Errorf("ListByFeature not implemented in mock")
}

func (m *MockTaskRepository) ListByFeatureKey(ctx context.Context, featureKey string) ([]*models.Task, error) {
	if m.ListByFeatureKeyFunc != nil {
		return m.ListByFeatureKeyFunc(ctx, featureKey)
	}
	if m.ListByFeatureFunc != nil {
		return m.ListByFeatureFunc(ctx, 0)
	}
	return nil, fmt.Errorf("ListByFeatureKey not implemented in mock")
}

func (m *MockTaskRepository) ListByEpic(ctx context.Context, epicKey string) ([]*models.Task, error) {
	if m.ListByEpicFunc != nil {
		return m.ListByEpicFunc(ctx, epicKey)
	}
	return nil, fmt.Errorf("ListByEpic not implemented in mock")
}

func (m *MockTaskRepository) GetTaskDependents(ctx context.Context, taskKey string) ([]*models.Task, error) {
	if m.GetTaskDependentsFunc != nil {
		return m.GetTaskDependentsFunc(ctx, taskKey)
	}
	return nil, fmt.Errorf("GetTaskDependents not implemented in mock")
}

func (m *MockTaskRepository) GetTaskDependencies(ctx context.Context, taskKey string) ([]*models.Task, error) {
	if m.GetTaskDependenciesFunc != nil {
		return m.GetTaskDependenciesFunc(ctx, taskKey)
	}
	return []*models.Task{}, nil
}

func (m *MockTaskRepository) UpdateStatus(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) error {
	if m.UpdateStatusFunc != nil {
		return m.UpdateStatusFunc(ctx, taskID, newStatus, agent, notes)
	}
	return fmt.Errorf("UpdateStatus not implemented in mock")
}

func (m *MockTaskRepository) UpdateStatusIfCurrent(ctx context.Context, taskID int64, expectedStatus models.TaskStatus, newStatus models.TaskStatus) (bool, error) {
	if m.UpdateStatusIfCurrentFunc != nil {
		return m.UpdateStatusIfCurrentFunc(ctx, taskID, expectedStatus, newStatus)
	}
	if m.UpdateStatusFunc != nil {
		return true, m.UpdateStatusFunc(ctx, taskID, newStatus, nil, nil)
	}
	return false, fmt.Errorf("UpdateStatusIfCurrent not implemented in mock")
}

func (m *MockTaskRepository) UpdateStatusForced(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) error {
	if m.UpdateStatusForcedFunc != nil {
		return m.UpdateStatusForcedFunc(ctx, taskID, newStatus, agent, notes, rejectionReason, documentPath, force)
	}
	return fmt.Errorf("UpdateStatusForced not implemented in mock")
}

func (m *MockTaskRepository) UpdateStatusForcedWithUnblock(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) ([]string, error) {
	if m.UpdateStatusForcedWithUnblockFunc != nil {
		return m.UpdateStatusForcedWithUnblockFunc(ctx, taskID, newStatus, agent, notes, rejectionReason, documentPath, force)
	}
	return nil, fmt.Errorf("UpdateStatusForcedWithUnblock not implemented in mock")
}

func (m *MockTaskRepository) StatusUpdateRaw(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
	if m.StatusUpdateRawFunc != nil {
		return m.StatusUpdateRawFunc(ctx, params)
	}
	return nil, fmt.Errorf("StatusUpdateRaw not implemented in mock")
}

func (m *MockTaskRepository) StatusUpdateRawWithTx(_ context.Context, _ *sql.Tx, params models.StatusUpdateParams) ([]string, error) {
	if m.StatusUpdateRawFunc != nil {
		return m.StatusUpdateRawFunc(context.Background(), params)
	}
	return nil, nil
}

func (m *MockTaskRepository) BeginTx(_ context.Context) (*sql.Tx, error) {
	return nil, nil
}

func (m *MockTaskRepository) FindByFileChanged(ctx context.Context, filePath string) ([]*models.Task, error) {
	return nil, fmt.Errorf("FindByFileChanged not implemented in mock")
}

func (m *MockTaskRepository) ListByKeyPrefix(ctx context.Context, prefix string) ([]*models.Task, error) {
	if m.ListByKeyPrefixFunc != nil {
		return m.ListByKeyPrefixFunc(ctx, prefix)
	}
	return []*models.Task{}, nil
}

func (m *MockTaskRepository) GetTaskDisplayDataRaw(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error) {
	if m.GetTaskDisplayDataRawFunc != nil {
		return m.GetTaskDisplayDataRawFunc(ctx, taskID)
	}
	return nil, fmt.Errorf("GetTaskDisplayDataRaw not implemented in mock")
}

func (m *MockTaskRepository) GetRejectionCounts(ctx context.Context, taskIDs []int64) (map[int64]int, map[int64]*time.Time, error) {
	if m.GetRejectionCountsFunc != nil {
		return m.GetRejectionCountsFunc(ctx, taskIDs)
	}
	// Default: return zero counts for all task IDs (no rejections).
	// Tests that need non-zero counts override GetRejectionCountsFunc.
	return make(map[int64]int), make(map[int64]*time.Time), nil
}

// Helper function to create a minimal workflow service for testing
func newMockWorkflowService() *workflow.Service {
	return workflow.NewService(".")
}

// ============================================================================
// ValidateStatus Tests
// ============================================================================

func TestTaskService_ValidateStatus_Valid_Status(t *testing.T) {
	svc := NewTaskService(&MockTaskRepository{}, NewEntityService(newMockWorkflowService()), nil)

	// Act: Validate valid status
	err := svc.ValidateStatus("draft")

	// Assert: No error for valid status
	assert.NoError(t, err)
}

func TestTaskService_ValidateStatus_Invalid_Status(t *testing.T) {
	svc := NewTaskService(&MockTaskRepository{}, NewEntityService(newMockWorkflowService()), nil)

	// Act: Validate invalid status
	err := svc.ValidateStatus("invalid_status_xyz")

	// Assert: Error for invalid status
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid")
}

// ============================================================================
// Service Constructor Tests
// ============================================================================

func TestNewTaskService_Requires_Repository(t *testing.T) {
	// Arrange & Act & Assert: Should panic without repository
	assert.Panics(t, func() {
		NewTaskService(nil, NewEntityService(newMockWorkflowService()), nil)
	})
}

func TestNewTaskService_Requires_EntityService(t *testing.T) {
	// Arrange & Act & Assert: Should panic without entity service
	mockRepo := &MockTaskRepository{}
	assert.Panics(t, func() {
		NewTaskService(mockRepo, nil, nil)
	})
}

func TestNewTaskService_Optional_Dependencies(t *testing.T) {
	// Arrange & Act: Create service with only required dependencies
	mockRepo := &MockTaskRepository{}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	// Assert: Service created successfully
	assert.NotNil(t, svc)
}

// ============================================================================
// Shared Workflow and Logging Test Helpers
// ============================================================================

func newTaskReopenWorkflowService(t *testing.T, configData string) *workflow.Service {
	t.Helper()

	config.ClearWorkflowCache()

	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")
	require.NoError(t, os.WriteFile(configPath, []byte(configData), 0o644))

	t.Cleanup(config.ClearWorkflowCache)
	return workflow.NewService(tmpDir)
}

// capturingSlogHandler is a slog.Handler that records all log records.
// Safe for concurrent use from multiple goroutines.
type capturingSlogHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *capturingSlogHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *capturingSlogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.records = append(h.records, r)
	h.mu.Unlock()
	return nil
}

func (h *capturingSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler { return h }

func (h *capturingSlogHandler) WithGroup(name string) slog.Handler { return h }
