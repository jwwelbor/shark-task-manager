package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestB106_A4_GateControllerDecodedReply(t *testing.T) {
	key := "E01-F01-001"
	shared := &e2eGateTransitioner{
		status:         map[string]string{key: "todo"},
		resultContract: "gate_result_v1",
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "in_review"},
		transitionErr:  errAssertLegacyTransitionNotCalled,
	}
	notes := &fakeNoteWriter{}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(
		notes, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}},
		shared, shared, lease, shared,
	)

	envelope := `{"kind": "final", "recommended_outcome": "pass",` +
		` "evidence": [{"kind":"check","pointer":"checks.json","summary":"verified"}],` +
		` "gate_result": {"schema_version": 1, "summary": "all checks passed"}}`

	actionSvc := b106SpawnActionAt("todo")
	encoded, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": envelope})
	require.NoError(t, err)
	dispatchers := map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath}}

	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: shared,
		ActionSvc:    actionSvc,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
	})
	require.NoError(t, err)
	buf := captureSlog(t)
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-e2e-gate-result-v1", SessionID: "sess-1", EntityType: "task", Observability: obsEnabled(0)})
	require.NoError(t, err)
	require.Equal(t, "no_action", result.Outcome, result.Error)
	require.Equal(t, "in_review", result.FinalStatus)
	require.Equal(t, "in_review", shared.status[key])
	require.NotEmpty(t, result.Stages)
	require.NotNil(t, result.Stages[0].GateStatus)
	require.Equal(t, "transition_applied", string(result.Stages[0].GateStatus.PersistenceState))
	transitions := eventsByMsg(parseEvents(t, buf), "run.stage.transition")
	require.Len(t, transitions, 1)
	requireGateEvidence(t, notes.notes, key)
	require.False(t, lease.released)
}

func TestB106_O2_KickbackPreflightErrorIsBounded(t *testing.T) {
	err := fmt.Errorf("preflight: %w", &gatepersist.KickbackValidationError{
		EntityKey:    "private-entity-marker",
		TargetStatus: "private-status-marker",
	})
	got := safeGateDispatchError(err)
	require.Equal(t, "invalid GateResult v1 kickback directive", got)
	require.NotContains(t, got, "private-entity-marker")
	require.NotContains(t, got, "private-status-marker")
}

func TestB106_GateErrorsKeepSafeActionableCategories(t *testing.T) {
	private := errors.New("private-worker-marker")
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("wrapped: %w", &services.ResearchTransitionError{Err: private}), "research transition failed; inspect the research source and retry"},
		{fmt.Errorf("private-worker-marker: %w", services.ErrParkingExitNotAllowed), "parking exit not allowed; resume the parked status or use --force with --reason"},
		{fmt.Errorf("private-worker-marker: %w", services.ErrParkingResumeUnresolved), "parking resume is unresolved; inspect status history or use --force with --reason"},
		{private, "GateResult v1 ingestion failed"},
	} {
		got := safeGateDispatchError(tc.err)
		require.Equal(t, tc.want, got)
		require.NotContains(t, got, "private-worker-marker")
	}
}

func b106SpawnActionAt(onlyStatus string) *MockActionService {
	return &MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
		if status != onlyStatus {
			return nil, nil
		}
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
	}}
}

func TestB106_O8_TransitionlessRefreshRejectsStructuredGateBeforeCompletion(t *testing.T) {
	workers := map[string]string{
		"valid":   `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"private-worker-marker"}}`,
		"invalid": `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"private-worker-marker",`,
	}
	for name, workerReply := range workers {
		for _, capture := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/capture-%t", name, capture), func(t *testing.T) {
				runB106O8Case(t, name, workerReply, capture)
			})
		}
	}
}

