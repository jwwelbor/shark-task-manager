package runner

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestB115RunnerReportsHoldSelectionFailure(t *testing.T) {
	for _, action := range []string{config.ActionAdvanceStatus, config.ActionSpawnAgent} {
		t.Run(action, func(t *testing.T) {
			cause := &models.DependencyHoldSelectionError{Cause: errors.New("task blocked phase ambiguous: set primary: true")}
			read := b099Status("development", "completed")
			transitioner := &b099Transitioner{reads: []b099Read{read, read}, transitionErr: cause}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"development": action}))
			dispatches := 0
			deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				dispatches++
				return &DispatchResult{ExitCode: 0}, nil
			}}}
			controller, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := controller.Run(context.Background(), b099Key, RunOptions{EntityType: "task"})
			require.NoError(t, err)
			require.Equal(t, "failed", result.Outcome)
			require.Contains(t, result.Error, cause.Error())
			require.Equal(t, []string{"completed"}, transitioner.targets)
			if action == config.ActionAdvanceStatus {
				require.Zero(t, dispatches)
			} else {
				require.Equal(t, 1, dispatches)
			}
		})
	}
}
