package commands

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/spf13/cobra"
)

// findLevel returns the LevelWorkflowDisplay for the named level, or nil if absent.
func findLevel(display MultiLevelWorkflowDisplay, name string) *LevelWorkflowDisplay {
	for _, l := range display.Levels {
		if l != nil && l.Level == name {
			return l
		}
	}
	return nil
}

func runWorkflowListForTest(t *testing.T, configContent string, jsonOutput bool, expanded bool, args ...string) (string, error) {
	t.Helper()

	cmd := &cobra.Command{RunE: runWorkflowList}
	cmd.SetContext(context.Background())
	return runWorkflowListWithCommandForTest(t, cmd, configContent, jsonOutput, expanded, args...)
}

func runWorkflowListCobraForTest(t *testing.T, configContent string, jsonOutput bool, args ...string) (string, error) {
	t.Helper()

	cmd := &cobra.Command{
		Use:  workflowListCmd.Use,
		Args: workflowListCmd.Args,
		RunE: workflowListCmd.RunE,
	}
	cmd.Flags().BoolVar(&workflowListAll, "all", false, "Render expanded workflow details")
	cmd.SetArgs(args)
	cmd.SetContext(context.Background())

	return runWorkflowListWithCommandForTest(t, cmd, configContent, jsonOutput, false)
}

func runWorkflowListWithCommandForTest(t *testing.T, cmd *cobra.Command, configContent string, jsonOutput bool, expanded bool, args ...string) (string, error) {
	t.Helper()

	config.ClearWorkflowCache()

	originalConfig := cli.GlobalConfig
	originalAll := workflowListAll
	t.Cleanup(func() {
		cli.GlobalConfig = originalConfig
		workflowListAll = originalAll
	})

	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	cli.GlobalConfig = &cli.Config{
		JSON:       jsonOutput,
		ConfigFile: configPath,
	}
	workflowListAll = expanded

	return captureStdoutForTest(t, func() error {
		if len(args) > 0 {
			return runWorkflowList(cmd, args)
		}
		return cmd.Execute()
	})
}

func captureStdoutForTest(t *testing.T, run func() error) (string, error) {
	t.Helper()
	r, stop, err := testcapture.CaptureStream(&os.Stdout, testcapture.NewDrainingPipe)
	if err != nil {
		t.Fatalf("Failed to create stdout pipe: %v", err)
	}
	defer stop()

	runErr := run()
	closeErr := stop()
	var output bytes.Buffer
	_, readErr := output.ReadFrom(r)
	if runErr == nil && closeErr != nil {
		runErr = fmt.Errorf("close stdout capture: %w", closeErr)
	}
	if runErr == nil && readErr != nil {
		runErr = fmt.Errorf("read stdout: %w", readErr)
	}
	return output.String(), runErr
}

// TestWorkflowListCommand tests the workflow list command with multi-level output
func TestWorkflowListCommand(t *testing.T) {
	// Save original GlobalConfig
	originalConfig := cli.GlobalConfig
	originalAll := workflowListAll
	defer func() {
		cli.GlobalConfig = originalConfig
		workflowListAll = originalAll
	}()

	for _, tt := range workflowListCommandCases {
		t.Run(tt.name, func(t *testing.T) {
			output, err := runWorkflowListForTest(t, tt.configContent, tt.jsonOutput, true)

			// Check error expectation
			if tt.expectError && err == nil {
				t.Errorf("Expected error but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Unexpected error: %v", err)
			}

			// Validate text output
			if !tt.jsonOutput && !tt.expectError {
				assertWorkflowListText(t, output, tt.expectedOutput)
			}
		})
	}
}

func assertWorkflowListText(t *testing.T, output string, expectedOutput []string) {
	t.Helper()
	for _, expected := range expectedOutput {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected output to contain '%s'\nGot: %s", expected, output)
		}
	}
}

