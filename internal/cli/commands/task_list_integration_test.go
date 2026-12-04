package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/spf13/cobra"
)

// Integration tests for task list command with positional arguments

type b074TaskQueryRepository struct {
	tasks      []*models.Task
	featureKey string
}

func (r *b074TaskQueryRepository) List(context.Context) ([]*models.Task, error) {
	return r.tasks, nil
}

func (r *b074TaskQueryRepository) ListByFeatureKey(_ context.Context, featureKey string) ([]*models.Task, error) {
	r.featureKey = featureKey
	return r.tasks, nil
}

func (b074TaskQueryRepository) ListByEpic(context.Context, string) ([]*models.Task, error) {
	return nil, nil
}

func (b074TaskQueryRepository) FindByFileChanged(context.Context, string) ([]*models.Task, error) {
	return nil, nil
}

func (b074TaskQueryRepository) GetByKey(context.Context, string) (*models.Task, error) {
	return nil, nil
}

func (b074TaskQueryRepository) GetByID(context.Context, int64) (*models.Task, error) {
	return nil, nil
}

func (b074TaskQueryRepository) GetTaskDisplayDataRaw(context.Context, int64) (*repository.TaskDisplayDataRaw, error) {
	return nil, nil
}

func TestB074UnifiedListProductionBoundary(t *testing.T) {
	tests := []struct {
		name     string
		all      bool
		wantJSON string
	}{
		{name: "default filtering serializes empty array", wantJSON: "[]"},
		{name: "all preserves completed task array", all: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previousService := taskListSvcOverride
			previousJSON := cli.GlobalConfig.JSON
			previousField := cli.GlobalConfig.Field
			t.Cleanup(func() {
				taskListSvcOverride = previousService
				cli.GlobalConfig.JSON = previousJSON
				cli.GlobalConfig.Field = previousField
			})
			queryRepo := &b074TaskQueryRepository{
				tasks: []*models.Task{{BaseEntity: models.BaseEntity{Key: "T-E04-F01-001"}, Status: models.TaskStatus("completed")}},
			}
			taskListSvcOverride = services.NewTaskQueryService(queryRepo)
			cli.GlobalConfig.JSON = true
			cli.GlobalConfig.Field = ""

			cmd := &cobra.Command{Use: "list"}
			cmd.SetContext(context.Background())
			cmd.Flags().String("status", "", "status")
			cmd.Flags().String("sort-by", "", "sort")
			cmd.Flags().Bool("show-all", false, "show all")
			cmd.Flags().Bool("all", tt.all, "all")
			cmd.Flags().StringSlice("tag", nil, "tag")

			output, err := captureStdoutForTest(t, func() error {
				return runList(cmd, []string{"E04", "F01"})
			})
			if err != nil {
				t.Fatalf("runList: %v", err)
			}
			assertB074ListJSON(t, []byte(output), tt.all, tt.wantJSON)
			if queryRepo.featureKey != "E04-F01" {
				t.Fatalf("repository feature key = %q, want E04-F01", queryRepo.featureKey)
			}
		})
	}
}

func assertB074ListJSON(t *testing.T, output []byte, all bool, wantJSON string) {
	t.Helper()
	trimmed := bytes.TrimSpace(output)
	if !all {
		if got := string(trimmed); got != wantJSON {
			t.Fatalf("JSON output = %q, want %q", got, wantJSON)
		}
	} else {
		var tasks []*models.Task
		if err := json.Unmarshal(trimmed, &tasks); err != nil {
			t.Fatalf("decode --all JSON output: %v", err)
		}
		if len(tasks) != 1 || tasks[0].Key != "T-E04-F01-001" || tasks[0].Status != models.TaskStatus("completed") {
			t.Fatalf("--all JSON tasks = %#v, want one completed task", tasks)
		}
	}
}

