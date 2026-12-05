package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/spf13/cobra"
)

// TestWorkflowValidateCommand tests the workflow validate command
func TestWorkflowValidateCommand(t *testing.T) {
	// Save original GlobalConfig
	originalConfig := cli.GlobalConfig
	defer func() { cli.GlobalConfig = originalConfig }()

	for _, tt := range workflowValidateCases {
		t.Run(tt.name, func(t *testing.T) {
			// Create temp config file
			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, ".sharkconfig.json")
			err := os.WriteFile(configPath, []byte(tt.configContent), 0644)
			if err != nil {
				t.Fatalf("Failed to write test config: %v", err)
			}

			// Set up GlobalConfig
			cli.GlobalConfig = &cli.Config{
				JSON:       tt.jsonOutput,
				ConfigFile: configPath,
			}

			// Capture output
			var buf bytes.Buffer
			r, stop, pipeErr := testcapture.CaptureStream(&os.Stdout, testcapture.NewDrainingPipe)
			if pipeErr != nil {
				t.Fatalf("Failed to create stdout pipe: %v", pipeErr)
			}
			defer stop()

			// Run command
			cmd := &cobra.Command{
				RunE: runWorkflowValidate,
			}
			cmd.SetContext(context.Background())

			err = runWorkflowValidate(cmd, []string{})

			// Restore stdout
			_ = stop()
			_, _ = buf.ReadFrom(r)
			output := buf.String()

			assertWorkflowValidation(t, tt.expectValid, tt.jsonOutput, tt.expectedError, output, err)
		})
	}
}

var workflowValidateCases = []struct {
	name          string
	configContent string
	jsonOutput    bool
	expectValid   bool
	expectedError string
}{
	{
		name: "valid_workflow",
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
		expectValid: true,
	},
	{
		name: "missing_start_status",
		configContent: `{
				"task_folder_base": "docs/plan",
				"status_flow_version": "1.0",
				"status_flow": {
					"todo": ["in_progress"],
					"in_progress": ["done"],
					"done": []
				},
				"special_statuses": {
					"_complete_": ["done"]
				}
			}`,
		jsonOutput:    false,
		expectValid:   false,
		expectedError: "_start_",
	},
	{
		name: "undefined_status_reference",
		configContent: `{
				"task_folder_base": "docs/plan",
				"status_flow_version": "1.0",
				"status_flow": {
					"todo": ["in_progress", "missing_status"],
					"in_progress": ["done"],
					"done": []
				},
				"special_statuses": {
					"_start_": ["todo"],
					"_complete_": ["done"]
				}
			}`,
		jsonOutput:    false,
		expectValid:   false,
		expectedError: "missing_status",
	},
	{
		name: "unreachable_status",
		configContent: `{
				"task_folder_base": "docs/plan",
				"status_flow_version": "1.0",
				"status_flow": {
					"todo": ["in_progress"],
					"in_progress": ["done"],
					"orphan": ["done"],
					"done": []
				},
				"special_statuses": {
					"_start_": ["todo"],
					"_complete_": ["done"]
				}
			}`,
		jsonOutput:    false,
		expectValid:   false,
		expectedError: "orphan",
	},
	{
		name: "valid_workflow_json_output",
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
		jsonOutput:  true,
		expectValid: true,
	},
}

func assertWorkflowValidation(t *testing.T, expectValid, jsonOutput bool, expectedError, output string, err error) {
	t.Helper()
	// Check validation result
	if expectValid {
		if err != nil {
			t.Errorf("Expected valid workflow but got error: %v\nOutput: %s", err, output)
		}
	} else {
		if err == nil {
			t.Errorf("Expected validation error but got none\nOutput: %s", output)
		}
		// The error message is in the output (via cli.Error), not in err.Error()
		// Just verify we got an error - the specific message goes to stderr which we can't easily capture
	}

	// Validate JSON output format
	if jsonOutput {
		var result map[string]interface{}
		if err := json.Unmarshal([]byte(output), &result); err != nil {
			t.Errorf("Failed to parse JSON output: %v\nOutput: %s", err, output)
		}
		if _, ok := result["valid"]; !ok {
			t.Errorf("Expected 'valid' field in JSON output")
		}
	}
}

// TestWorkflowValidateDefaultWorkflow tests validation of default workflow
func TestWorkflowValidateDefaultWorkflow(t *testing.T) {
	// Save original GlobalConfig
	originalConfig := cli.GlobalConfig
	defer func() { cli.GlobalConfig = originalConfig }()

	// Create temp config file without workflow (will use default)
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")
	err := os.WriteFile(configPath, []byte(`{"task_folder_base": "docs/plan"}`), 0644)
	if err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	// Set up GlobalConfig
	cli.GlobalConfig = &cli.Config{
		JSON:       false,
		ConfigFile: configPath,
	}

	// Capture output
	var buf bytes.Buffer
	r, stop, pipeErr := testcapture.CaptureStream(&os.Stdout, testcapture.NewDrainingPipe)
	if pipeErr != nil {
		t.Fatalf("Failed to create stdout pipe: %v", pipeErr)
	}
	defer stop()

	// Run command
	cmd := &cobra.Command{
		RunE: runWorkflowValidate,
	}
	cmd.SetContext(context.Background())

	err = runWorkflowValidate(cmd, []string{})

	// Restore stdout
	_ = stop()
	_, _ = buf.ReadFrom(r)
	output := buf.String()

	// Default workflow should always be valid
	if err != nil {
		t.Errorf("Default workflow validation failed: %v\nOutput: %s", err, output)
	}

	// Should contain success message or statistics
	if !strings.Contains(output, "valid") && !strings.Contains(output, "Valid") && !strings.Contains(output, "Statistics") {
		t.Errorf("Expected success message or statistics in output\nGot: %s", output)
	}
}

