package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB106_A3_ShippedTaskHoldsMissingAndDecorated(t *testing.T) {
	for _, shipped := range b099ShippedSteps(t) {
		if shipped.level != "task" || shipped.status != "development" {
			continue
		}
		for _, reply := range []string{"explanation without a verdict", "**RECOMMENDED OUTCOME: pass**"} {
			t.Run(reply, func(t *testing.T) { b106ShippedHold(t, shipped, reply) })
		}
		return
	}
	t.Fatal("shipped task development step absent")
}

func b106ShippedHold(t *testing.T, shipped b099Shipped, reply string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": reply})
	require.NoError(t, err)
	read := b099Status(shipped.status)
	read.info.EntityKey = b099Key
	read.info.Outcomes = shipped.service.GetOutcomes(shipped.status)
	for _, transition := range shipped.service.GetTransitionInfo(shipped.status) {
		read.info.AvailableTransitions = append(read.info.AvailableTransitions, services.TransitionInfoWithAction{TransitionInfo: transition})
	}
	transitioner := &b099Transitioner{reads: []b099Read{read, read, b099Status("b099_stop")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{shipped.status: config.ActionSpawnAgent}))
	deps.WorkflowSvc = shipped.service
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(raw)), lookPathFunc: successLookPath}}
	buf := captureSlog(t)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", Observability: obsEnabled(0)})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, []string{shipped.step.Outcomes["blocked"]}, transitioner.targets)
	require.Equal(t, "blocked", transitioner.options[0].Outcome)
	require.Empty(t, transitioner.options[0].Reason)
	require.NotContains(t, transitioner.targets, shipped.step.Outcomes["pass"])
	require.Contains(t, buf.String(), "worker reply has no outcome line; holding the entity")
}

func TestB106_A3_LegacyWorkerReplies(t *testing.T) {
	cases := []struct {
		reply, target, errText string
	}{
		{`{"outcome":"blocked"}`, "blocked", ""},
		{"RECOMMENDED OUTCOME: blocked", "blocked", ""},
		{`{"outcome":""}`, "", "empty outcome"},
		{`{"outcome":"unknown"}`, "", "unrecognized outcome"},
		{`{"outcome":12}`, "", "invalid outcome reply"},
		{`{"outcome":`, "", "invalid outcome reply"},
		{"RECOMMENDED OUTCOME: pass\nRECOMMENDED OUTCOME: blocked", "", "conflicting outcome lines: first pass, second blocked"},
		{"RECOMMENDED OUTCOME: blocked\nRECOMMENDED OUTCOME: PaSs", "", "conflicting outcome lines: first blocked, second pass"},
		{"RECOMMENDED OUTCOME: pass\nRECOMMENDED OUTCOME: private-marker", "", "conflicting outcome lines: first pass, second unrecognized outcome"},
		{"RECOMMENDED OUTCOME: private-marker\nRECOMMENDED OUTCOME: pass", "", "conflicting outcome lines: first unrecognized outcome, second pass"},
		{"RECOMMENDED OUTCOME: private-first\nRECOMMENDED OUTCOME: private-second", "", "conflicting outcome lines: first unrecognized outcome, second unrecognized outcome"},
		{"RECOMMENDED OUTCOME:\nRECOMMENDED OUTCOME: pass", "", "conflicting outcome lines: first empty outcome, second pass"},
	}
	for _, tc := range cases {
		t.Run(tc.reply, func(t *testing.T) { b106LegacyReply(t, "task", tc.reply, tc.target, tc.errText) })
	}
}

func TestB106_O9_DecodedOutcomeTranscriptOptIn(t *testing.T) {
	for _, capture := range []bool{false, true} {
		t.Run(fmt.Sprint(capture), func(t *testing.T) {
			reply := "RECOMMENDED OUTCOME: private-worker-marker"
			encoded, err := json.Marshal(map[string]any{
				"type": "result", "subtype": "success", "is_error": false, "result": reply,
			})
			require.NoError(t, err)
			step := b099Status("in_progress", "completed", "blocked")
			step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
			transitioner := &b099Transitioner{reads: []b099Read{step}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
			deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath}}
			buf := captureSlog(t)
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			root := t.TempDir()
			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{
				EntityType: "task", ProjectRoot: root, RunID: "b106-outcome",
				Observability: obsWithTranscripts(0, capture),
			})
			require.NoError(t, err)
			require.Equal(t, "unrecognized outcome", result.Error)
			require.Empty(t, result.Stages[0].OutputSummary)
			require.NotContains(t, buf.String(), "private-worker-marker")
			path := filepath.Join(root, relPathFor("b106-outcome", b099Key, 1, "in_progress", "anthropic"))
			content, readErr := os.ReadFile(path)
			if capture {
				require.NoError(t, readErr)
				require.Contains(t, string(content), string(encoded))
				require.Contains(t, string(content), reply)
			} else {
				require.True(t, os.IsNotExist(readErr))
			}
		})
	}
}

func TestB106_O9_ConflictDiagnosticsUsePinnedOutcomeVocabulary(t *testing.T) {
	encoded, err := json.Marshal(map[string]any{
		"type": "result", "subtype": "success", "is_error": false,
		"result": "RECOMMENDED OUTCOME: pass\nRECOMMENDED OUTCOME: future-only-marker",
	})
	require.NoError(t, err)
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	refreshed := b099Status("in_progress", "completed", "blocked")
	refreshed.info.Outcomes = map[string]string{"blocked": "blocked", "future-only-marker": "completed"}
	transitioner := &b099Transitioner{reads: []b099Read{step, refreshed}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(encoded)), lookPathFunc: successLookPath}}
	result := b099Run(t, deps, RunOptions{EntityType: "task"}, b099Want{
		outcome: "failed", final: "in_progress", errText: "conflicting outcome lines: first pass, second unrecognized outcome",
		phase: "outcome", completed: 0, stages: 1,
	})
	require.NotContains(t, result.Error, "future-only-marker")
	require.Empty(t, result.Stages[0].OutputSummary)
}

func b106LegacyReply(t *testing.T, entity, reply, target, errText string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": reply})
	require.NoError(t, err)
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", string(raw)), lookPathFunc: successLookPath}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: entity})
	require.NoError(t, err)
	if errText != "" {
		require.Equal(t, "failed", result.Outcome)
		require.Zero(t, result.StagesCompleted)
		require.Equal(t, errText, result.Error)
		require.Empty(t, result.Stages[0].OutputSummary)
		require.Empty(t, transitioner.targets)
		return
	}
	require.Empty(t, result.Error)
	require.Equal(t, []string{target}, transitioner.targets)
}

func TestB106_A3_BugLegacyReply(t *testing.T) {
	b106LegacyReply(t, "bug", "RECOMMENDED OUTCOME: blocked", "blocked", "")
}

func TestB106_A3_LegacyEmptyMapKeepsFallback(t *testing.T) {
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"no verdict"}`
	step := b099Status("in_progress", "completed")
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task"})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, []string{"completed"}, transitioner.targets)
}

func TestB106_A1_CodexReplyReachesControllerUnchanged(t *testing.T) {
	raw := `{"outcome":"blocked"}`
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &CodexDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task"})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, []string{"blocked"}, transitioner.targets)
	require.Equal(t, raw, result.Stages[0].OutputSummary)
}