// TestParseTaskListArgsIntegration verifies positional argument parsing for task list
func TestParseTaskListArgsIntegration(t *testing.T) {

	for _, tt := range taskListArgCases {
		t.Run(tt.name, func(t *testing.T) {
			epic, feature, err := ParseTaskListArgs(tt.args)

			if (err != nil) != tt.wantErr {
				t.Errorf("ParseTaskListArgs(%v) error = %v, wantErr %v", tt.args, err, tt.wantErr)
				return
			}

			if tt.wantErr && tt.errMessage != "" {
				if err == nil || !containsIgnoreCase(err.Error(), tt.errMessage) {
					t.Errorf("ParseTaskListArgs(%v) error should contain %q, got %v", tt.args, tt.errMessage, err)
				}
				return
			}

			if verifyTaskListKey(t, tt.args, "epic", epic, tt.wantEpic) {
				verifyTaskListKey(t, tt.args, "feature", feature, tt.wantFeature)
			}
		})
	}
}

var taskListArgCases = []struct {
	name        string
	args        []string
	wantEpic    *string
	wantFeature *string
	wantErr     bool
	errMessage  string
}{
	// No arguments - list all tasks
	{
		name:        "No args lists all tasks",
		args:        []string{},
		wantEpic:    nil,
		wantFeature: nil,
		wantErr:     false,
	},

	// Single epic argument
	{
		name:        "Single epic E04",
		args:        []string{"E04"},
		wantEpic:    strPtr("E04"),
		wantFeature: nil,
		wantErr:     false,
	},

	// Single feature key (combined format)
	{
		name:        "Combined feature E04-F01",
		args:        []string{"E04-F01"},
		wantEpic:    strPtr("E04"),
		wantFeature: strPtr("F01"),
		wantErr:     false,
	},

	// Two arguments - epic and feature suffix
	{
		name:        "Two args E04 F01",
		args:        []string{"E04", "F01"},
		wantEpic:    strPtr("E04"),
		wantFeature: strPtr("F01"),
		wantErr:     false,
	},

	// Two arguments - epic and full feature key
	{
		name:        "Two args E04 E04-F01",
		args:        []string{"E04", "E04-F01"},
		wantEpic:    strPtr("E04"),
		wantFeature: strPtr("F01"),
		wantErr:     false,
	},

	// Invalid single argument
	{
		name:        "Invalid format E1",
		args:        []string{"E1"},
		wantEpic:    nil,
		wantFeature: nil,
		wantErr:     true,
		errMessage:  "invalid",
	},

	{
		name:        "Valid lowercase epic e04",
		args:        []string{"e04"},
		wantEpic:    strPtr("E04"),
		wantFeature: nil,
		wantErr:     false,
	},

	{
		name:        "Feature suffix only F01",
		args:        []string{"F01"},
		wantEpic:    nil,
		wantFeature: nil,
		wantErr:     true,
		errMessage:  "invalid",
	},

	// Invalid two arguments
	{
		name:        "Invalid second arg",
		args:        []string{"E04", "invalid"},
		wantEpic:    nil,
		wantFeature: nil,
		wantErr:     true,
		errMessage:  "invalid",
	},

	// Too many arguments
	{
		name:        "Three arguments not allowed",
		args:        []string{"E04", "F01", "extra"},
		wantEpic:    nil,
		wantFeature: nil,
		wantErr:     true,
		errMessage:  "too many arguments",
	},

	{
		name:        "Four arguments not allowed",
		args:        []string{"E04", "F01", "extra", "more"},
		wantEpic:    nil,
		wantFeature: nil,
		wantErr:     true,
		errMessage:  "too many arguments",
	},
}

func verifyTaskListKey(t *testing.T, args []string, keyType string, got, want *string) bool {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Errorf("ParseTaskListArgs(%v) %s = %v, want %v", args, keyType, got, want)
		return false
	}
	if got != nil && want != nil && *got != *want {
		t.Errorf("ParseTaskListArgs(%v) %s = %q, want %q", args, keyType, *got, *want)
	}
	return true
}