func runB106O8Case(t *testing.T, name, workerReply string, capture bool) {
	t.Helper()
	ctrl, transitioner, notes, lease, rawProviderOutput := b106O8GateController(t, b099Key, workerReply)
	buf := captureSlog(t)
	root := t.TempDir()
	runID := "b106-o8-" + name
	obs := obsWithTranscripts(0, capture)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{
		EntityType: "task", RunID: runID, SessionID: "session-o8",
		ProjectRoot: root, Observability: obs,
	})
	require.NoError(t, err)
	events := parseEvents(t, buf)
	failures := eventsByMsg(events, "run.stage.error")
	requireB106O8Rejected(t, result, transitioner, notes, lease, events, buf.String())

	transcriptPath := filepath.Join(root, relPathFor(runID, b099Key, 1, "todo", "anthropic"))
	transcript, readErr := os.ReadFile(transcriptPath)
	if !capture {
		require.True(t, os.IsNotExist(readErr))
		require.NotContains(t, failures[0], "transcript_path")
		return
	}
	require.NoError(t, readErr)
	require.Equal(t, relPathFor(runID, b099Key, 1, "todo", "anthropic"), failures[0]["transcript_path"])
	require.Contains(t, string(transcript), "private-worker-marker")
	require.True(t, strings.HasSuffix(string(transcript), "---STDOUT---\n"+rawProviderOutput+"\n---STDERR---\n"))
}

func requireB106O8Rejected(t *testing.T, result *RunResult, transitioner *e2eGateTransitioner, notes *fakeNoteWriter, lease *fakeLeaseReleaser, events []map[string]any, output string) {
	t.Helper()
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "transitionless state before result admission")
	require.Zero(t, result.StagesCompleted)
	require.Len(t, result.Stages, 1)
	require.Empty(t, result.Stages[0].OutputSummary)
	require.Empty(t, notes.notes)
	require.False(t, lease.released)
	require.Zero(t, transitioner.legacyCalls)
	require.Zero(t, transitioner.guardedCalls)
	require.Equal(t, "todo", transitioner.status[b099Key])
	require.Empty(t, eventsByMsg(events, "run.stage.complete"))
	require.Empty(t, eventsByMsg(events, "run.stage.transition"))
	failures := eventsByMsg(events, "run.stage.error")
	require.Len(t, failures, 1)
	require.Equal(t, "gate_ingest", failures[0]["phase"])
	require.Equal(t, result.Error, failures[0]["error"])
	require.NotContains(t, output, "private-worker-marker")
	serializedResult, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(serializedResult), "private-worker-marker")
}

func b106O8GateController(t *testing.T, key, workerReply string) (*RunController, *e2eGateTransitioner, *fakeNoteWriter, *fakeLeaseReleaser, string) {
	t.Helper()
	initial := &services.NextStatusInfo{
		CurrentStatus: "todo",
		AvailableTransitions: []services.TransitionInfoWithAction{{
			TransitionInfo: workflow.TransitionInfo{TargetStatus: "in_review"},
		}},
		ResultContract: resultContractGateResultV1,
		OutcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		Outcomes:       map[string]string{"pass": "in_review"},
	}
	postDispatch := &services.NextStatusInfo{CurrentStatus: "completed", IsTerminal: true, ResultContract: resultContractGateResultV1}
	transitioner := &e2eGateTransitioner{
		status:         map[string]string{key: "todo"},
		resultContract: resultContractGateResultV1,
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "in_review"},
		transitionErr:  errAssertLegacyTransitionNotCalled,
		statusReads:    []*services.NextStatusInfo{initial, postDispatch},
	}
	notes := &fakeNoteWriter{}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "completed": true, "in_review": true}},
		transitioner, transitioner, lease, transitioner)
	providerOutput, err := json.Marshal(map[string]any{
		"type": "result", "subtype": "success", "is_error": false, "result": workerReply,
	})
	require.NoError(t, err)
	rawProviderOutput := string(providerOutput)
	deps := RunControllerDeps{
		Transitioner: transitioner,
		ActionSvc:    b106SpawnActionAt("todo"),
		WorkflowSvc:  defaultWorkflowSvc(),
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
		Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{
			cmdFactory: helperCommand(t, "stdout", rawProviderOutput), lookPathFunc: successLookPath,
		}},
	}
	controller, err := NewRunController(deps)
	require.NoError(t, err)
	return controller, transitioner, notes, lease, rawProviderOutput
}

