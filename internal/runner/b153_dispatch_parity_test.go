package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
)

// The controller must dispatch for exactly the actions that
// action.DispatchesWorker names. A guard test in the CLI package checks that the
// run command takes a lease for each of those (B154).
func TestB154_ControllerDispatchesExactlyTheDispatchingActions(t *testing.T) {
	for _, name := range action.ValidActionTypes {
		t.Run(name, func(t *testing.T) {
			dispatches := 0
			transitioner := &b099Transitioner{reads: []b099Read{b099Status("working", "done"), b099Status("working", "done"), b099Status("completed")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"working": name}))
			deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{
				DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
					dispatches++
					return &DispatchResult{Command: "mock-cmd"}, nil
				},
			}}
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			_, err = ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "tech_debt", MaxDispatches: 1})
			require.NoError(t, err)
			assert.Equal(t, action.DispatchesWorker(name), dispatches > 0)
		})
	}
}

// A refused reply is a paid review; it must survive the refusal.
func TestB153_RefusedReplyIsKept(t *testing.T) {
	const reply = "Waiting for the helper.\n{\"kind\":\"final\"}"
	root := t.TempDir()
	step := b099Status("working", "done")
	step.info.ResultContract = resultContractGateResultV1
	deps := b099Deps(&b099Transitioner{reads: []b099Read{step}}, b099Actions(map[string]string{"working": action.ActionSpawnAgent}))
	deps.Dispatchers = b099Dispatch(&DispatchResult{Command: "mock-cmd", Stdout: reply}, nil)
	deps.GateIngest = &GateIngestDeps{Coordinator: newFakeCoordinator(b099Key)}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "bug", ProjectRoot: root, RunID: "b153"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.NotEmpty(t, result.RefusedReplyPath)
	kept, err := os.ReadFile(filepath.Join(root, result.RefusedReplyPath))
	require.NoError(t, err)
	assert.Equal(t, reply, string(kept))
}
