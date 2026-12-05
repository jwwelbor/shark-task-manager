package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

func TestB106_A2_ProcessFailuresDoNotRoute(t *testing.T) {
	cases := []struct {
		name, action, arg string
		cancelled         bool
	}{
		{"nonzero", "exit", "2", false},
		{"stdout too large", "repeat_stdout", fmt.Sprint(workercontrol.MaxEnvelopeBytes + 1), false},
		{"stderr too large", "repeat_stderr", fmt.Sprint(workercontrol.MaxEnvelopeBytes + 1), false},
		{"cancelled", "sleep", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transitioner := &b099Transitioner{reads: []b099Read{b099Status("in_progress", "completed")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
			d := &ClaudeDispatcher{cmdFactory: helperCommand(t, tc.action, tc.arg), lookPathFunc: successLookPath}
			deps.Dispatchers = map[string]AgentDispatcher{"anthropic": d}
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			ctx := context.Background()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			result, err := ctrl.Run(ctx, b099Key, RunOptions{EntityType: "task"})
			require.NoError(t, err)
			require.Equal(t, "failed", result.Outcome)
			require.Zero(t, result.StagesCompleted)
			require.Empty(t, transitioner.targets)
		})
	}
}

func TestB106_A2_NonzeroPreservesAgentFailure(t *testing.T) {
	d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "exit", "2"), lookPathFunc: successLookPath}
	result, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task"})
	var failure *AgentFailedError
	require.True(t, errors.As(err, &failure))
	require.Equal(t, 2, failure.ExitCode)
	require.Equal(t, 2, result.ExitCode)
}
