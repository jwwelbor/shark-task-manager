package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TestTaskSetStatusCommand tests the task set-status command with workflow validation
func TestTaskSetStatusCommand(t *testing.T) {
	// Save original GlobalConfig
	originalConfig := cli.GlobalConfig
	defer func() { cli.GlobalConfig = originalConfig }()

	configPath := makeTaskSetStatusWorkflowConfig(t)

	for _, tt := range taskSetStatusWorkflowCases {
		t.Run(tt.name, func(t *testing.T) {
			// Create mock repository
			mockRepo := NewMockTaskRepositoryWithWorkflow()

			// Add test task
			task := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key:   "T-TEST-001",
				Title: "Test Task"}, Status: tt.currentStatus,
				Priority: 5,
			}
			mockRepo.AddTask(task)

			// Load workflow
			workflow, err := config.LoadWorkflowConfig(configPath)
			if err != nil {
				t.Fatalf("Failed to load workflow config: %v", err)
			}
			mockRepo.SetWorkflow(workflow)

			// Set up GlobalConfig
			cli.GlobalConfig = &cli.Config{
				JSON:       false,
				ConfigFile: configPath,
			}

			// Test the workflow validation logic that would be called by the command
			ctx := context.Background()
			err = mockRepo.UpdateStatusForced(ctx, task.ID, models.TaskStatus(tt.newStatus), nil, nil, nil, nil, tt.force)

			assertTaskWorkflowTransition(t, ctx, mockRepo, task.ID, tt.newStatus, tt.errorContains, tt.expectError, err)
		})
	}
}

var taskSetStatusWorkflowCases = []struct {
	name          string
	currentStatus models.TaskStatus
	newStatus     string
	force         bool
	expectError   bool
	errorContains string
}{
	{
		name:          "valid_transition_todo_to_in_progress",
		currentStatus: models.TaskStatus("todo"),
		newStatus:     "in_progress",
		force:         false,
		expectError:   false,
	},
	{
		name:          "valid_transition_in_progress_to_ready_for_review",
		currentStatus: models.TaskStatus("in_progress"),
		newStatus:     "ready_for_review",
		force:         false,
		expectError:   false,
	},
	{
		name:          "invalid_transition_todo_to_completed",
		currentStatus: models.TaskStatus("todo"),
		newStatus:     "completed",
		force:         false,
		expectError:   true,
		errorContains: "transition",
	},
	{
		name:          "invalid_transition_with_force",
		currentStatus: models.TaskStatus("todo"),
		newStatus:     "completed",
		force:         true,
		expectError:   false,
	},
	{
		name:          "valid_transition_with_force",
		currentStatus: models.TaskStatus("todo"),
		newStatus:     "in_progress",
		force:         true,
		expectError:   false,
	},
}

func makeTaskSetStatusWorkflowConfig(t *testing.T) string {
	t.Helper()
	// Create temp config with custom workflow
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")
	configContent := `{
		"task_folder_base": "docs/plan",
		"status_flow_version": "1.0",
		"status_flow": {
			"todo": ["in_progress", "blocked"],
			"in_progress": ["ready_for_review", "blocked"],
			"ready_for_review": ["completed", "in_progress"],
			"completed": [],
			"blocked": ["todo"]
		},
		"special_statuses": {
			"_start_": ["todo"],
			"_complete_": ["completed"]
		}
	}`
	err := os.WriteFile(configPath, []byte(configContent), 0644)
	if err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	return configPath
}

func assertTaskWorkflowTransition(t *testing.T, ctx context.Context, mockRepo *MockTaskRepositoryWithWorkflow, taskID int64, newStatus, errorContains string, expectError bool, err error) {
	t.Helper()
	if expectError {
		if err == nil {
			t.Errorf("Expected error but got none")
		} else if errorContains != "" && !strings.Contains(err.Error(), errorContains) {
			t.Errorf("Expected error to contain '%s', got: %v", errorContains, err)
		}
	} else {
		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		} else {
			// Verify status was updated
			updatedTask, err := mockRepo.GetByID(ctx, taskID)
			if err != nil {
				t.Errorf("Failed to get updated task: %v", err)
			} else if string(updatedTask.Status) != newStatus {
				t.Errorf("Expected status '%s', got '%s'", newStatus, updatedTask.Status)
			}
		}
	}
}

