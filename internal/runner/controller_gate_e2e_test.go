// TestRunController_Run_GateResultV1StepRoutesThroughGateIngest and its
// legacy sibling below are the T-E34-F05-004 REQ-F-005 discriminating
// evidence controller_gate_ingest_test.go's own doc comment flagged as
// missing: they drive the FULL controller.Run() loop (dispatch →
// resultContractFor → branch selection → gate ingest/legacy outcome
// parsing → transition), rather than calling
// ingestGateResultForDispatch/resultContractFor directly. A dispatch-level
// bug in the branch selection itself (e.g. reading the wrong stepInfo, or
// never reaching the gate branch at all) would pass the existing
// unit-level tests but fail these.
package runner

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// e2eGateTransitioner is a controller-facing EntityTransitioner AND a
// gatepersist Transitioner/StatusReader over the same shared status map, so
// a transition applied by the gate coordinator (inside
// ingestGateResultForDispatch) is visible to the controller's own next
// GetNextStatus call in Run()'s loop — proving the two paths are actually
// wired together, not just independently mockable.
type e2eGateTransitioner struct {
	status         map[string]string
	resultContract string
	outcomeRoles   map[string]gateresult.OutcomeRole
	outcomes       map[string]string
	transitionErr  error // set to prove the legacy TransitionStatus path is never called for a gate step
	statusReads    []*services.NextStatusInfo
	statusReadAt   int
	legacyCalls    int
	guardedCalls   int
}

func (t *e2eGateTransitioner) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	if len(t.statusReads) > 0 {
		index := t.statusReadAt
		if index >= len(t.statusReads) {
			index = len(t.statusReads) - 1
		} else {
			t.statusReadAt++
		}
		return t.statusReads[index], nil
	}
	status := t.status[key]
	info := &services.NextStatusInfo{
		CurrentStatus:  status,
		IsTerminal:     status == "in_review",
		ResultContract: t.resultContract,
		OutcomeRoles:   t.outcomeRoles,
		Outcomes:       t.outcomes,
	}
	if status == "todo" {
		// Non-empty AvailableTransitions is required for handleSpawnAgent's
		// post-dispatch read to reach the result_contract branch at all — an
		// empty list short-circuits into the "no transitions available"
		// implicit-status path before ever resolving resultContractFor.
		info.AvailableTransitions = []services.TransitionInfoWithAction{
			{TransitionInfo: workflow.TransitionInfo{TargetStatus: "in_review"}},
		}
	}
	return info, nil
}

func (t *e2eGateTransitioner) TransitionStatus(_ context.Context, _, _ string, _ services.TransitionOptions) (*services.TransitionResult, error) {
	t.legacyCalls++
	return nil, t.transitionErr
}

// gatepersist.Transitioner
func (t *e2eGateTransitioner) Transition(_ context.Context, _ models.EntityType, entityKey, targetStatus, _, _ string, _ gatepersist.TransitionGuard) (string, bool, error) {
	t.guardedCalls++
	from := t.status[entityKey]
	t.status[entityKey] = targetStatus
	return from, from != targetStatus, nil
}

// gatepersist.StatusReader
func (t *e2eGateTransitioner) CurrentStatus(_ context.Context, _ models.EntityType, entityKey string) (string, error) {
	return t.status[entityKey], nil
}

// gatepersist.IdentityResolver -- a stable per-key synthetic ID. This test
// doesn't exercise the round-12 repository-backed identity collision, so
// distinct keys just need distinct IDs.
func (t *e2eGateTransitioner) ResolveEntityID(_ context.Context, entityType models.EntityType, entityKey string) (int64, error) {
	return fakeEntityID(entityType, entityKey), nil
}

