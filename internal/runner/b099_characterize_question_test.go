package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

// P8: every Question response handoff failure fails the run without a generic
// transition.
func TestB099_P8_QuestionResponseHandoffFailures(t *testing.T) {
	const reply = `QUESTION_RESPONSE_JSON: {"summary": "answer", "evidence_pointer": "docs/a.md"}`
	persists := QuestionResponsePersisterFunc(func(context.Context, QuestionResponseHandoff) error { return nil })
	rejects := QuestionResponsePersisterFunc(func(context.Context, QuestionResponseHandoff) error { return errB099 })
	open := b099Status("open", "answered")
	for _, tc := range []struct {
		name, errText, stdout, responder string
		persister                        QuestionResponsePersister
		reads                            []b099Read
	}{
		{name: "no persister", errText: "persister is not configured", stdout: reply, responder: "alice", reads: []b099Read{open}},
		{name: "bad reply", errText: "did not emit QUESTION_RESPONSE_JSON", stdout: "done", responder: "alice", persister: persists, reads: []b099Read{open}},
		{name: "no responder", errText: "requires a routed responder", stdout: reply, persister: persists, reads: []b099Read{open}},
		{name: "persist", errText: "persist Question response", stdout: reply, responder: "alice", persister: rejects, reads: []b099Read{open}},
		{name: "refresh", errText: "refresh Question after response", stdout: reply, responder: "alice", persister: persists, reads: []b099Read{open, {err: errB099}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transitioner := &b099Transitioner{reads: tc.reads}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"open": config.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(&DispatchResult{ExitCode: 0, Stdout: tc.stdout}, nil)
			deps.QuestionResponses = tc.persister
			deps.Placeholders = &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
				return map[string]string{"current_responder": tc.responder}, nil
			}}
			b099Run(t, deps, RunOptions{EntityType: "question", SessionID: "sess-1"}, b099Want{
				outcome: "failed", final: "open", phase: "question_response_handoff", errText: tc.errText, stages: 1,
			})
		})
	}
}