func requireGateEvidence(t *testing.T, notes []fakeNote, key string) {
	t.Helper()
	require.Len(t, notes, 1)
	require.Equal(t, key, notes[0].entityKey)
	require.Contains(t, notes[0].content, "all checks passed")
	var metadata struct {
		RecordKind string          `json:"record_kind"`
		Evidence   json.RawMessage `json:"evidence"`
	}
	require.NoError(t, json.Unmarshal([]byte(notes[0].metadata), &metadata))
	require.Equal(t, "gate_summary", metadata.RecordKind)
	require.JSONEq(t, `[{"kind":"check","pointer":"checks.json","summary":"verified"}]`, string(metadata.Evidence))
}

func TestB106_A4_InvalidWorkerGateFailsClosed(t *testing.T) {
	for _, worker := range []string{
		`{"kind":"final","unknown":true}`,
		`{"kind":"final",`,
		`{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok","private-worker-marker":"secret"}}`,
		`{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok","summary":"private-worker-marker"}}`,
	} {
		t.Run(worker, func(t *testing.T) { b106InvalidGate(t, worker, false) })
	}
}

func b106InvalidGate(t *testing.T, worker string, providerError bool) {
	t.Helper()
	key := "E01-F01-001"
	shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, outcomes: map[string]string{"pass": "in_review"}, transitionErr: errAssertLegacyTransitionNotCalled}
	notes := &fakeNoteWriter{}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(notes, notes, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}}, shared, shared, lease, shared)
	subtype := "success"
	if providerError {
		subtype = "error"
	}
	encoded, err := json.Marshal(map[string]any{"type": "result", "subtype": subtype, "is_error": providerError, "result": worker})
	require.NoError(t, err)
	actions := b106SpawnActionAt("todo")
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: defaultWorkflowSvc(), GateIngest: &GateIngestDeps{Coordinator: coordinator}, Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath}}})
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "b106-invalid-gate", SessionID: "session", EntityType: "task"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.NotContains(t, result.Error, "private-worker-marker")
	require.NotContains(t, result.Error, "secret")
	if strings.Contains(worker, "private-worker-marker") {
		wantClass := "unknown_field"
		wantType := "GateResult v1 payload"
		if strings.Contains(worker, `"summary":"private-worker-marker"`) {
			wantClass = "duplicate"
			wantType = "worker-control envelope"
		}
		require.Equal(t, "invalid "+wantType+" ("+wantClass+")", result.Error)
	}
	if providerError {
		require.Zero(t, result.StagesCompleted)
	} else {
		require.Zero(t, result.StagesCompleted)
		require.Len(t, result.Stages, 1)
		require.Empty(t, result.Stages[0].OutputSummary)
	}
	require.Equal(t, "todo", shared.status[key])
	require.Empty(t, notes.notes)
	require.False(t, lease.released)
}

func TestB106_A2_InvalidProviderGateNeverWrites(t *testing.T) {
	b106InvalidGate(t, "sensitive reply", true)
}

type b106UnconfiguredOutcomeCase struct {
	name     string
	roles    map[string]gateresult.OutcomeRole
	outcomes map[string]string
}

func TestB106_O2_UnconfiguredGateOutcomesDoNotLeak(t *testing.T) {
	for _, tc := range []b106UnconfiguredOutcomeCase{
		{name: "unconfigured role", roles: map[string]gateresult.OutcomeRole{}, outcomes: map[string]string{"pass": "in_review"}},
		{name: "missing target", roles: map[string]gateresult.OutcomeRole{"private-worker-marker": gateresult.RoleSuccess}, outcomes: map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runB106O2UnconfiguredOutcomeCase(t, tc)
		})
	}
}