var workflowListCommandCases = []struct {
	name           string
	configContent  string
	jsonOutput     bool
	expectError    bool
	expectedOutput []string
}{
	{
		name: "all_defaults_shows_all_levels",
		configContent: `{
				"task_folder_base": "docs/plan"
			}`,
		jsonOutput:  false,
		expectError: false,
		expectedOutput: []string{
			"Workflow Configuration",
			"Epic Workflow (default)",
			"Feature Workflow (default)",
			"Task Workflow (default)",
			"Sprint Workflow (default)",
			"Bug Workflow (default)",
			"Change Workflow (default)",
			"Tech Debt Workflow (default)",
			"Question Workflow (default)",
			"draft",
			"development",
			"completed",
			"blocked",
			"Legend:",
		},
	},
	{
		name: "custom_task_workflow_shows_custom_label",
		configContent: `{
				"task_folder_base": "docs/plan",
				"status_flow_version": "1.0",
				"status_flow": {
					"todo": ["in_progress"],
					"in_progress": ["done"],
					"done": []
				},
				"special_statuses": {
					"_start_": ["todo"],
					"_complete_": ["done"]
				}
			}`,
		jsonOutput:  false,
		expectError: false,
		expectedOutput: []string{
			"Workflow Configuration",
			"Epic Workflow (default)",
			"Feature Workflow (default)",
			"Task Workflow (custom)",
			"Tech Debt Workflow (default)",
			"todo",
			"in_progress",
			"done",
		},
	},
	{
		name: "planning_and_aggregation_markers",
		configContent: `{
				"task_folder_base": "docs/plan"
			}`,
		jsonOutput:  false,
		expectError: false,
		expectedOutput: []string{
			"[planning]",
			"[active]",
			"[aggregates: features]",
			"[aggregates: tasks]",
			"_aggregation_",
		},
	},
	{
		name: "workflow_with_metadata",
		configContent: `{
				"task_folder_base": "docs/plan",
				"status_flow_version": "1.0",
				"status_flow": {
					"todo": ["in_progress"],
					"in_progress": ["done"],
					"done": []
				},
				"status_metadata": {
					"todo": {
						"description": "Ready to start",
						"phase": "planning",
						"color": "gray",
						"agent_types": ["developer"]
					}
				},
				"special_statuses": {
					"_start_": ["todo"],
					"_complete_": ["done"]
				}
			}`,
		jsonOutput:  false,
		expectError: false,
		expectedOutput: []string{
			"todo",
			"Ready to start",
			"phase: planning",
		},
	},
}

func TestWorkflowListCommandEntityFilter(t *testing.T) {
	output, err := runWorkflowListForTest(t, `{"task_folder_base": "docs/plan"}`, false, false, "task")
	if err != nil {
		t.Fatalf("Unexpected error: %v\nOutput: %s", err, output)
	}

	for _, expected := range []string{
		"Workflow Configuration (simple)",
		"Task Workflow (default)",
		" -> ",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected output to contain %q\nGot: %s", expected, output)
		}
	}

	for _, unexpected := range []string{
		"Epic Workflow",
		"Feature Workflow",
		"Bug Workflow",
		"Change Workflow",
	} {
		if strings.Contains(output, unexpected) {
			t.Errorf("Expected filtered output not to contain %q\nGot: %s", unexpected, output)
		}
	}
}

