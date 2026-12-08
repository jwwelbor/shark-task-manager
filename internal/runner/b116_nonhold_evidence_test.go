package runner

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/stretchr/testify/require"
)

// A self-route is not itself a hold: cancellation and task rework retain the
// lease and their first-stage side effects before the next worker starts.
func TestB116_C3_NonHoldSelfRouteRetainsLeaseAndOperations(t *testing.T) {
	cases := []struct {
		name, outcome, fields string
		role                  gateresult.OutcomeRole
	}{
		{"cancelled", "again", `"no_kickback_reason":"dropped"`, gateresult.RoleCancelled},
		{"kickback", "again", `"kickbacks":[{"entity_key":"E01-F01-002","target_status":"todo","reason":"redo"}]`, gateresult.RoleKickbackRework},
		{"route rework named blocked", "blocked", "", gateresult.RoleRouteRework},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const key = "E01-F01-001"
			base := &e2eGateTransitioner{status: map[string]string{key: "todo", "E01-F01-002": "in_review"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{tc.outcome: tc.role, "pass": gateresult.RoleSuccess}, outcomes: map[string]string{tc.outcome: "todo", "pass": "completed"}}
			store := &b116DistinctTransitioner{e2eGateTransitioner: base}
			lease, notes, rework := &b116IdempotentLease{}, &fakeNoteWriter{}, &b116PayloadRework{}
			coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true, "completed": true}}, store, store, lease, store)
			coordinator.ReworkRoutes, coordinator.QuestionBlocker, coordinator.RoutedRework = rework, rework, rework
			calls := 0
			dispatcher := &MockDispatcher{DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
				calls++
				require.LessOrEqual(t, calls, 2)
				require.Equal(t, "todo", input.Status)
				if calls == 1 {
					fields := ""
					if tc.fields != "" {
						fields = "," + tc.fields
					}
					return &DispatchResult{Stdout: fmt.Sprintf(`{"kind":"final","recommended_outcome":%q,"evidence":[],"gate_result":{"schema_version":1,"summary":"first"%s}}`, tc.outcome, fields)}, nil
				}
				assertB116NonHoldFirstStage(t, tc.name, tc.outcome, tc.role, base, store, lease, notes, rework)
				return &DispatchResult{Stdout: `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"done"}}`}, nil
			}}
			controller, err := NewRunController(RunControllerDeps{Transitioner: base, ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
				return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
			}}, WorkflowSvc: reworkPhaseWorkflowSvc(), Dispatchers: map[string]AgentDispatcher{"anthropic": dispatcher}, GateIngest: &GateIngestDeps{Coordinator: coordinator}})
			require.NoError(t, err)
			result, err := controller.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "b116-nonhold", SessionID: "session", EntityType: "task"})
			require.NoError(t, err)
			require.Equal(t, "completed", result.Outcome, result.Error)
			require.Equal(t, "completed", result.FinalStatus)
			require.Equal(t, 2, calls)
			require.Len(t, store.guards, 2)
			require.Equal(t, "pass", store.guards[1].Outcome)
			require.Equal(t, "session", store.guards[1].SessionID)
			require.Equal(t, 1, lease.releases)
			require.Equal(t, "pass", lease.outcome)
			require.Equal(t, "session", lease.session)
		})
	}
}

func assertB116NonHoldFirstStage(t *testing.T, name, outcome string, role gateresult.OutcomeRole, base *e2eGateTransitioner, store *b116DistinctTransitioner, lease *b116IdempotentLease, notes *fakeNoteWriter, rework *b116PayloadRework) {
	t.Helper()
	require.Zero(t, lease.releases)
	require.Equal(t, "todo", base.status["E01-F01-001"])
	require.Len(t, store.guards, 1)
	require.Equal(t, outcome, store.guards[0].Outcome)
	require.Equal(t, "session", store.guards[0].SessionID)
	require.Contains(t, notes.notes[0].metadata, `"role":"`+string(role)+`"`)
	if name == "kickback" {
		require.Len(t, notes.notes, 1)
		require.Equal(t, []string{"E01-F01-002"}, rework.keys)
		require.Equal(t, []string{"again"}, rework.outcomes)
		require.Equal(t, []string{"todo"}, rework.targets)
		require.Contains(t, rework.reasons[0], "redo")
	} else if name == "cancelled" {
		require.Len(t, notes.notes, 2)
		require.Empty(t, rework.keys)
		require.Equal(t, "[no_kickback_reason] dropped", notes.notes[1].content)
	} else {
		require.Len(t, notes.notes, 1)
		require.Empty(t, rework.keys)
	}
}
