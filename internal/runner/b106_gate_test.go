package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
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

	actionSvc := &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
		},
	}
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
	require.Equal(t, "completed", result.Outcome, result.Error)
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
	for _, worker := range []string{`{"kind":"final","unknown":true}`, `{"kind":"final",`} {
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
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic"}, nil
	}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: defaultWorkflowSvc(), GateIngest: &GateIngestDeps{Coordinator: coordinator}, Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath}}})
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "b106-invalid-gate", SessionID: "session", EntityType: "task"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	if providerError {
		require.Zero(t, result.StagesCompleted)
	}
	require.Equal(t, "todo", shared.status[key])
	require.Empty(t, notes.notes)
	require.False(t, lease.released)
}

func TestB106_A2_InvalidProviderGateNeverWrites(t *testing.T) {
	b106InvalidGate(t, "sensitive reply", true)
}

func TestB106_A4_A6_BugGateTextTranscript(t *testing.T) {
	key := "B001"
	shared := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, outcomes: map[string]string{"pass": "in_review"}, transitionErr: errAssertLegacyTransitionNotCalled}
	coordinator := gatepersist.NewCoordinator(&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}}, shared, shared, &fakeLeaseReleaser{}, shared)
	reply := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"all checks passed"}}`
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic"}, nil
	}}
	ctrl, err := NewRunController(RunControllerDeps{Transitioner: shared, ActionSvc: actions, WorkflowSvc: defaultWorkflowSvc(), GateIngest: &GateIngestDeps{Coordinator: coordinator}, Dispatchers: map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", reply), lookPathFunc: successLookPath}}})
	require.NoError(t, err)
	root := t.TempDir()
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: root, RunID: "b106-bug-text", SessionID: "session", EntityType: "bug", Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, "in_review", shared.status[key])
	require.Equal(t, reply, result.Stages[0].OutputSummary)
	content, err := os.ReadFile(filepath.Join(root, relPathFor("b106-bug-text", key, 1, "todo", "anthropic")))
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(content), "---STDOUT---\n"+reply+"\n---STDERR---\n"))
}
