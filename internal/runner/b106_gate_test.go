package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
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
	err := errors.New(`gatepersist: kickback entity_key "private-entity-marker" has target_status "private-status-marker"`)
	got := safeGateDispatchError(err)
	require.Equal(t, "invalid GateResult v1 kickback directive", got)
	require.NotContains(t, got, "private-entity-marker")
	require.NotContains(t, got, "private-status-marker")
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
	for name, reply := range map[string]string{
		"valid":   `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`,
		"invalid": `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":`,
	} {
		t.Run(name, func(t *testing.T) {
			initial := b099Status("todo", "review")
			initial.info.ResultContract = resultContractGateResultV1
			transitioner := &b099Transitioner{reads: []b099Read{initial, b099Status("completed")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"todo": config.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(&DispatchResult{ExitCode: 0, Stdout: reply}, nil)
			buf := captureSlog(t)
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", Observability: obsEnabled(0)})
			require.NoError(t, err)
			require.Equal(t, "failed", result.Outcome)
			require.Contains(t, result.Error, "transitionless state before result admission")
			require.Zero(t, result.StagesCompleted)
			require.Len(t, result.Stages, 1)
			require.Empty(t, result.Stages[0].OutputSummary)
			require.Empty(t, transitioner.targets)
			events := parseEvents(t, buf)
			require.Empty(t, eventsByMsg(events, "run.stage.complete"))
			require.Empty(t, eventsByMsg(events, "run.stage.transition"))
			require.Len(t, eventsByMsg(events, "run.stage.error"), 1)
		})
	}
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
	coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}}, shared, shared, lease, shared)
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

func TestB106_O2_UnconfiguredGateOutcomesDoNotLeak(t *testing.T) {
	for _, tc := range []struct {
		name     string
		roles    map[string]gateresult.OutcomeRole
		outcomes map[string]string
	}{
		{name: "unconfigured role", roles: map[string]gateresult.OutcomeRole{}, outcomes: map[string]string{"pass": "in_review"}},
		{name: "missing target", roles: map[string]gateresult.OutcomeRole{"private-worker-marker": gateresult.RoleSuccess}, outcomes: map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "E01-F01-001"
			shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: tc.roles, outcomes: tc.outcomes}
			notes := &fakeNoteWriter{}
			lease := &fakeLeaseReleaser{}
			coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{},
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
		})
	}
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

func TestB106_A4_A6_BugGateTextTranscript(t *testing.T) {
	key := "B001"
	shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, outcomes: map[string]string{"pass": "in_review"}, transitionErr: errAssertLegacyTransitionNotCalled}
	coordinator := gatepersist.NewCoordinator(&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}}, shared, shared, &fakeLeaseReleaser{}, shared)
	reply := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"all checks passed"}}`
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
		if status != "todo" {
			return nil, nil
		}
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic"}, nil
	}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: defaultWorkflowSvc(), GateIngest: &GateIngestDeps{Coordinator: coordinator}, Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", reply), lookPathFunc: successLookPath}}})
	require.NoError(t, err)
	root := t.TempDir()
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: root, RunID: "b106-bug-text", SessionID: "session", EntityType: "bug", Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, "no_action", result.Outcome)
	require.Equal(t, "in_review", shared.status[key])
	require.Equal(t, reply, result.Stages[0].OutputSummary)
	content, err := os.ReadFile(filepath.Join(root, relPathFor("b106-bug-text", key, 1, "todo", "anthropic")))
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(content), "---STDOUT---\n"+reply+"\n---STDERR---\n"))
}
