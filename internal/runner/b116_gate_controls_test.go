package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/stretchr/testify/require"
)

func TestB116_C2_StructuredHoldTerminalAndCaseControls(t *testing.T) {
	for _, tc := range []struct{ name, target, outcome string }{{"case variant", "TODO", "paused"}, {"terminal target", "completed", "completed"}} {
		t.Run(tc.name, func(t *testing.T) {
			const key = "E01-F01-001"
			base := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"park": gateresult.RoleHold}, outcomes: map[string]string{"park": tc.target}}
			lease := &b116IdempotentLease{}
			notes := &fakeNoteWriter{}
			coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "TODO": true, "completed": true}}, base, base, lease, base)
			calls := 0
			controller, err := NewRunController(RunControllerDeps{Transitioner: base, ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
				return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
			}}, WorkflowSvc: defaultWorkflowSvc(), Dispatchers: b116Dispatcher(&calls, b116Envelope("park")), GateIngest: &GateIngestDeps{Coordinator: coordinator}})
			require.NoError(t, err)
			result, err := controller.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "b116-control", SessionID: "session", EntityType: "task"})
			require.NoError(t, err)
			require.Equal(t, tc.outcome, result.Outcome, result.Error)
			require.Equal(t, tc.target, result.FinalStatus)
			require.Equal(t, 1, calls)
			require.Equal(t, 1, lease.releases)
			require.Equal(t, "park", lease.outcome)
			require.Equal(t, "session", lease.session)
		})
	}
}
