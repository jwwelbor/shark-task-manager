package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/require"
)

func TestBuildClaudeArgs_EffortForwarding(t *testing.T) {
	t.Run("omits flag when empty or whitespace", func(t *testing.T) {
		for _, effort := range []string{"", "   "} {
			args := buildClaudeArgs(DispatchInput{Instruction: "do work", Effort: effort})
			require.NotContains(t, args, "--effort")
		}
	})

	t.Run("forwards trimmed effort with and without model", func(t *testing.T) {
		withModel := buildClaudeArgs(DispatchInput{Instruction: "do work", Model: "sonnet", Effort: " high "})
		require.True(t, containsConsecutive(withModel, "--model", "sonnet"))
		require.True(t, containsConsecutive(withModel, "--effort", "high"))

		withoutModel := buildClaudeArgs(DispatchInput{Instruction: "do work", Effort: "medium"})
		require.NotContains(t, withoutModel, "--model")
		require.True(t, containsConsecutive(withoutModel, "--effort", "medium"))
	})
}

func TestBuildCodexArgs_EffortForwarding(t *testing.T) {
	t.Run("omits flag when empty or whitespace", func(t *testing.T) {
		for _, effort := range []string{"", "  \t "} {
			args := buildCodexArgs(DispatchInput{Instruction: "do work", Effort: effort})
			require.NotContains(t, args, "-c")
		}
	})

	t.Run("forwards trimmed effort with and without model", func(t *testing.T) {
		withModel := buildCodexArgs(DispatchInput{Instruction: "do work", Model: "gpt-5", Effort: " xhigh "})
		require.Equal(t, []string{
			"exec", "-m", "gpt-5", "-c", `model_reasoning_effort="xhigh"`,
			"-s", "workspace-write", "--skip-git-repo-check", "do work",
		}, withModel)

		withoutModel := buildCodexArgs(DispatchInput{Instruction: "do work", Effort: "low"})
		require.Equal(t, []string{
			"exec", "-c", `model_reasoning_effort="low"`,
			"-s", "workspace-write", "--skip-git-repo-check", "do work",
		}, withoutModel)
	})
}

func TestRunController_ForwardsPopulatedActionEffort(t *testing.T) {
	for _, tc := range []struct{ name, effort, wantCmd, forbid string }{
		{"configured effort", "high", "--effort high", ""},
		{"blank effort omitted", "  ", "", "--effort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := b099Step("development", map[string]string{"pass": "completed", "fail": "development", "blocked": "development"}, "completed")
			transitioner := &b099Transitioner{reads: []b099Read{step}}
			action := &config.PopulatedAction{
				Action: config.ActionSpawnAgent, AgentType: "developer",
				Provider: "anthropic", Model: "sonnet", Effort: tc.effort, Instruction: "fixture instruction",
			}
			actions := &MockActionService{
				GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
					return action, nil
				},
			}
			var gotInput DispatchInput
			var builtCmd string
			dispatcher := &MockDispatcher{
				BuildCommandFunc: func(in DispatchInput) (string, error) {
					var err error
					builtCmd, err = (&ClaudeDispatcher{}).BuildCommand(in)
					return builtCmd, err
				},
				DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
					gotInput = in
					return &DispatchResult{Stdout: "RECOMMENDED OUTCOME: pass"}, nil
				},
			}
			deps := b099Deps(transitioner, actions)
			deps.Dispatchers = map[string]AgentDispatcher{"anthropic": dispatcher}
			controller, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := controller.Run(context.Background(), b099Key, RunOptions{EntityType: "task", SessionID: "session"})
			require.NoError(t, err)
			require.Equal(t, "completed", result.Outcome, result.Error)
			require.Equal(t, tc.effort, gotInput.Effort)
			if tc.wantCmd != "" {
				require.Contains(t, builtCmd, tc.wantCmd)
			}
			if tc.forbid != "" {
				require.NotContains(t, builtCmd, tc.forbid)
			}
		})
	}
}
