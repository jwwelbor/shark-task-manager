package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

func TestB106_A3_ClaudeEnvelopeRoutesWorkerOutcome(t *testing.T) {
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"RECOMMENDED OUTCOME: blocked"}`
	d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}
	result, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task"})
	require.NoError(t, err)
	outcome, specified, err := recommendedOutcome(result.Reply())
	require.NoError(t, err)
	require.True(t, specified)
	require.Equal(t, "blocked", outcome)
}

func TestB106_DispatchResultReplyNilReceiver(t *testing.T) {
	var result *DispatchResult
	require.Empty(t, result.Reply())
}

func TestB106_A2_RejectInvalidProviderEnvelope(t *testing.T) {
	cases := []string{
		`not json`, `{}`, `[]`, `{"type":"result","subtype":"success","is_error":false,"result":"ok"} {}`,
		`{"type":"result","type":"result","subtype":"success","is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":" "}`,
		`{"type":"result","subtype":"error","is_error":true,"result":"secret-marker"}`,
		`{"type":"result","subtype":"error","is_error":false,"result":"secret-marker"}`,
		`{"outcome":"blocked"}`,
		`{"subtype":"success","is_error":false,"result":"ok"}`,
		`{"type":"result","is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"success","result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false}`,
		`{"type":"result","subtype":7,"is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"unknown","is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":""}`,
		`{"type":null,"subtype":"success","is_error":false,"result":"ok"}`,
		`{"type":1,"subtype":"success","is_error":false,"result":"ok"}`,
		`{"type":"other","subtype":"success","is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":null,"is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":null,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":"false","result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":null}`,
		`{"type":"result","subtype":"success","is_error":false,"result":12}`,
		`{"type":"result","subtype":"success","is_error":true,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"ok","result":"other"}`,
		`{"type":"result","subtype":"success","subtype":"success","is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"is_error":false,"result":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"ok"} trailing`,
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}
			result, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task"})
			require.ErrorAs(t, err, new(*InvalidProviderEnvelopeError))
			require.EqualError(t, err, "invalid Claude provider envelope")
			require.Equal(t, raw, result.Stdout)
			require.Nil(t, result.WorkerReply)
		})
	}
}