// TestRunController_Run_GateResultV1StepRoutesThroughGateIngest drives a
// full controller.Run() loop for a step whose resolved result_contract is
// gate_result_v1: the dispatcher returns a worker-control envelope on
// stdout, and the assertion is that the entity actually transitions to the
// envelope's configured target status via the gate coordinator, with the
// legacy TransitionStatus path never invoked.
func TestRunController_Run_GateResultV1StepRoutesThroughGateIngest(t *testing.T) {
	key := "E01-F01-001"
	shared := &e2eGateTransitioner{
		status:         map[string]string{key: "todo"},
		resultContract: "gate_result_v1",
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "in_review"},
		transitionErr:  errAssertLegacyTransitionNotCalled,
	}
	coordinator := gatepersist.NewCoordinator(
		&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}},
		shared, shared, &fakeLeaseReleaser{}, shared,
	)

	envelope := `{"kind": "final", "recommended_outcome": "pass", "evidence": [],` +
		` "gate_result": {"schema_version": 1, "summary": "all checks passed"}}`

	actionSvc := b106SpawnActionAt("todo")
	dispatchers := map[string]AgentDispatcher{
		"anthropic": &MockDispatcher{DispatchFunc: func(_ context.Context, _ DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 0, Stdout: envelope}, nil
		}},
	}

	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: shared,
		ActionSvc:    actionSvc,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
	})
	if err != nil {
		t.Fatalf("NewRunController: %v", err)
	}

	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-e2e-gate-result-v1", SessionID: "sess-1", EntityType: "task"})
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}
	requireSingleGateAccepted(t, result, shared, key)
}

func requireSingleGateAccepted(t *testing.T, result *RunResult, shared *e2eGateTransitioner, key string) {
	t.Helper()
	if result.Outcome != "no_action" || result.FinalStatus != "in_review" || shared.status[key] != "in_review" {
		t.Fatalf("accepted gate result = outcome %q, final %q, stored %q; want no_action/in_review/in_review (error=%s)", result.Outcome, result.FinalStatus, shared.status[key], result.Error)
	}
	if len(result.Stages) == 0 || result.Stages[0].GateStatus == nil || result.Stages[0].GateStatus.PersistenceState != "transition_applied" {
		t.Fatal("expected the gate stage to carry a transition_applied GateStatus projection")
	}
}

// TestRunController_Run_LegacyStepStillRoutesThroughRecommendedOutcome pins
// the companion acceptance criterion: a non-gate (legacy/omitted
// result_contract) step must continue to transition via the existing
// recommendedOutcome/TransitionStatus path, unaffected by the gate_result_v1
// branch this task added.
func TestRunController_Run_LegacyStepStillRoutesThroughRecommendedOutcome(t *testing.T) {
	key := "E01-F01-002"
	transitioned := false
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(_ context.Context, k string) (*services.NextStatusInfo, error) {
			if transitioned {
				return &services.NextStatusInfo{CurrentStatus: "in_review", IsTerminal: true}, nil
			}
			return &services.NextStatusInfo{
				CurrentStatus: "todo",
				IsTerminal:    false,
				AvailableTransitions: []services.TransitionInfoWithAction{
					{TransitionInfo: workflow.TransitionInfo{TargetStatus: "in_review"}},
				},
				Outcomes: map[string]string{"pass": "in_review"},
			}, nil
		},
		TransitionStatusFunc: func(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
			transitioned = true
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
	actionSvc := &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, _ string, _ map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
		},
	}
	dispatchers := map[string]AgentDispatcher{
		"anthropic": &MockDispatcher{DispatchFunc: func(_ context.Context, _ DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 0, Stdout: "recommended outcome: pass"}, nil
		}},
	}

	ctrl := makeController(t, transitioner, actionSvc, dispatchers)
	result, err := ctrl.Run(context.Background(), key, RunOptions{})
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}
	if !transitioned {
		t.Fatal("expected the legacy TransitionStatus path to be called for a step with no result_contract")
	}
	if result.FinalStatus != "in_review" {
		t.Fatalf("expected FinalStatus=in_review, got %q", result.FinalStatus)
	}
}

