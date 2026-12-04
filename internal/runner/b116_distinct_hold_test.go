package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type b116DistinctTransitioner struct {
	*e2eGateTransitioner
	guards           []gatepersist.TransitionGuard
	role             gateresult.OutcomeRole
	beforeTransition func()
}

func (s *b116DistinctTransitioner) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	status := s.status[key]
	info := &services.NextStatusInfo{CurrentStatus: status, IsTerminal: status == "completed", ResultContract: "gate_result_v1"}
	if status != "completed" {
		info.AvailableTransitions = []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "completed"}}}
		if status == "todo" {
			info.Outcomes = map[string]string{"park": "doing"}
			info.OutcomeRoles = map[string]gateresult.OutcomeRole{"park": s.role}
		} else {
			info.Outcomes = map[string]string{"pass": "completed"}
			info.OutcomeRoles = map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}
		}
	}
	return info, nil
}

func (s *b116DistinctTransitioner) Transition(ctx context.Context, entity models.EntityType, key, target, reason, agent string, guard gatepersist.TransitionGuard) (string, bool, error) {
	s.guards = append(s.guards, guard)
	if s.beforeTransition != nil {
		s.beforeTransition()
	}
	return s.e2eGateTransitioner.Transition(ctx, entity, key, target, reason, agent, guard)
}

type b116DistinctLease struct {
	outcomes []string
	sessions []string
}

func (l *b116DistinctLease) Release(_ context.Context, _, _, session, outcome string, _ bool) (bool, error) {
	l.sessions = append(l.sessions, session)
	l.outcomes = append(l.outcomes, outcome)
	return true, nil
}

func TestB116_C2_DistinctHoldKeepsLeaseUntilNextWorkerFinishes(t *testing.T) {
	for _, role := range []gateresult.OutcomeRole{gateresult.RoleHold, gateresult.RoleBlocked} {
		t.Run(string(role), func(t *testing.T) { testB116DistinctHold(t, role) })
	}
}

func testB116DistinctHold(t *testing.T, role gateresult.OutcomeRole) {
	t.Helper()
	const key = "E01-F01-001"
	store := &b116DistinctTransitioner{e2eGateTransitioner: &e2eGateTransitioner{status: map[string]string{key: "todo"}}, role: role}
	lease := &b116DistinctLease{}
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "doing": true, "completed": true}}, store, store, lease, store)
	root := t.TempDir()
	calls := 0
	dispatcher := &MockDispatcher{DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
		calls++
		if calls > 2 {
			return &DispatchResult{ExitCode: 1, Stderr: "unexpected redispatch"}, nil
		}
		if calls == 1 {
			require.Equal(t, "todo", input.Status)
			return &DispatchResult{Stdout: b116Envelope("park")}, nil
		}
		require.Equal(t, "doing", input.Status)
		require.Empty(t, lease.outcomes, "the first nonterminal hold must retain the claim")
		require.Equal(t, "doing", store.status[key])
		return &DispatchResult{Stdout: `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"done"}}`}, nil
	}}
	controller, err := NewRunController(RunControllerDeps{Transitioner: store, ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
	}}, WorkflowSvc: defaultWorkflowSvc(), Dispatchers: map[string]AgentDispatcher{"anthropic": dispatcher}, GateIngest: &GateIngestDeps{Coordinator: coordinator}})
	require.NoError(t, err)
	result, err := controller.Run(context.Background(), key, RunOptions{ProjectRoot: root, RunID: "b116-distinct", SessionID: "b116-session", EntityType: "task"})
	require.NoError(t, err)
	require.Equal(t, "completed", result.Outcome, result.Error)
	require.Equal(t, "completed", result.FinalStatus)
	require.Equal(t, 2, calls)
	require.Len(t, store.guards, 2)
	require.Equal(t, "b116-session", store.guards[0].SessionID)
	require.Equal(t, "park", store.guards[0].Outcome)
	require.Equal(t, "b116-session", store.guards[1].SessionID)
	require.Equal(t, "pass", store.guards[1].Outcome)
	require.Len(t, notes.notes, 3)
	require.Equal(t, "[todo] held", notes.notes[0].content)
	require.Contains(t, notes.notes[0].metadata, `"role":"`+string(role)+`"`)
	require.Contains(t, notes.notes[0].metadata, `"outcome_key":"park"`)
	require.Equal(t, "[no_kickback_reason] waiting on owner", notes.notes[1].content)
	require.Equal(t, "[doing] done", notes.notes[2].content)
	require.Equal(t, []string{"pass"}, lease.outcomes)
	require.Equal(t, []string{"b116-session"}, lease.sessions)
	resultPath := filepath.Join(root, ".shark", "runs", gateStageRunID("b116-distinct", key, 1), "result.json")
	accepted, err := os.ReadFile(resultPath)
	require.NoError(t, err)
	require.Equal(t, b116Envelope("park"), string(accepted))
}