func TestB106_A3_ControllerRoutesDecodedReply(t *testing.T) {
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"RECOMMENDED OUTCOME: blocked"}`
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	b099Run(t, deps, RunOptions{EntityType: "task"}, b099Want{outcome: "no_action", final: "blocked", completed: 1, stages: 1, targets: []string{"blocked"}})
}

func TestB106_A6_InvalidEnvelopeDoesNotLeakStreams(t *testing.T) {
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("in_progress")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "both", "stdout-secret", "stderr-secret"), lookPathFunc: successLookPath}}
	buf := captureSlog(t)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", Observability: obsEnabled(0)})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Zero(t, result.StagesCompleted)
	require.Empty(t, transitioner.targets)
	require.NotContains(t, buf.String(), "stdout-secret")
	require.NotContains(t, buf.String(), "stderr-secret")
	require.Equal(t, "invalid Claude provider envelope", result.Error)
}

func TestB106_A1_TransportMatrix(t *testing.T) {
	reply := "Hello, 世界\n{\"outcome\":\"blocked\"}"
	rawBytes, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": reply, "total_cost_usd": 1, "modelUsage": map[string]any{"tokens": 1}})
	require.NoError(t, err)
	for _, entity := range []string{"bug", "task", "feature", "epic", "change", "tech_debt", "question"} {
		t.Run(entity, func(t *testing.T) {
			raw := string(rawBytes)
			d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}
			input := DispatchInput{EntityType: entity, ResultContract: "legacy", Model: "model"}
			command, err := d.BuildCommand(input)
			require.NoError(t, err)
			result, err := d.Dispatch(context.Background(), input)
			require.NoError(t, err)
			require.Equal(t, raw, result.Stdout)
			require.Equal(t, reply, result.Reply())
			require.Equal(t, command, result.Command)
			require.True(t, containsConsecutive(buildClaudeArgs(input), "--output-format", "json"))
		})
	}
	d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", reply), lookPathFunc: successLookPath}
	gateInput := DispatchInput{EntityType: "bug", ResultContract: resultContractGateResultV1}
	command, err := d.BuildCommand(gateInput)
	require.NoError(t, err)
	args := buildClaudeArgs(gateInput)
	require.True(t, containsConsecutive(args, "--output-format", "text"))
	require.Contains(t, command, "--output-format text")
	result, err := d.Dispatch(context.Background(), gateInput)
	require.NoError(t, err)
	require.Nil(t, result.WorkerReply)
	require.Equal(t, reply, result.Reply())
}

func TestB106_O6_ClaudeTransportSelector(t *testing.T) {
	for _, tc := range []struct {
		name, entity, contract, want string
	}{
		{name: "bug legacy", entity: "bug", contract: "legacy", want: "json"},
		{name: "bug structured gate", entity: "bug", contract: resultContractGateResultV1, want: "text"},
		{name: "task gate contract", entity: "task", contract: resultContractGateResultV1, want: "json"},
		{name: "question legacy", entity: "question", contract: "legacy", want: "json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := DispatchInput{EntityType: tc.entity, ResultContract: tc.contract}
			require.Equal(t, tc.want, claudeOutputFormat(input))
			require.True(t, containsConsecutive(buildClaudeArgs(input), "--output-format", tc.want))
		})
	}
}

func TestB106_A6_FailureTranscriptIsolation(t *testing.T) {
	for _, capture := range []bool{false, true} {
		t.Run(fmt.Sprint(capture), func(t *testing.T) { b106FailureTranscript(t, capture) })
	}
}

func b106FailureTranscript(t *testing.T, capture bool) {
	t.Helper()
	root := t.TempDir()
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("in_progress")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "both", "stdout-secret", "stderr-secret"), lookPathFunc: successLookPath}}
	buf := captureSlog(t)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", ProjectRoot: root, RunID: "b106-test", Observability: obsWithTranscripts(0, capture)})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.Zero(t, result.StagesCompleted)
	require.Empty(t, transitioner.targets)
	require.NotContains(t, buf.String(), "stdout-secret")
	require.NotContains(t, buf.String(), "stderr-secret")
	require.Equal(t, "invalid Claude provider envelope", result.Error)
	events := parseEvents(t, buf)
	require.Empty(t, eventsByMsg(events, "run.stage.complete"))
	require.Empty(t, eventsByMsg(events, "run.stage.transition"))
	failures := eventsByMsg(events, "run.stage.error")
	require.Len(t, failures, 1)
	requireAttrs(t, failures[0], map[string]any{
		"phase": "dispatch", "error": result.Error, "stdout_tail": "", "stderr": "", "exit_code": 0,
	}, "rejected Claude envelope")
	path := filepath.Join(root, relPathFor("b106-test", b099Key, 1, "in_progress", "anthropic"))
	content, err := os.ReadFile(path)
	if !capture {
		require.True(t, os.IsNotExist(err))
		require.NotContains(t, failures[0], "transcript_path")
		return
	}
	require.NoError(t, err)
	require.Equal(t, relPathFor("b106-test", b099Key, 1, "in_progress", "anthropic"), failures[0]["transcript_path"])
	require.True(t, strings.HasSuffix(string(content), "---STDOUT---\nstdout-secret\n---STDERR---\nstderr-secret"))
}

func TestB106_A6_SuccessTranscriptAndSummaryAreRaw(t *testing.T) {
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"Worker reply: \"hold\"\nRECOMMENDED OUTCOME: blocked","total_cost_usd":0.12,"modelUsage":{"x":1}}` + "\n"
	root := t.TempDir()
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", ProjectRoot: root, RunID: "b106-success", Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, raw, result.Stages[0].OutputSummary)
	path := filepath.Join(root, relPathFor("b106-success", b099Key, 1, "in_progress", "anthropic"))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(content), "---STDOUT---\n"+raw+"\n---STDERR---\n"), "%q", content)
}

func TestB106_A2_InvalidUTF8EnvelopeRejected(t *testing.T) {
	d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "invalid_utf8_envelope"), lookPathFunc: successLookPath}
	result, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task"})
	require.ErrorAs(t, err, new(*InvalidProviderEnvelopeError))
	require.Contains(t, result.Stdout, string([]byte{0xff}))
	require.Nil(t, result.WorkerReply)
}

func TestB106_A6_WrappedInvalidEnvelopeErrorIsGeneric(t *testing.T) {
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("in_progress")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: "secret-stdout", Stderr: "secret-stderr"}, fmt.Errorf("secret-context: %w", &InvalidProviderEnvelopeError{}))
	buf := captureSlog(t)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", Observability: obsEnabled(0)})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	require.NotContains(t, buf.String(), "secret-")
	require.NotContains(t, result.Error, "secret-")
}
