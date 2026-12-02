package runner

import (
	"context"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB106_A5_QuestionControllerDecodedReply(t *testing.T) {
	state := "open"
	var persisted []QuestionResponseHandoff
	transitionCalls := 0
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return &services.NextStatusInfo{
				CurrentStatus: state,
				AvailableTransitions: []services.TransitionInfoWithAction{{
					TransitionInfo: workflow.TransitionInfo{TargetStatus: "answering"},
				}},
			}, nil
		},
		TransitionStatusFunc: func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
			transitionCalls++
			return &services.TransitionResult{ToStatus: "answering"}, nil
		},
	}
	actionSvc := &MockActionService{
		GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "responder"}, nil
		},
	}
	persister := QuestionResponsePersisterFunc(func(_ context.Context, handoff QuestionResponseHandoff) error {
		persisted = append(persisted, handoff)
		state = "answering" // Alice's committed response makes bob eligible after release.
		return nil
	})
	controller, err := NewRunController(RunControllerDeps{
		Transitioner: transitioner,
		Placeholders: &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
			return map[string]string{"current_responder": "alice"}, nil
		}},
		ActionSvc:         actionSvc,
		WorkflowSvc:       defaultWorkflowSvc(),
		Dispatchers:       map[string]AgentDispatcher{"": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", `{"type":"result","subtype":"success","is_error":false,"result":"QUESTION_RESPONSE_JSON: {\"summary\":\"approved\",\"evidence_pointer\":\"docs/spec.md\"}"}`), lookPathFunc: successLookPath}},
		QuestionResponses: persister,
	})
	require.NoError(t, err)
	result, err := controller.Run(context.Background(), "Q001", RunOptions{EntityType: "question", SessionID: "session-alice"})
	require.NoError(t, err)
	require.Equal(t, "completed", result.Outcome, result.Error)
	require.Equal(t, "answering", result.FinalStatus)
	require.Len(t, persisted, 1)
	require.Equal(t, QuestionResponseHandoff{Key: "Q001", SessionID: "session-alice", Responder: "alice", Summary: "approved", EvidencePointer: "docs/spec.md"}, persisted[0])
	require.Zero(t, transitionCalls)
	require.Empty(t, result.Stages[0].OutputSummary)
}

func TestB106_A5_InvalidRepliesNeverPersist(t *testing.T) {
	cases := []string{
		`{"type":"result","subtype":"error","is_error":true,"result":"secret"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"no marker"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"QUESTION_RESPONSE_JSON: bad"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"QUESTION_RESPONSE_JSON: {\"summary\":\"one\",\"evidence_pointer\":\"x\"}\nQUESTION_RESPONSE_JSON: {\"summary\":\"two\",\"evidence_pointer\":\"y\"}"}`,
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) { b106InvalidQuestion(t, raw) })
	}
}

func b106InvalidQuestion(t *testing.T, raw string) {
	t.Helper()
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("open", "answering")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"open": config.ActionSpawnAgent}))
	deps.Placeholders = &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
		return map[string]string{"current_responder": "alice"}, nil
	}}
	writes := 0
	deps.QuestionResponses = QuestionResponsePersisterFunc(func(context.Context, QuestionResponseHandoff) error { writes++; return nil })
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), "Q001", RunOptions{EntityType: "question", SessionID: "session-alice"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Zero(t, writes)
	require.Empty(t, transitioner.targets)
	for _, stage := range result.Stages {
		require.Empty(t, stage.OutputSummary)
	}
}
