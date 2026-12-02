package runner

import (
	"context"
	"encoding/json"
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
		reply, target string
		fails         bool
	}{
		{`{"outcome":"blocked"}`, "blocked", false},
		{"RECOMMENDED OUTCOME: blocked", "blocked", false},
		{`{"outcome":""}`, "", true},
		{`{"outcome":"unknown"}`, "", true},
		{`{"outcome":`, "", true},
		{"RECOMMENDED OUTCOME: pass\nRECOMMENDED OUTCOME: blocked", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.reply, func(t *testing.T) { b106LegacyReply(t, "task", tc.reply, tc.target, tc.fails) })
	}
}

func b106LegacyReply(t *testing.T, entity, reply, target string, fails bool) {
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
	if fails {
		require.Equal(t, "failed", result.Outcome)
		require.Empty(t, transitioner.targets)
		return
	}
	require.Empty(t, result.Error)
	require.Equal(t, []string{target}, transitioner.targets)
}

func TestB106_A3_BugLegacyReply(t *testing.T) {
	b106LegacyReply(t, "bug", "RECOMMENDED OUTCOME: blocked", "blocked", false)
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