// TestTaskStartWithWorkflow tests the task start command with workflow validation
func TestTaskStartWithWorkflow(t *testing.T) {

	for _, tt := range taskStartWorkflowCases {
		t.Run(tt.name, func(t *testing.T) {
			// Create mock repository with default workflow
			mockRepo := NewMockTaskRepositoryWithWorkflow()
			mockRepo.SetWorkflow(config.DefaultWorkflow())

			// Add test task
			task := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key:   "T-TEST-001",
				Title: "Test Task"}, Status: tt.currentStatus,
				Priority: 5,
			}
			mockRepo.AddTask(task)

			// Test status update (simulating task start)
			ctx := context.Background()
			err := mockRepo.UpdateStatusForced(ctx, task.ID, models.TaskStatus("development"), nil, nil, nil, nil, tt.force)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error but got none")
				}
			} else {
				if err != nil {
					t.Errorf("Unexpected error: %v", err)
				}
			}
		})
	}
}

var taskStartWorkflowCases = []struct {
	name          string
	currentStatus models.TaskStatus
	force         bool
	expectError   bool
}{
	{
		name:          "valid_start_from_draft",
		currentStatus: models.TaskStatus("draft"),
		force:         false,
		expectError:   false,
	},
	{
		name:          "invalid_start_from_completed",
		currentStatus: models.TaskStatus("completed"),
		force:         false,
		expectError:   true,
	},
	{
		name:          "force_start_from_completed",
		currentStatus: models.TaskStatus("completed"),
		force:         true,
		expectError:   false,
	},
}

// TestTaskCompleteWithWorkflow tests the task complete command with workflow validation
func TestTaskCompleteWithWorkflow(t *testing.T) {

	for _, tt := range taskCompleteWorkflowCases {
		t.Run(tt.name, func(t *testing.T) {
			// Create mock repository with default workflow
			mockRepo := NewMockTaskRepositoryWithWorkflow()
			mockRepo.SetWorkflow(config.DefaultWorkflow())

			// Add test task
			task := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key:   "T-TEST-001",
				Title: "Test Task"}, Status: tt.currentStatus,
				Priority: 5,
			}
			mockRepo.AddTask(task)

			// Test status update (simulating task complete)
			ctx := context.Background()
			err := mockRepo.UpdateStatusForced(ctx, task.ID, models.TaskStatus("completed"), nil, nil, nil, nil, tt.force)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error but got none")
				}
			} else {
				if err != nil {
					t.Errorf("Unexpected error: %v", err)
				}
			}
		})
	}
}

var taskCompleteWorkflowCases = []struct {
	name          string
	currentStatus models.TaskStatus
	force         bool
	expectError   bool
}{
	{
		name:          "valid_complete_from_development",
		currentStatus: models.TaskStatus("development"),
		force:         false,
		expectError:   false,
	},
	{
		name:          "invalid_complete_from_draft",
		currentStatus: models.TaskStatus("draft"),
		force:         false,
		expectError:   true,
	},
	{
		name:          "force_complete_from_draft",
		currentStatus: models.TaskStatus("draft"),
		force:         true,
		expectError:   false,
	},
}

