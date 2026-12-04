package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/stretchr/testify/require"
)

func TestB106_A3_CascadeChildUsesDecodedReply(t *testing.T) {
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	childTransitions := &b099Transitioner{reads: []b099Read{step}}
	childDeps := b099Deps(childTransitions, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"RECOMMENDED OUTCOME: blocked"}`
	childDeps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	child, err := NewRunController(childDeps)
	require.NoError(t, err)
	parentTransitions := &b099Transitioner{reads: []b099Read{b099Parent}}
	parentDeps := b099Deps(parentTransitions, b099Actions(map[string]string{"in_progress": config.ActionCascade}))
	parentDeps.ChildrenSvc = b099Children(b099OneChild)
	parentDeps.RunChild = func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error) {
		opts.EntityType = entityType
		return child.Run(ctx, key, opts)
	}
	parent, err := NewRunController(parentDeps)
	require.NoError(t, err)
	result, err := parent.Run(context.Background(), b099Key, RunOptions{EntityType: "feature"})
	require.NoError(t, err)
	require.NotEqual(t, "failed", result.Outcome, result.Error)
	require.Equal(t, []string{"blocked"}, childTransitions.targets)
	require.Empty(t, parentTransitions.targets)
}

func TestB106_O9_CascadeDoesNotEchoDecodedOutcomeValue(t *testing.T) {
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	childTransitions := &b099Transitioner{reads: []b099Read{step}}
	childDeps := b099Deps(childTransitions, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"RECOMMENDED OUTCOME: private-worker-marker"}`
	childDeps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	child, err := NewRunController(childDeps)
	require.NoError(t, err)
	parentTransitions := &b099Transitioner{reads: []b099Read{b099Parent}}
	parentDeps := b099Deps(parentTransitions, b099Actions(map[string]string{"in_progress": config.ActionCascade}))
	parentDeps.ChildrenSvc = b099Children(b099OneChild)
	var childResult *RunResult
	parentDeps.RunChild = func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error) {
		opts.EntityType = entityType
		var runErr error
		childResult, runErr = child.Run(ctx, key, opts)
		return childResult, runErr
	}
	parent, err := NewRunController(parentDeps)
	require.NoError(t, err)
	result, err := parent.Run(context.Background(), b099Key, RunOptions{EntityType: "feature"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "unrecognized outcome")
	require.NotContains(t, result.Error, "private-worker-marker")
	require.Empty(t, childTransitions.targets)
	require.NotNil(t, childResult, "cascade result: %s; stages: %+v", result.Error, result.Stages)
	require.Zero(t, childResult.StagesCompleted)
	require.Zero(t, result.StagesCompleted)
	require.NotContains(t, childResult.Error, "private-worker-marker")
	require.Empty(t, childResult.Stages[0].OutputSummary)
}

func TestB106_O2_CascadeDoesNotEchoRejectedGateOutcome(t *testing.T) {
	const childKey = "E01-F01-002"
	childTransitions := &e2eGateTransitioner{
		status:         map[string]string{childKey: "todo"},
		resultContract: "gate_result_v1",
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "in_review"},
	}
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}},
		childTransitions, childTransitions, &fakeLeaseReleaser{}, childTransitions)
	worker := `{"kind":"final","recommended_outcome":"private-worker-marker","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`
	encodedWorker, err := json.Marshal(worker)
	require.NoError(t, err)
	raw := `{"type":"result","subtype":"success","is_error":false,"result":` + string(encodedWorker) + `}`
	childDeps := b099Deps(childTransitions, b106SpawnActionAt("todo"))
	childDeps.GateIngest = &GateIngestDeps{Coordinator: coordinator}
	childDeps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	child, err := NewRunController(childDeps)
	require.NoError(t, err)
	parentTransitions := &b099Transitioner{reads: []b099Read{b099Parent}}
	parentDeps := b099Deps(parentTransitions, b099Actions(map[string]string{"in_progress": config.ActionCascade}))
	parentDeps.ChildrenSvc = b099Children(b099OneChild)
	var childResult *RunResult
	parentDeps.RunChild = func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error) {
		opts.EntityType = entityType
		childResult, err = child.Run(ctx, key, opts)
		return childResult, err
	}
	parent, err := NewRunController(parentDeps)
	require.NoError(t, err)
	result, err := parent.Run(context.Background(), b099Key, RunOptions{EntityType: "feature", ProjectRoot: t.TempDir(), RunID: "b106-cascade", SessionID: "session"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "invalid GateResult v1 recommended outcome")
	require.NotContains(t, result.Error, "private-worker-marker")
	require.NotNil(t, childResult)
	require.NotContains(t, childResult.Error, "private-worker-marker")
	require.Empty(t, childResult.Stages[0].OutputSummary)
	require.Equal(t, "todo", childTransitions.status[childKey])
	require.Empty(t, notes.notes)
}

func TestB106_O8_CascadeDoesNotRestoreTransitionlessGateSummary(t *testing.T) {
	const childKey = "E01-F01-002"
	worker := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"private-worker-marker"}}`
	child, childTransitions, notes, lease, _ := b106O8GateController(t, childKey, worker)
	parentTransitions := &b099Transitioner{reads: []b099Read{b099Parent}}
	parentDeps := b099Deps(parentTransitions, b099Actions(map[string]string{"in_progress": config.ActionCascade}))
	parentDeps.ChildrenSvc = b099Children(b099OneChild)
	var childResult *RunResult
	parentDeps.RunChild = func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error) {
		opts.EntityType = entityType
		var runErr error
		childResult, runErr = child.Run(ctx, key, opts)
		return childResult, runErr
	}
	parent, err := NewRunController(parentDeps)
	require.NoError(t, err)

	root := t.TempDir()
	result, err := parent.Run(context.Background(), b099Key, RunOptions{
		EntityType: "feature", ProjectRoot: root, RunID: "b106-o8-cascade",
		Observability: obsWithTranscripts(0, true),
	})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "transitionless state before result admission")
	require.NotContains(t, result.Error, "private-worker-marker")
	require.Zero(t, result.StagesCompleted)
	require.NotNil(t, childResult)
	require.Equal(t, "failed", childResult.Outcome)
	require.Zero(t, childResult.StagesCompleted)
	require.Len(t, childResult.Stages, 1)
	require.Empty(t, childResult.Stages[0].OutputSummary)
	for _, stage := range result.Stages {
		require.Empty(t, stage.OutputSummary)
	}
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "private-worker-marker")
	require.Empty(t, parentTransitions.targets)
	require.Zero(t, childTransitions.legacyCalls)
	require.Zero(t, childTransitions.guardedCalls)
	require.Equal(t, "todo", childTransitions.status[childKey])
	require.Empty(t, notes.notes)
	require.False(t, lease.released)
}
