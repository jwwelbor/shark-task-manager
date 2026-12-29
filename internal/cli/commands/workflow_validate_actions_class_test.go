package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTC15a_ValidateStatusAction_ClassRules(t *testing.T) {
	cases := []struct {
		name         string
		status       string
		act          *config.OrchestratorAction
		wantValid    bool
		wantSeverity string
		wantMsgTerm  string
	}{
		{
			name: "class_only_spawn_agent_valid_without_warning", status: "development",
			act:       &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: modelclass.Balanced, Effort: "high", Skills: []string{"implementation"}, InstructionTemplate: "Implement {id}"},
			wantValid: true,
		},
		{
			name: "class_only_check_or_resume_valid_without_warning", status: "in_progress",
			act:       &config.OrchestratorAction{Action: config.ActionCheckOrResume, AgentType: "developer", Class: modelclass.Balanced, Skills: []string{"implementation"}, InstructionTemplate: "Resume {id}"},
			wantValid: true,
		},
		{
			name: "class_with_model_is_error", status: "development",
			act:          &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: modelclass.Balanced, Model: "sonnet", Skills: []string{"implementation"}, InstructionTemplate: "Implement {id}"},
			wantValid:    false,
			wantSeverity: "error",
			wantMsgTerm:  "development",
		},
		{
			name: "empty_class_and_empty_provider_still_warns", status: "development",
			act:          &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Skills: []string{"implementation"}, InstructionTemplate: "Implement {id}"},
			wantValid:    false,
			wantSeverity: "warning",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			res := validateStatusAction(tt.status, &config.StatusMetadata{Phase: "development", OrchestratorAction: tt.act}, false)
			assert.Equal(t, tt.wantValid, res.Valid, "unexpected result: %+v", res)
			assert.Equal(t, tt.wantSeverity, res.Severity)
			if tt.wantMsgTerm != "" {
				assert.Contains(t, res.Message, tt.wantMsgTerm)
			}
		})
	}
}

func TestTC15a_RenderShowActionResult_PrintsClassWhenSet(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = false
	t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

	withClass := &showActionResult{
		EntityKey:  "E07-F46",
		EntityType: "feature",
		Status:     "specification",
		Action: &action.PopulatedAction{
			Action:      config.ActionSpawnAgent,
			AgentType:   "architect",
			Class:       modelclass.Deep,
			Skills:      []string{"specification-writing"},
			Instruction: "Write spec",
		},
	}
	out, err := captureStdoutForTest(t, func() error {
		return renderShowActionResult(withClass)
	})
	require.NoError(t, err)
	assert.Contains(t, out, "Class:       deep\n")

	withoutClass := &showActionResult{
		EntityKey:  "E07-F46",
		EntityType: "feature",
		Status:     "specification",
		Action: &action.PopulatedAction{
			Action:      config.ActionSpawnAgent,
			AgentType:   "architect",
			Provider:    "anthropic",
			Model:       "opus",
			Instruction: "Write spec",
		},
	}
	out, err = captureStdoutForTest(t, func() error {
		return renderShowActionResult(withoutClass)
	})
	require.NoError(t, err)
	assert.NotContains(t, out, "Class:")
}

func TestTC15a_RunWorkflowValidate_RejectsClassWithModel(t *testing.T) {
	origConfig := cli.GlobalConfig
	t.Cleanup(func() {
		cli.GlobalConfig = origConfig
		config.ClearWorkflowCache()
	})
	config.ClearWorkflowCache()

	tmpDir := t.TempDir()
	wfDir := filepath.Join(tmpDir, "workflow")
	require.NoError(t, os.MkdirAll(wfDir, 0o755))
	badYAML := `start: development
steps:
  development:
    phase: development
    action: spawn_agent
    agent: developer
    class: balanced
    model: sonnet
    skills: [implementation]
    prompt: task/development.md
    outcomes: {pass: completed, fail: development, blocked: blocked}
  blocked:
    phase: blocked
    parking: true
  completed:
    phase: done
    terminal: true
`
	require.NoError(t, os.WriteFile(filepath.Join(wfDir, "task.yaml"), []byte(badYAML), 0o600))
	cfgPath := filepath.Join(tmpDir, ".sharkconfig.json")
	cfgJSON := fmt.Sprintf(`{"workflow_config": %q}`, "workflow")
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))

	cli.GlobalConfig = &cli.Config{JSON: true, ConfigFile: cfgPath}
	cmd := &cobra.Command{RunE: runWorkflowValidate}
	cmd.SetContext(context.Background())

	out, err := captureStdoutForTest(t, func() error {
		return runWorkflowValidate(cmd, nil)
	})
	require.Error(t, err, "shark workflow validate must fail on class + model")
	assert.Contains(t, out, "development")
	assert.Contains(t, out, "provider or model")
}