// TestTaskListQueryWithDatabase verifies task list with real database
func TestTaskListQueryWithDatabase(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := repository.NewDB(database)
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)

	// Create test epic with unique key
	testEpicKey := "E73"
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: testEpicKey,
		Title: "Task List Test Epic"}, Status: models.EpicStatusActive,
		Priority:      models.PriorityHigh,
		BusinessValue: ptrPriority(models.PriorityHigh),
	}
	// Skip if key already exists (from previous test run)
	existingEpic, _ := epicRepo.GetByKey(ctx, testEpicKey)
	if existingEpic != nil {
		t.Skip("Test epic already exists from previous run, skipping")
	}
	if err := epicRepo.Create(ctx, epic); err != nil {
		t.Fatalf("Failed to create test epic: %v", err)
	}

	createdEpic, err := epicRepo.GetByKey(ctx, testEpicKey)
	if err != nil || createdEpic == nil {
		t.Fatalf("Failed to retrieve created epic: %v", err)
	}

	// Create test feature
	testFeatureKey := fmt.Sprintf("%s-F01", testEpicKey)
	featureFilePath := fmt.Sprintf("docs/plan/%s/F01/feature.md", testEpicKey)
	execOrder := 1
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: testFeatureKey,

		Title:    "Task List Test Feature",
		FilePath: &featureFilePath}, EpicID: createdEpic.ID,

		Status: models.FeatureStatusDraft,

		ExecutionOrder: &execOrder,
	}
	if err := featureRepo.Create(ctx, feature); err != nil {
		t.Fatalf("Failed to create test feature: %v", err)
	}

	createdFeature, err := featureRepo.GetByKey(ctx, testFeatureKey)
	if err != nil || createdFeature == nil {
		t.Fatalf("Failed to retrieve created feature: %v", err)
	}

	createTaskListQueryFixtures(t, ctx, taskRepo, testFeatureKey, createdFeature.ID)

	assertTaskListQueryResults(t, ctx, taskRepo, testEpicKey, createdFeature.ID)
}
func createTaskListQueryFixtures(t *testing.T, ctx context.Context, taskRepo *repository.TaskRepository, testFeatureKey string, featureID int64) {
	t.Helper()
	// Create tasks under the feature
	for i := 1; i <= 3; i++ {
		taskKey := fmt.Sprintf("T-%s-%03d", testFeatureKey, i)
		agentType := "general"
		taskFilePath := fmt.Sprintf("docs/plan/%s/tasks/%s.md", testFeatureKey, taskKey)
		task := &models.Task{BaseEntity: models.BaseEntity{Key: taskKey,

			Title:       fmt.Sprintf("Test Task %d", i),
			Description: strPtr("Task for integration testing"),

			FilePath: &taskFilePath}, FeatureID: featureID,

			Status:    models.TaskStatus("todo"),
			AgentType: &agentType,
			Priority:  i,
		}
		if err := taskRepo.Create(ctx, task); err != nil {
			t.Fatalf("Failed to create test task: %v", err)
		}
	}

}

func assertTaskListQueryResults(t *testing.T, ctx context.Context, taskRepo *repository.TaskRepository, testEpicKey string, featureID int64) {
	t.Helper()
	// Test: List all tasks (no filter)
	allTasks, err := taskRepo.List(ctx)
	if err != nil {
		t.Fatalf("Failed to list all tasks: %v", err)
	}
	if len(allTasks) == 0 {
		t.Error("Expected tasks in database but found none")
	}

	// Test: Filter by epic
	epicTasks, err := taskRepo.ListByEpic(ctx, testEpicKey)
	if err != nil {
		t.Fatalf("Failed to list tasks by epic: %v", err)
	}
	if len(epicTasks) != 3 {
		t.Errorf("Expected 3 tasks for epic, got %d", len(epicTasks))
	}

	// Test: Filter by feature
	featureTasks, err := taskRepo.ListByFeature(ctx, featureID)
	if err != nil {
		t.Fatalf("Failed to list tasks by feature: %v", err)
	}
	if len(featureTasks) != 3 {
		t.Errorf("Expected 3 tasks for feature, got %d", len(featureTasks))
	}
}

// Helper function for case-insensitive substring check
func containsIgnoreCase(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}
