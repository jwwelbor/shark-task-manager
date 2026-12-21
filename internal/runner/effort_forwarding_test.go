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

	t.Run("forwards trimmed effort", func(t *testing.T) {
		args := buildClaudeArgs(DispatchInput{Instruction: "do work", Model: "sonnet", Effort: " high "})
		require.True(t, containsConsecutive(args, "--model", "sonnet"))
		require.True(t, containsConsecutive(args, "--effort", "high"))
	})
}

func TestBuildCodexArgs_EffortForwarding(t *testing.T) {
	t.Run("omits flag when empty or whitespace", func(t *testing.T) {
		for _, effort := range []string{"", "  \t "} {
			args := buildCodexArgs(DispatchInput{Instruction: "do work", Effort: effort})
			require.NotContains(t, args, "-c")
		}
	})

	t.Run("forwards trimmed effort before autonomous flags", func(t *testing.T) {
		args := buildCodexArgs(DispatchInput{Instruction: "do work", Model: "gpt-5", Effort: " xhigh "})
		require.Equal(t, []string{
			"exec", "-m", "gpt-5", "-c", `model_reasoning_effort="xhigh"`,
			"--full-auto", "--skip-git-repo-check", "do work",
		}, args)
	})
}

func TestRunController_ForwardsPopulatedActionEffort(t *testing.T) {
	step := b099Step("development", map[string]string{"pass": "completed", "fail": "development", "blocked": "development"}, "completed")
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	action := &config.PopulatedAction{
		Action:      config.ActionSpawnAgent,
		AgentType:   "developer",
		Provider:    "anthropic",
		Model:       "sonnet",
		Effort:      "high",
		Instruction: "fixture instruction",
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
			builtCmd, _ = (&ClaudeDispatcher{}).BuildCommand(in)
			return builtCmd, nil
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
	require.Equal(t, "high", gotInput.Effort)
	require.Contains(t, builtCmd, "--effort high")
}
