package workflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildClassTestYAML(stepFields string) string {
	var b strings.Builder
	b.WriteString("start: development\nsteps:\n  development:\n")
	b.WriteString("    phase: development\n    action: spawn_agent\n    agent: developer\n")
	b.WriteString("    skills: [implementation]\n    prompt: task/development.md\n")
	if stepFields != "" {
		b.WriteString(stepFields)
	}
	b.WriteString("    outcomes: {pass: completed, fail: development, blocked: blocked}\n")
	b.WriteString("  blocked:\n    phase: blocked\n    parking: true\n")
	b.WriteString("  completed:\n    phase: done\n    terminal: true\n")
	return b.String()
}

func TestTC15a_WorkflowClassValidationAndYAMLProjection(t *testing.T) {
	cases := []struct {
		name      string
		fields    string
		wantErr   bool
		wantTerms []string
	}{
		{name: "class_plus_model_rejected", fields: "    class: balanced\n    model: sonnet\n", wantErr: true, wantTerms: []string{"development"}},
		{name: "class_plus_provider_rejected", fields: "    class: balanced\n    provider: anthropic\n", wantErr: true, wantTerms: []string{"development"}},
		{name: "class_plus_provider_and_model_rejected", fields: "    class: balanced\n    provider: anthropic\n    model: sonnet\n", wantErr: true, wantTerms: []string{"development"}},
		{name: "unknown_class_rejected", fields: "    class: ultra\n", wantErr: true, wantTerms: []string{"development", "ultra"}},
		{name: "class_plus_effort_accepted", fields: "    class: balanced\n    effort: high\n", wantErr: false},
		{name: "legacy_provider_and_model_accepted", fields: "    provider: anthropic\n    model: sonnet\n", wantErr: false},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(buildClassTestYAML(tt.fields)), 0o600))

			mlw, loadErr := LoadMultiLevelWorkflowFromYAMLDir(dir, "")
			require.NotNil(t, mlw)
			require.NotNil(t, mlw.Task, "task slot must stay populated so shark workflow validate checks it")
			valErr := ValidateWorkflowForLevel(mlw.Task, "task")

			if tt.wantErr {
				require.Error(t, loadErr, "LoadMultiLevelWorkflowFromYAMLDir must reject invalid step class")
				require.Error(t, valErr, "ValidateWorkflowForLevel must reject invalid step class")
				for _, term := range tt.wantTerms {
					assert.Contains(t, loadErr.Error(), term)
					assert.Contains(t, valErr.Error(), term)
				}
				return
			}
			require.NoError(t, loadErr)
			require.NoError(t, valErr)
		})
	}
}

func TestTC15a_StepClassProjectsToOrchestratorAndPopulatedAction(t *testing.T) {
	dir := t.TempDir()
	yamlText := buildClassTestYAML("    class: deep\n    effort: high\n")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(yamlText), 0o600))

	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(dir, "")
	require.NoError(t, err)

	meta := mlw.Task.StatusMetadata["development"]
	require.NotNil(t, meta.OrchestratorAction)
	assert.Equal(t, modelclass.Deep, meta.OrchestratorAction.Class)
	assert.Equal(t, "high", meta.OrchestratorAction.Effort)
	require.NoError(t, meta.OrchestratorAction.Validate())
	require.NoError(t, meta.OrchestratorAction.ValidateWithContext("development"))

	pop := meta.OrchestratorAction.ToPopulatedAction(map[string]string{"id": "T-E07-F46-001"})
	assert.Equal(t, modelclass.Deep, pop.Class)
	assert.Equal(t, "high", pop.Effort)

	conflict := &action.OrchestratorAction{
		Action: action.ActionSpawnAgent, AgentType: "developer",
		Class: modelclass.Balanced, Provider: "anthropic",
		Skills: []string{"implementation"}, InstructionTemplate: "Work on {id}",
	}
	assert.Error(t, conflict.Validate())
	assert.ErrorContains(t, conflict.ValidateWithContext("development"), "development")

	unknown := &action.OrchestratorAction{
		Action: action.ActionSpawnAgent, AgentType: "developer",
		Class: "ultra", Skills: []string{"implementation"}, InstructionTemplate: "Work on {id}",
	}
	assert.ErrorContains(t, unknown.Validate(), "ultra")
	assert.ErrorContains(t, unknown.ValidateWithContext("development"), "ultra")
}