func runB106O2UnconfiguredOutcomeCase(t *testing.T, tc b106UnconfiguredOutcomeCase) {
	t.Helper()
	key := "E01-F01-001"
	shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: tc.roles, outcomes: tc.outcomes}
	notes := &fakeNoteWriter{}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}}, shared, shared, lease, shared)
	worker := `{"kind":"final","recommended_outcome":"private-worker-marker","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`
	encoded, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": worker})
	require.NoError(t, err)
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic"}, nil
	}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: defaultWorkflowSvc(),
		GateIngest: &GateIngestDeps{Coordinator: coordinator}, Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{
			cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath,
		}},
	})
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "b106-o2-safe", SessionID: "session", EntityType: "task"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Equal(t, "invalid GateResult v1 recommended outcome", result.Error)
	require.NotContains(t, result.Error, "private-worker-marker")
	require.Len(t, result.Stages, 1)
	require.Empty(t, result.Stages[0].OutputSummary)
	require.Empty(t, notes.notes)
	require.Equal(t, "todo", shared.status[key])
	require.False(t, lease.released)
}

func TestB106_O2_CoordinatorWriteErrorsDoNotExposeWorkerIdentity(t *testing.T) {
	const marker = "private-fingerprint-marker"
	shared := &e2eGateTransitioner{
		status:         map[string]string{"E01-F01-001": "todo"},
		resultContract: resultContractGateResultV1,
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "in_review"},
		transitionErr:  errAssertLegacyTransitionNotCalled,
	}
	notes := &b106FailingNoteWriter{failAt: 2}
	lease := &fakeLeaseReleaser{}
	coordinator := gatepersist.NewCoordinator(
		notes, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}},
		shared, shared, lease, shared,
	)
	worker := `{"kind":"final","recommended_outcome":"pass","evidence":[],` +
		`"gate_result":{"schema_version":1,"summary":"checked","findings":[` +
		`{"severity":"low","class_key":"safe-class","class_statement":"checked",` +
		`"fingerprint":"` + marker + `","disposition":"fixed"}]}}`
	encoded, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": worker})
	require.NoError(t, err)
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: shared, ActionSvc: b106SpawnActionAt("todo"), WorkflowSvc: defaultWorkflowSvc(),
		GateIngest: &GateIngestDeps{Coordinator: coordinator},
		Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{
			cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath,
		}},
	})
	require.NoError(t, err)
	logs := captureSlog(t)
	result, err := ctrl.Run(context.Background(), "E01-F01-001", RunOptions{
		ProjectRoot: t.TempDir(), RunID: "b106-write-error", SessionID: "session", EntityType: "task",
	})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Equal(t, "GateResult v1 ingestion failed", result.Error)
	require.NotContains(t, result.Error, marker)
	require.NotContains(t, logs.String(), marker)
	require.Zero(t, result.StagesCompleted)
	require.Empty(t, result.Stages[0].OutputSummary)
	require.Equal(t, 2, notes.calls)
	require.Equal(t, "todo", shared.status["E01-F01-001"])
	require.False(t, lease.released)
}

type b106FailingNoteWriter struct {
	calls  int
	failAt int
}

func (w *b106FailingNoteWriter) AddNoteWithMetadata(context.Context, models.EntityType, string, string, string, string, string) (*models.EntityNote, error) {
	w.calls++
	if w.calls == w.failAt {
		return nil, errors.New("storage write failed")
	}
	return &models.EntityNote{}, nil
}

func TestB106_A4_A6_BugGateTranscript(t *testing.T) {
	key := "B001"
	shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, outcomes: map[string]string{"pass": "in_review"}, transitionErr: errAssertLegacyTransitionNotCalled}
	coordinator := newSharedNoteCoordinator(fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}}, shared, shared, &fakeLeaseReleaser{}, shared)
	reply := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"all checks passed"}}`
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
		if status != "todo" {
			return nil, nil
		}
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic"}, nil
	}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: defaultWorkflowSvc(), GateIngest: &GateIngestDeps{Coordinator: coordinator}, Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", claudeReply(reply)), lookPathFunc: successLookPath}}})
	require.NoError(t, err)
	root := t.TempDir()
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: root, RunID: "b106-bug", SessionID: "session", EntityType: "bug", Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, "no_action", result.Outcome)
	require.Equal(t, "in_review", shared.status[key])
	require.Equal(t, claudeReply(reply), result.Stages[0].OutputSummary)
	content, err := os.ReadFile(filepath.Join(root, relPathFor("b106-bug", key, 1, "todo", "anthropic")))
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(content), "---STDOUT---\n"+claudeReply(reply)+"\n---STDERR---\n"))
}
