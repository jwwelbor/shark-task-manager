package commands

import (
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

func TestWorkflowListCommandEntityFilterJSON(t *testing.T) {
	output, err := runWorkflowListForTest(t, `{"task_folder_base": "docs/plan"}`, true, false, "bug")
	if err != nil {
		t.Fatalf("Unexpected error: %v\nOutput: %s", err, output)
	}

	var display MultiLevelWorkflowDisplay
	if err := json.Unmarshal([]byte(output), &display); err != nil {
		t.Fatalf("Failed to parse JSON output: %v\nOutput: %s", err, output)
	}
	if len(display.Levels) != 1 {
		t.Fatalf("Expected one filtered level, got %d", len(display.Levels))
	}
	if display.Levels[0].Level != "bug" {
		t.Fatalf("Expected bug level, got %q", display.Levels[0].Level)
	}
}

// TestWorkflowListCommandJSON tests the JSON output of workflow list command
func TestWorkflowListCommandJSON(t *testing.T) {
	originalConfig := cli.GlobalConfig
	defer func() { cli.GlobalConfig = originalConfig }()

	for _, tt := range workflowListJSONCases {
		t.Run(tt.name, func(t *testing.T) {
			output, err := runWorkflowListForTest(t, tt.configContent, true, false)

			if err != nil {
				t.Fatalf("Unexpected error: %v\nOutput: %s", err, output)
			}

			var display MultiLevelWorkflowDisplay
			if err := json.Unmarshal([]byte(output), &display); err != nil {
				t.Fatalf("Failed to parse JSON output: %v\nOutput: %s", err, output)
			}

			tt.checkFunc(t, display)
		})
	}
}

var workflowListJSONCases = []struct {
	name          string
	configContent string
	checkFunc     func(t *testing.T, display MultiLevelWorkflowDisplay)
}{
	{
		name: "all_defaults_json",
		configContent: `{
				"task_folder_base": "docs/plan"
			}`,
		checkFunc: func(t *testing.T, display MultiLevelWorkflowDisplay) {
			// All levels in config.KnownWorkflowLevels should be present.
			for _, lvl := range []string{"epic", "feature", "task", "sprint", "bug", "change", "tech_debt", "question"} {
				if findLevel(display, lvl) == nil {
					t.Fatalf("Expected %s level in JSON output", lvl)
				}
			}
			for _, lvl := range []string{"epic", "feature", "task"} {
				ld := findLevel(display, lvl)
				if ld.Source != "default" {
					t.Errorf("Expected %s source 'default', got %q", lvl, ld.Source)
				}
			}
			if epic := findLevel(display, "epic"); epic.Level != "epic" {
				t.Errorf("Expected epic level 'epic', got %q", epic.Level)
			}
		},
	},
	{
		name: "custom_task_json",
		configContent: `{
				"task_folder_base": "docs/plan",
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
		checkFunc: func(t *testing.T, display MultiLevelWorkflowDisplay) {
			task := findLevel(display, "task")
			epic := findLevel(display, "epic")
			if task.Source != "custom" {
				t.Errorf("Expected task source 'custom', got %q", task.Source)
			}
			if epic.Source != "default" {
				t.Errorf("Expected epic source 'default', got %q", epic.Source)
			}
			if task.StatusCount != 2 {
				t.Errorf("Expected 2 task statuses, got %d", task.StatusCount)
			}
		},
	},
	{
		name: "planning_aggregation_in_json",
		configContent: `{
				"task_folder_base": "docs/plan"
			}`,
		checkFunc: func(t *testing.T, display MultiLevelWorkflowDisplay) {
			epic := findLevel(display, "epic")
			feature := findLevel(display, "feature")

			// Check epic workflow has planning and aggregation markers
			foundPlanning := false
			foundAggregation := false
			for _, s := range epic.Statuses {
				if s.IsPlanning {
					foundPlanning = true
				}
				if s.AggregatesFrom != "" {
					foundAggregation = true
					if s.AggregatesFrom != "features" {
						t.Errorf("Expected epic aggregates_from 'features', got %q", s.AggregatesFrom)
					}
				}
			}
			if !foundPlanning {
				t.Error("Expected at least one planning status in epic workflow")
			}
			if !foundAggregation {
				t.Error("Expected at least one aggregation status in epic workflow")
			}

			// Check feature workflow aggregates tasks
			foundTaskAgg := false
			for _, s := range feature.Statuses {
				if s.AggregatesFrom == "tasks" {
					foundTaskAgg = true
				}
			}
			if !foundTaskAgg {
				t.Error("Expected feature workflow to have a status aggregating tasks")
			}
		},
	},
}
