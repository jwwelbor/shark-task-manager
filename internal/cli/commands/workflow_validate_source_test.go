package commands

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/spf13/cobra"
)

// TestWorkflowValidateMultiLevel_SourceField verifies custom vs default source detection
func TestWorkflowValidateMultiLevel_SourceField(t *testing.T) {
	originalConfig := cli.GlobalConfig
	defer func() { cli.GlobalConfig = originalConfig }()
	config.ClearWorkflowCache()

	configContent := `{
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
		}
	}`

	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	cli.GlobalConfig = &cli.Config{
		JSON:       true,
		ConfigFile: configPath,
	}

	cmd := &cobra.Command{RunE: runWorkflowValidate}
	cmd.SetContext(context.Background())
	output, err := captureStdoutForTest(t, func() error {
		return runWorkflowValidate(cmd, []string{})
	})

	if err != nil {
		t.Fatalf("Expected valid but got error: %v", err)
	}

	assertWorkflowValidationLevelSources(t, output)

}

func assertWorkflowValidationLevelSources(t *testing.T, output string) {
	t.Helper()
	var result map[string]interface{}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("Failed to parse JSON: %v\nOutput: %s", err, output)
	}

	levels := result["levels"].([]interface{})

	// Epic should be "custom", feature and task should be "default"
	for _, lvl := range levels {
		l := lvl.(map[string]interface{})
		switch l["level"].(string) {
		case "epic":
			if l["source"] != "custom" {
				t.Errorf("Expected epic source 'custom', got %q", l["source"])
			}
		case "feature":
			if l["source"] != "default" {
				t.Errorf("Expected feature source 'default', got %q", l["source"])
			}
		case "task":
			if l["source"] != "default" {
				t.Errorf("Expected task source 'default', got %q", l["source"])
			}
		}
	}
}