// multiStageE2EGateTransitioner is a controller-facing EntityTransitioner
// AND a gatepersist Transitioner/StatusReader driving a two-gate-stage chain
// (code_review -> qa -> completed), both steps resolving result_contract
// gate_result_v1. Unlike e2eGateTransitioner (a single-stage chain), this
// lets a full Run() loop exercise two consecutive gate_result_v1 dispatches
// for the same entity within one invocation — the code-review round-7
// Finding 1 scenario (gaterun.CreateResult's create-once contract colliding
// on a reused run_id across stages).
type multiStageE2EGateTransitioner struct {
	status map[string]string
}

func (t *multiStageE2EGateTransitioner) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	status := t.status[key]
	info := &services.NextStatusInfo{
		CurrentStatus:  status,
		IsTerminal:     status == "completed",
		ResultContract: "gate_result_v1",
		OutcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
	}
	switch status {
	case "code_review":
		info.AvailableTransitions = []services.TransitionInfoWithAction{
			{TransitionInfo: workflow.TransitionInfo{TargetStatus: "qa"}},
		}
		info.Outcomes = map[string]string{"pass": "qa"}
	case "qa":
		info.AvailableTransitions = []services.TransitionInfoWithAction{
			{TransitionInfo: workflow.TransitionInfo{TargetStatus: "completed"}},
		}
		info.Outcomes = map[string]string{"pass": "completed"}
	}
	return info, nil
}

func (t *multiStageE2EGateTransitioner) TransitionStatus(_ context.Context, _, _ string, _ services.TransitionOptions) (*services.TransitionResult, error) {
	return nil, errAssertLegacyTransitionNotCalled
}

// gatepersist.Transitioner
func (t *multiStageE2EGateTransitioner) Transition(_ context.Context, _ models.EntityType, entityKey, targetStatus, _, _ string, _ gatepersist.TransitionGuard) (string, bool, error) {
	from := t.status[entityKey]
	t.status[entityKey] = targetStatus
	return from, from != targetStatus, nil
}

// gatepersist.StatusReader
func (t *multiStageE2EGateTransitioner) CurrentStatus(_ context.Context, _ models.EntityType, entityKey string) (string, error) {
	return t.status[entityKey], nil
}

// gatepersist.IdentityResolver -- see e2eGateTransitioner.ResolveEntityID.
func (t *multiStageE2EGateTransitioner) ResolveEntityID(_ context.Context, entityType models.EntityType, entityKey string) (int64, error) {
	return fakeEntityID(entityType, entityKey), nil
}

// TestRunController_Run_MultiStageGateResultV1DispatchDoesNotReuseRunID is
// the full-loop (controller.Run()) counterpart of
// TestIngestGateResultForDispatch_MultiStageDispatchDoesNotReuseRunID: it
// drives TWO consecutive gate_result_v1 stages (code_review -> qa ->
// completed) for the same entity through one Run() invocation with a SINGLE
// opts.RunID, proving the branch selection and its per-stage RunID scoping
// are actually wired together end-to-end, not just correct at the unit level.
func TestRunController_Run_MultiStageGateResultV1DispatchDoesNotReuseRunID(t *testing.T) {
	key := "E01-F01-001"
	shared := &multiStageE2EGateTransitioner{status: map[string]string{key: "code_review"}}
	coordinator := gatepersist.NewCoordinator(
		&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"code_review": true, "qa": true, "completed": true}},
		shared, shared, &fakeLeaseReleaser{}, shared,
	)

	callCount := 0
	dispatchers := map[string]AgentDispatcher{
		"anthropic": &MockDispatcher{DispatchFunc: func(_ context.Context, _ DispatchInput) (*DispatchResult, error) {
			callCount++
			envelope := fmt.Sprintf(
				`{"kind": "final", "recommended_outcome": "pass", "evidence": [],`+
					` "gate_result": {"schema_version": 1, "summary": "stage %d passed"}}`,
				callCount,
			)
			return &DispatchResult{ExitCode: 0, Stdout: envelope}, nil
		}},
	}
	actionSvc := &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, _ string, _ map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
		},
	}

	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: shared,
		ActionSvc:    actionSvc,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
	})
	if err != nil {
		t.Fatalf("NewRunController: %v", err)
	}

	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-multi-stage-e2e", SessionID: "sess-1", EntityType: "task"})
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}
	requireMultiStageGateAccepted(t, result, shared, key, callCount)
}

