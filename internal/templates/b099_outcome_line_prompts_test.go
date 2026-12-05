package templates_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// b099LegacyWorkerPrompts derives, from the embedded workflows, the prompt of
// every non-question worker step whose reply reaches legacy outcome routing.
func b099LegacyWorkerPrompts(t *testing.T) map[string]string {
	t.Helper()
	root := workflow.NewService(t.TempDir())
	prompts := map[string]string{}
	for _, level := range config.KnownWorkflowLevels {
		if level == workflow.LevelQuestion {
			continue // question replies take the handoff path, never routing
		}
		service := root.ForLevel(level)
		before := len(prompts)
		for status, step := range service.GetWorkflow().Steps {
			dispatches := step.Action == config.ActionSpawnAgent || step.Action == config.ActionCheckOrResume
			if dispatches && len(step.Outcomes) > 0 && service.GetResultContract(status) == config.ResultContractLegacy {
				prompts[level+"/"+status] = step.Prompt
			}
		}
		require.Greater(t, len(prompts), before, "level %s contributes no legacy worker step", level)
	}
	require.NotEmpty(t, prompts, "the sweep must cover the shipped legacy worker steps")
	return prompts
}

// B099 A9: `shark run` holds a reply without a bare outcome line, so every
// prompt that feeds that routing has to ask for the line.
func TestB099_A9_LegacyWorkerPromptsAskForTheOutcomeLine(t *testing.T) {
	renderer, err := templates.NewOrchestratorRenderer("../../internal/sharkdata/default_data/prompts")
	require.NoError(t, err)
	for step, prompt := range b099LegacyWorkerPrompts(t) {
		t.Run(step, func(t *testing.T) {
			require.NotEmpty(t, prompt, "worker step has no prompt")
			out, err := renderer.Render(prompt, map[string]string{"id": "E01-F01-001", "title": "Test", "file_path": "docs/plan/x.md"})
			require.NoError(t, err)

			b110PromptContains(t, out, "prompts.outcome-line", "RECOMMENDED OUTCOME, then a colon, a space and one outcome word")
			b110PromptContains(t, out, "prompts.hold-warning", "a runner holds a reply without it as blocked")
		})
	}
}

func TestB099_A9_QuestionRespondersUseTheSeparateHandoff(t *testing.T) {
	root := workflow.NewService(t.TempDir())
	question := root.ForLevel(workflow.LevelQuestion)
	renderer, err := templates.NewOrchestratorRenderer("../../internal/sharkdata/default_data/prompts")
	require.NoError(t, err)

	for _, status := range []string{"open", "answering"} {
		t.Run(status, func(t *testing.T) {
			step, ok := question.GetWorkflow().Steps[status]
			require.True(t, ok, "Question responder status must be present")
			require.Equal(t, "question/respond.md", step.Prompt)

			out, err := renderer.Render(step.Prompt, map[string]string{
				"key":               "Q001",
				"current_responder": "alice",
				"summary":           "Review the proposed change",
			})
			require.NoError(t, err)
			assert.Contains(t, out, "QUESTION_RESPONSE_JSON:")
			assert.NotContains(t, out, "RECOMMENDED OUTCOME:")
		})
	}
}

func b110PromptContains(t *testing.T, out, clause, phrase string) {
	t.Helper()
	require.Contains(t, out, phrase)
	t.Logf("B110_WITNESS %s", clause)
}
