package integration_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

const b110PhaseRoutes = `version: "1.0"
require_rejection_reason: true
start: launch
steps:
  launch:
    phase: qa
    action: spawn_agent
    agent: developer
    provider: anthropic
    prompt: "Implement the change."
    outcomes: {pass: other, fail: other}
  early:
    phase: development
    action: pause
    outcomes: {pass: review, fail: review}
  late:
    phase: approval
    action: pause
    outcomes: {pass: review, fail: review}
  review:
    phase: review
    action: pause
    parking: true
  other:
    phase: done
    action: archive
    terminal: true
`

type b110SourceCase struct {
	name, reply, refreshed, actual, outcome, reason string
	guard, directionError                           bool
	wantError                                       string
}

func TestB110_RunLoop_UsesRefreshedRouteAndActualSource(t *testing.T) {
	cases := []b110SourceCase{
		{name: "backward_after_forward_snapshot", reply: failReply, refreshed: "early", actual: "late", outcome: "fail", reason: failReason},
		{name: "forward_after_backward_snapshot", reply: failReply, refreshed: "late", actual: "early", outcome: "fail"},
		{name: "forward_pass", reply: passReply, refreshed: "late", actual: "early", outcome: "pass"},
		{name: "guard_rejects_stale_dispatch_source", reply: failReply, refreshed: "early", actual: "late", outcome: "fail",
			guard: true, wantError: "transition to review failed: " + services.ErrAdvanceGuardStaleFromStatus.Error()},
		{name: "already_at_target_with_stale_guard_metadata", reply: failReply, refreshed: "early", actual: "review", outcome: "fail", guard: true},
		{name: "direction_error", reply: failReply, refreshed: "early", actual: "late", outcome: "fail", directionError: true,
			wantError: "transition to review failed: could not determine transition direction: status not found in metadata: from=late (found=false), to=review (found=true)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { tc.run(t) })
	}
}

func (tc b110SourceCase) run(t *testing.T) {
	t.Helper()
	env := NewZeroConfigEnv(t)
	t.Cleanup(env.Cleanup)
	require.NoError(t, os.WriteFile(env.ConfigPath, []byte(fmt.Sprintf(`{"advance_guard":{"enabled":%t}}`, tc.guard)), 0600))
	b110Workflow(t, env, "task", b110PhaseRoutes)
	env.SeedTask(context.Background(), "IT-E01", "IT-E01-F01", b110TaskKey, "Movement test", "launch")
	b110CLI(t, env)
	require.Equal(t, "qa", cli.GetEntityService().GetWorkflowService().ForLevel("task").GetWorkflow().StatusMetadata["launch"].Phase)
	if tc.directionError {
		// Keep the valid route and remove only the metadata needed to classify direction.
		delete(env.WorkflowSvc.ForLevel("task").GetWorkflow().StatusMetadata, tc.actual)
	}
	tr := &b110Transitioner{EntityTransitioner: cli.GetTaskService()}
	tr.beforeMove = func() { b110MoveSource(t, env, tc.actual) }
	disp := &b110Dispatcher{t: t, replies: []string{tc.reply}, beforeReply: func(int) { b110MoveSource(t, env, tc.refreshed) }}
	result := b110Run(t, context.Background(), env, tr, disp, "source-session")
	require.Equal(t, 1, disp.launches)
	require.Len(t, tr.attempts, 1)
	b110Observe(t, "source.transition-target", "review", tr.attempts[0].to)
	b110Observe(t, "source.dispatch-metadata", services.TransitionOptions{
		SessionID: "source-session", FromStatus: "launch", Outcome: tc.outcome,
		GuardAdvance: true, SynthesizeBackwardReason: tc.outcome,
	}, tr.attempts[0].opts)
	tc.assertResult(t, env, result, tr.attempts[0].err)
}

func (tc b110SourceCase) assertResult(t *testing.T, env *Env, result *runner.RunResult, moveErr error) {
	t.Helper()
	if tc.wantError != "" {
		if tc.guard {
			require.ErrorIs(t, moveErr, services.ErrAdvanceGuardStaleFromStatus)
		}
		b110Observe(t, "source.failure", b110Stop{"failed", "launch", tc.wantError}, b110Stopped(result))
		b110TaskStatus(t, env, tc.actual)
	} else {
		require.NoError(t, moveErr)
		b110Observe(t, "source.success", b110Stop{"paused", "review", ""}, b110Stopped(result))
		b110TaskStatus(t, env, "review")
	}
	var want []b110Move
	if tc.wantError == "" && tc.actual != "review" {
		want = []b110Move{{tc.actual, "review", tc.reason}}
	}
	b110TaskHistory(t, env, "source.history", want)
	b110Observe(t, "source.no-notes-or-ledger", [2]int{}, [2]int{
		b110Count(t, env, "entity_notes"), b110Count(t, env, "advance_guard_consumptions"),
	})
}

func b110MoveSource(t *testing.T, env *Env, status string) {
	t.Helper()
	// Model a side-channel move without inserting a competing history row.
	res, err := env.DB.Exec("UPDATE tasks SET status=? WHERE key=?", status, b110TaskKey)
	require.NoError(t, err)
	n, err := res.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

func TestB110_RunLoop_DryRunHasNoDispatchOrTransition(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true})
	tr := &b110Transitioner{EntityTransitioner: svc}
	disp := &b110Dispatcher{t: t}
	ctrl := newB110Controller(t, env, tr, disp, "task")
	result, err := ctrl.Run(context.Background(), b110TaskKey, runner.RunOptions{EntityType: "task", DryRun: true})
	require.NoError(t, err)
	b110Observe(t, "dry-run.result", b110Stop{"completed", "completed", ""}, b110Stopped(result))
	b110Observe(t, "dry-run.calls", [2]int{}, [2]int{disp.launches, len(tr.attempts)})
	b110TaskStatus(t, env, "development")
	b110TaskHistory(t, env, "dry-run.history", nil)
}

func TestB110_RunLoop_DefaultHoldHasNoDurableNotes(t *testing.T) {
	for name, reply := range map[string]string{"missing": "Work paused.", "decorated": "**RECOMMENDED OUTCOME: fail**"} {
		t.Run(name, func(t *testing.T) {
			env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true, creator: true})
			tr := &b110Transitioner{EntityTransitioner: svc}
			disp := &b110Dispatcher{t: t, replies: []string{reply}}
			result := b110Run(t, context.Background(), env, tr, disp, "hold-session")
			b110Observe(t, "hold.state", b110Stop{"paused", "blocked", ""}, b110Stopped(result))
			require.Len(t, tr.attempts, 1)
			b110Observe(t, "hold.metadata", b110Attempt{"blocked", services.TransitionOptions{
				Outcome: "blocked", SessionID: "hold-session", FromStatus: "development", GuardAdvance: true,
			}, nil}, tr.attempts[0])
			b110TaskHistory(t, env, "hold.history", []b110Move{{"development", "blocked", ""}})
			b110Observe(t, "hold.no-durable-note", 0, b110Count(t, env, "entity_notes"))
		})
	}
}