func TestWorkflowListCommandEntityFilterAliases(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"epic", "epic"},
		{"epics", "epic"},
		{"feature", "feature"},
		{"features", "feature"},
		{"task", "task"},
		{"tasks", "task"},
		{"sprint", "sprint"},
		{"sprints", "sprint"},
		{"bug", "bug"},
		{"bugs", "bug"},
		{"change", "change"},
		{"changes", "change"},
		{"change-card", "change"},
		{"change_card", "change"},
		{"change-cards", "change"},
		{"change_cards", "change"},
		{"changecard", "change"},
		{"tech-debt", "tech_debt"},
		{"tech_debt", "tech_debt"},
		{"tech-debts", "tech_debt"},
		{"tech_debts", "tech_debt"},
		{"td", "tech_debt"},
		{"techdebts", "tech_debt"},
		{" TASKS ", "task"},
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := normalizeWorkflowListLevel(tt.raw)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("normalizeWorkflowListLevel(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestWorkflowListCommandEntityFilterAcceptsKnownLevelFallback(t *testing.T) {
	originalLevels := config.KnownWorkflowLevels
	config.KnownWorkflowLevels = append(append([]string{}, originalLevels...), "experiment")
	t.Cleanup(func() {
		config.KnownWorkflowLevels = originalLevels
	})

	got, err := normalizeWorkflowListLevel("experiment")
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if got != "experiment" {
		t.Fatalf("Expected fallback level %q, got %q", "experiment", got)
	}
}

func TestWorkflowListCommandInvalidEntityFilter(t *testing.T) {
	output, err := runWorkflowListForTest(t, `{"task_folder_base": "docs/plan"}`, false, false, "widget")
	if err == nil {
		t.Fatalf("Expected invalid entity error\nOutput: %s", output)
	}
	if !strings.Contains(err.Error(), `invalid entity type "widget"`) {
		t.Fatalf("Unexpected error: %v", err)
	}
}

func TestWorkflowListCommandDefaultSimpleOutput(t *testing.T) {
	output, err := runWorkflowListForTest(t, `{"task_folder_base": "docs/plan"}`, false, false)
	if err != nil {
		t.Fatalf("Unexpected error: %v\nOutput: %s", err, output)
	}

	for _, expected := range []string{
		"Workflow Configuration (simple)",
		"Epic Workflow (default)",
		"Task Workflow (default)",
		"Change Workflow (default)",
		"Tech Debt Workflow (default)",
		" -> ",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected simple output to contain %q\nGot: %s", expected, output)
		}
	}

	for _, unexpected := range []string{
		"Status Transitions:",
		"Legend:",
		"phase:",
	} {
		if strings.Contains(output, unexpected) {
			t.Errorf("Expected simple output not to contain verbose marker %q\nGot: %s", unexpected, output)
		}
	}
}

func TestWorkflowListCommandSimpleOutputEdges(t *testing.T) {
	output, err := runWorkflowListForTest(t, `{
		"task_folder_base": "docs/plan",
		"status_flow_version": "1.0",
		"status_flow": {
			"ready": ["review", "blocked"],
			"review": ["done"],
			"blocked": [],
			"done": []
		},
		"special_statuses": {
			"_start_": ["ready"],
			"_complete_": ["done", "blocked"]
		}
	}`, false, false, "task")
	if err != nil {
		t.Fatalf("Unexpected error: %v\nOutput: %s", err, output)
	}

	for _, expected := range []string{
		"  ready -> review | blocked",
		"  review -> done",
		"  done -> [terminal]",
		"  blocked -> [terminal]",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected simple output to contain %q\nGot: %s", expected, output)
		}
	}
}

func TestWorkflowListCommandAllOutput(t *testing.T) {
	output, err := runWorkflowListCobraForTest(t, `{"task_folder_base": "docs/plan"}`, false, "task", "--all")
	if err != nil {
		t.Fatalf("Unexpected error: %v\nOutput: %s", err, output)
	}

	for _, expected := range []string{
		"Workflow Configuration",
		"Task Workflow (default)",
		"Status Transitions:",
		"Legend:",
		"phase:",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected expanded output to contain %q\nGot: %s", expected, output)
		}
	}
}

func TestWorkflowListCommandRejectsTooManyArgs(t *testing.T) {
	output, err := runWorkflowListCobraForTest(t, `{"task_folder_base": "docs/plan"}`, false, "task", "bug")
	if err == nil {
		t.Fatalf("Expected too many args error\nOutput: %s", output)
	}
}
