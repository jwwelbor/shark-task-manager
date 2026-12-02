package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
)

// TestB117C04StructuredStepRejectsLegacyOnlyReply proves a step resolved as
// gate_result_v1 fails closed on a text-only reply: one dispatch, no status
// change and no transition write. A dropped selector would route the reply
// through the legacy path and advance the task, failing this test.
func TestB117C04StructuredStepRejectsLegacyOnlyReply(t *testing.T) {
	for name, stdout := range map[string]string{
		"text only outcome":      "RECOMMENDED OUTCOME: verified",
		"envelope without gate":  `{"kind": "final", "recommended_outcome": "verified", "evidence": []}`,
		"malformed gate payload": `{"kind": "final", "recommended_outcome": "verified", "evidence": [], "gate_result": "x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			key := "E01-F01-001"
			shared := &e2eGateTransitioner{
				status:         map[string]string{key: "todo"},
				resultContract: "gate_result_v1",
				outcomeRoles:   map[string]gateresult.OutcomeRole{"verified": gateresult.RoleSuccess},
				outcomes:       map[string]string{"verified": "in_review"},
				transitionErr:  errAssertLegacyTransitionNotCalled,
			}
			coordinator := gatepersist.NewCoordinator(
				&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{},
				fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}},
				shared, shared, &fakeLeaseReleaser{}, shared,
			)
			dispatches := 0
			actionSvc := &MockActionService{
				GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
					return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
				},
			}
			ctrl, err := NewRunController(RunControllerDeps{
				Transitioner: shared,
				ActionSvc:    actionSvc,
				WorkflowSvc:  defaultWorkflowSvc(),
				Dispatchers: map[string]AgentDispatcher{"anthropic": &MockDispatcher{
					DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
						dispatches++
						return &DispatchResult{ExitCode: 0, Stdout: stdout}, nil
					}}},
				GateIngest: &GateIngestDeps{Coordinator: coordinator},
			})
			require.NoError(t, err)

			result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-b117-" + name, SessionID: "s", EntityType: "task"})

			require.NoError(t, err)
			require.NotEqual(t, "completed", result.Outcome)
			require.NotEmpty(t, result.Error)
			require.NotContains(t, result.Error, errAssertLegacyTransitionNotCalled.Error(), "reply must fail in gate ingest, not the legacy transition path")
			require.Equal(t, 1, dispatches)
			require.Equal(t, "todo", shared.status[key])
		})
	}
}