// TestTaskApproveWithWorkflow tests the task approve command with workflow validation
func TestTaskApproveWithWorkflow(t *testing.T) {

	for _, tt := range taskApproveWorkflowCases {
		t.Run(tt.name, func(t *testing.T) {
			// Create mock repository with default workflow
			mockRepo := NewMockTaskRepositoryWithWorkflow()
			mockRepo.SetWorkflow(config.DefaultWorkflow())

			// Add test task
			task := &models.Task{BaseEntity: models.BaseEntity{ID: 1,
				Key:   "T-TEST-001",
				Title: "Test Task"}, Status: tt.currentStatus,
				Priority: 5,
			}
			mockRepo.AddTask(task)

			// Test status update (simulating task approve)
			ctx := context.Background()
			err := mockRepo.UpdateStatusForced(ctx, task.ID, models.TaskStatus("completed"), nil, nil, nil, nil, tt.force)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error but got none")
				}
			} else {
				if err != nil {
					t.Errorf("Unexpected error: %v", err)
				}
			}
		})
	}
}

var taskApproveWorkflowCases = []struct {
	name          string
	currentStatus models.TaskStatus
	force         bool
	expectError   bool
}{
	{
		name:          "valid_approve_from_development",
		currentStatus: models.TaskStatus("development"),
		force:         false,
		expectError:   false,
	},
	{
		name:          "invalid_approve_from_blocked",
		currentStatus: models.TaskStatus("blocked"),
		force:         false,
		expectError:   true,
	},
	{
		name:          "force_approve_from_blocked",
		currentStatus: models.TaskStatus("blocked"),
		force:         true,
		expectError:   false,
	},
}

// MockTaskRepositoryWithWorkflow is a mock repository that supports workflow validation
type MockTaskRepositoryWithWorkflow struct {
	tasks    map[int64]*models.Task
	taskKeys map[string]int64
	workflow *config.WorkflowConfig
	nextID   int64
}

// NewMockTaskRepositoryWithWorkflow creates a new mock repository
func NewMockTaskRepositoryWithWorkflow() *MockTaskRepositoryWithWorkflow {
	return &MockTaskRepositoryWithWorkflow{
		tasks:    make(map[int64]*models.Task),
		taskKeys: make(map[string]int64),
		nextID:   1,
	}
}

// SetWorkflow sets the workflow configuration for validation
func (m *MockTaskRepositoryWithWorkflow) SetWorkflow(workflow *config.WorkflowConfig) {
	m.workflow = workflow
}

// AddTask adds a task to the mock repository
func (m *MockTaskRepositoryWithWorkflow) AddTask(task *models.Task) {
	if task.ID == 0 {
		task.ID = m.nextID
		m.nextID++
	}
	m.tasks[task.ID] = task
	m.taskKeys[task.Key] = task.ID
}

// GetByID retrieves a task by ID
func (m *MockTaskRepositoryWithWorkflow) GetByID(ctx context.Context, id int64) (*models.Task, error) {
	task, exists := m.tasks[id]
	if !exists {
		return nil, ErrTaskNotFound
	}
	return task, nil
}

// GetByKey retrieves a task by key
func (m *MockTaskRepositoryWithWorkflow) GetByKey(ctx context.Context, key string) (*models.Task, error) {
	id, exists := m.taskKeys[key]
	if !exists {
		return nil, ErrTaskNotFound
	}
	return m.GetByID(ctx, id)
}

// UpdateStatusForced updates task status with optional workflow validation
func (m *MockTaskRepositoryWithWorkflow) UpdateStatusForced(ctx context.Context, id int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) error {
	task, err := m.GetByID(ctx, id)
	if err != nil {
		return err
	}

	// Validate transition if workflow is set and not forcing
	if m.workflow != nil && !force {
		currentStatusStr := string(task.Status)
		newStatusStr := string(newStatus)

		// Check if transition is valid
		validTransitions, exists := m.workflow.StatusFlow[currentStatusStr]
		if !exists {
			return ErrInvalidTransition
		}

		valid := false
		for _, validNext := range validTransitions {
			if validNext == newStatusStr {
				valid = true
				break
			}
		}

		if !valid {
			return ErrInvalidTransition
		}
	}

	// Update status
	task.Status = newStatus
	m.tasks[id] = task

	return nil
}

// Mock errors
var (
	ErrTaskNotFound      = fmt.Errorf("task not found")
	ErrInvalidTransition = fmt.Errorf("invalid status transition")
)