func requireMultiStageGateAccepted(t *testing.T, result *RunResult, shared *multiStageE2EGateTransitioner, key string, callCount int) {
	t.Helper()
	if result.Outcome != "completed" || shared.status[key] != "completed" || callCount != 2 || len(result.Stages) != 2 {
		t.Fatalf("multi-stage gate result = outcome %q, stored %q, dispatches %d, stages %d; want completed/completed/2/2 (error=%s)", result.Outcome, shared.status[key], callCount, len(result.Stages), result.Error)
	}
}

var errAssertLegacyTransitionNotCalled = &legacyTransitionCalledError{}

type legacyTransitionCalledError struct{}

func (e *legacyTransitionCalledError) Error() string {
	return "legacy TransitionStatus was called for a gate_result_v1 step; expected the gate coordinator to own the transition"
}

func TestRunController_GateSameStageReworkStopsAndRetiresLease(t *testing.T) {
	key := "B001"
	shared := &e2eGateTransitioner{
		status: map[string]string{key: "todo"}, resultContract: "gate_result_v1",
		outcomeRoles: map[string]gateresult.OutcomeRole{"fail": gateresult.RoleRouteRework},
		outcomes:     map[string]string{"fail": "todo"}, transitionErr: errAssertLegacyTransitionNotCalled,
	}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true}}, shared, shared, lease, shared)
	envelope := `{"kind":"final","recommended_outcome":"fail","evidence":[],"gate_result":{"schema_version":1,"summary":"unresolved"}}`
	calls := 0
	actionSvc := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
	}}
	dispatchers := map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
		calls++
		if calls > 1 {
			require.FailNow(t, "same-stage result dispatched twice")
		}
		return &DispatchResult{ExitCode: 0, Stdout: envelope}, nil
	}}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actionSvc, WorkflowSvc: defaultWorkflowSvc(), Dispatchers: dispatchers, GateIngest: &GateIngestDeps{Coordinator: coordinator}})
	if err != nil {
		require.NoError(t, err)
	}
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-same-stage", SessionID: "sess-1", EntityType: "bug"})
	if err != nil || result.Outcome != "paused" || result.FinalStatus != "todo" || calls != 1 || !lease.released {
		require.FailNowf(t, "assertion failed", "result=%+v error=%v dispatches=%d lease_released=%v", result, err, calls, lease.released)
	}
}

func TestRunController_TaskStructuredSameStageRetryKeepsLease(t *testing.T) {
	key := "E01-F01-001"
	shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"fail": gateresult.RoleRouteRework}, outcomes: map[string]string{"fail": "todo"}, transitionErr: errAssertLegacyTransitionNotCalled}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true}}, shared, shared, lease, shared)
	envelope := `{"kind":"final","recommended_outcome":"fail","evidence":[],"gate_result":{"schema_version":1,"summary":"unresolved"}}`
	calls := 0
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
	}}
	dispatchers := map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
		calls++
		if calls == 2 {
			require.False(t, lease.released, "the second worker must retain the parent lease")
			return &DispatchResult{ExitCode: 1}, nil
		}
		return &DispatchResult{ExitCode: 0, Stdout: envelope}, nil
	}}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: reworkPhaseWorkflowSvc(), Dispatchers: dispatchers, GateIngest: &GateIngestDeps{Coordinator: coordinator}})
	require.NoError(t, err)
	_, err = ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-task-same-stage", SessionID: "sess-1", EntityType: "task"})
	require.NoError(t, err)
	require.Equal(t, 2, calls)
}