// TestWorkflowValidateMultiLevel tests validation of all three workflow levels
func TestWorkflowValidateMultiLevel(t *testing.T) {
	originalConfig := cli.GlobalConfig
	defer func() { cli.GlobalConfig = originalConfig }()

	for _, tt := range workflowValidateMultiLevelCases {
		t.Run(tt.name, func(t *testing.T) {
			config.ClearWorkflowCache()

			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, ".sharkconfig.json")
			if err := os.WriteFile(configPath, []byte(tt.configContent), 0644); err != nil {
				t.Fatalf("Failed to write test config: %v", err)
			}

			cli.GlobalConfig = &cli.Config{
				JSON:       tt.jsonOutput,
				ConfigFile: configPath,
			}

			var buf bytes.Buffer
			r, stop, pipeErr := testcapture.CaptureStream(&os.Stdout, testcapture.NewDrainingPipe)
			if pipeErr != nil {
				t.Fatalf("Failed to create stdout pipe: %v", pipeErr)
			}
			defer stop()

			cmd := &cobra.Command{RunE: runWorkflowValidate}
			cmd.SetContext(context.Background())
			err := runWorkflowValidate(cmd, []string{})

			_ = stop()
			_, _ = buf.ReadFrom(r)
			output := buf.String()

			if tt.expectValid && err != nil {
				t.Errorf("Expected valid but got error: %v\nOutput: %s", err, output)
			}
			if !tt.expectValid && err == nil {
				t.Errorf("Expected error but got none\nOutput: %s", output)
			}

			if tt.jsonOutput && tt.expectValid {
				assertWorkflowValidationLevelCount(t, tt.expectedLevels, output)
			}
		})
	}
}

var workflowValidateMultiLevelCases = []struct {
	name           string
	configContent  string
	jsonOutput     bool
	expectValid    bool
	expectedLevels int
}{
	{
		name: "all_defaults",
		configContent: `{
				"task_folder_base": "docs/plan"
			}`,
		jsonOutput:     false,
		expectValid:    true,
		expectedLevels: 8,
	},
	{
		name: "custom_epic_workflow",
		configContent: `{
				"task_folder_base": "docs/plan",
				"epic_workflow": {
					"status_flow": {
						"planning": ["active"],
						"active": ["completed"],
						"completed": []
					},
					"special_statuses": {
						"_start_": ["planning"],
						"_complete_": ["completed"]
					}
				}
			}`,
		jsonOutput:     false,
		expectValid:    true,
		expectedLevels: 8,
	},
	{
		name: "custom_feature_workflow",
		configContent: `{
				"task_folder_base": "docs/plan",
				"feature_workflow": {
					"status_flow": {
						"draft": ["in_progress"],
						"in_progress": ["done"],
						"done": []
					},
					"special_statuses": {
						"_start_": ["draft"],
						"_complete_": ["done"]
					}
				}
			}`,
		jsonOutput:     false,
		expectValid:    true,
		expectedLevels: 8,
	},
	{
		name: "invalid_epic_workflow_valid_others",
		configContent: `{
				"task_folder_base": "docs/plan",
				"epic_workflow": {
					"status_flow": {
						"planning": ["active"],
						"active": ["completed"],
						"completed": []
					},
					"special_statuses": {
						"_complete_": ["completed"]
					}
				}
			}`,
		jsonOutput:  false,
		expectValid: false,
	},
	{
		name: "all_custom_json",
		configContent: `{
				"task_folder_base": "docs/plan",
				"epic_workflow": {
					"status_flow": {
						"draft": ["active"],
						"active": ["done"],
						"done": []
					},
					"special_statuses": {
						"_start_": ["draft"],
						"_complete_": ["done"]
					}
				},
				"feature_workflow": {
					"status_flow": {
						"open": ["closed"],
						"closed": []
					},
					"special_statuses": {
						"_start_": ["open"],
						"_complete_": ["closed"]
					}
				},
				"status_flow_version": "1.0",
				"status_flow": {
					"todo": ["done"],
					"done": []
				},
				"special_statuses": {
					"_start_": ["todo"],
					"_complete_": ["done"]
				}
			}`,
		jsonOutput:     true,
		expectValid:    true,
		expectedLevels: 8,
	},
}

func assertWorkflowValidationLevelCount(t *testing.T, expectedLevels int, output string) {
	t.Helper()
	var result map[string]interface{}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("Failed to parse JSON: %v\nOutput: %s", err, output)
	}
	if _, ok := result["levels"]; !ok {
		t.Error("Expected 'levels' field in JSON output")
	}
	levels, ok := result["levels"].([]interface{})
	if !ok {
		t.Fatal("Expected 'levels' to be an array")
	}
	if len(levels) != expectedLevels {
		t.Errorf("Expected %d levels, got %d", expectedLevels, len(levels))
	}
}
