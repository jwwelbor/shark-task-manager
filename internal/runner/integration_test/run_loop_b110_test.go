package integration_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

const (
	b110TaskKey = "IT-E01-F01-001"
	failReply   = "RECOMMENDED OUTCOME: fail"
	passReply   = "RECOMMENDED OUTCOME: pass"
	failReason  = "release outcome: fail"
)

type b110Dispatcher struct {
	t           *testing.T
	replies     []string
	launches    int
	beforeReply func(int)
}

func (s *b110Dispatcher) Name() string                                      { return "scripted" }
func (s *b110Dispatcher) BuildCommand(runner.DispatchInput) (string, error) { return "scripted", nil }
func (s *b110Dispatcher) Dispatch(_ context.Context, _ runner.DispatchInput) (*runner.DispatchResult, error) {
	s.t.Helper()
	require.Less(s.t, s.launches, len(s.replies), "unplanned worker launch")
	reply := s.replies[s.launches]
	s.launches++
	if s.beforeReply != nil {
		s.beforeReply(s.launches)
	}
	return &runner.DispatchResult{ExitCode: 0, Stdout: reply}, nil
}

type b110Attempt struct {
	to   string
	opts services.TransitionOptions
	err  error
}

type b110Transitioner struct {
	runner.EntityTransitioner
	attempts   []b110Attempt
	afterRead  func(*services.NextStatusInfo)
	beforeMove func()
}

func (tr *b110Transitioner) TransitionStatus(ctx context.Context, key, to string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	if tr.beforeMove != nil {
		tr.beforeMove()
	}
	result, err := tr.EntityTransitioner.TransitionStatus(ctx, key, to, opts)
	tr.attempts = append(tr.attempts, b110Attempt{to, opts, err})
	return result, err
}

func (tr *b110Transitioner) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	info, err := tr.EntityTransitioner.GetNextStatus(ctx, key)
	if err == nil && tr.afterRead != nil {
		tr.afterRead(info)
	}
	return info, err
}

func newB110Controller(t *testing.T, env *Env, tr runner.EntityTransitioner, disp *b110Dispatcher, level string) *runner.RunController {
	t.Helper()
	env.Dispatchers["anthropic"] = disp
	env.Dispatchers["claude"] = disp
	actions := env.NewActionService()
	actions = actions.ForEntity(level)
	ctrl, err := runner.NewRunController(runner.RunControllerDeps{
		Transitioner: tr, Placeholders: &noopPlaceholders{}, ActionSvc: actions,
		WorkflowSvc: env.WorkflowSvc, Router: services.NewRouteService(nil, nil, nil),
		Dispatchers: env.Dispatchers,
	})
	require.NoError(t, err)
	return ctrl
}

func b110Run(t *testing.T, ctx context.Context, env *Env, tr runner.EntityTransitioner, disp *b110Dispatcher, session string) *runner.RunResult {
	t.Helper()
	ctrl := newB110Controller(t, env, tr, disp, "task")
	result, err := ctrl.Run(ctx, b110TaskKey, runner.RunOptions{EntityType: "task", SessionID: session})
	require.NoError(t, err, "Run returns stage failures in RunResult")
	return result
}

// b110Checkout makes the fixture directory a repository, which a run needs to
// judge whether a rework cycle made progress (B092). The database and config
// are excluded, as in a real project.
func b110Checkout(t *testing.T, env *Env) {
	t.Helper()
	b110Git(t, env, "init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(env.Dir, ".git", "info", "exclude"), []byte("*\n"), 0o600))
	b110Progress(t, env)
}

// b110Progress records new work in the fixture repository.
func b110Progress(t *testing.T, env *Env) {
	t.Helper()
	b110Git(t, env, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "work")
}

func b110Git(t *testing.T, env *Env, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", env.Dir}, args...)...).CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
}

func TestB110_RunLoop_FailThenPass(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true})
	b110Checkout(t, env)
	disp := &b110Dispatcher{t: t, replies: []string{failReply, passReply}}
	tr := &b110Transitioner{EntityTransitioner: svc}
	result := b110Run(t, context.Background(), env, tr, disp, "")
	b110Observe(t, "continuation.terminal", b110Stop{"completed", "completed", ""}, b110Stopped(result))
	b110Observe(t, "continuation.launches", 2, disp.launches)
	b110TaskHistory(t, env, "continuation.history", []b110Move{
		{"development", "draft", failReason}, {"draft", "development", ""}, {"development", "completed", ""},
	})
	b110Observe(t, "task.production-notes", 0, b110Count(t, env, "entity_notes"))
	b110Observe(t, "task.production-ledger", 0, b110Count(t, env, "advance_guard_consumptions"))
	b110TaskStatus(t, env, "completed")
}

func TestB110_RunLoop_FinalJSONOutcomeMatchesBareLine(t *testing.T) {
	for name, reply := range map[string]string{
		"bare": failReply, "json_only": `{"outcome":"fail"}`, "prose_then_json": "Work notes.\n{\"outcome\":\"fail\"}",
	} {
		t.Run(name, func(t *testing.T) {
			env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true})
			b110Checkout(t, env)
			tr := &b110Transitioner{EntityTransitioner: svc}
			disp := &b110Dispatcher{t: t, replies: []string{reply, passReply}}
			result := b110Run(t, context.Background(), env, tr, disp, "json-session")
			require.Equal(t, b110Stop{"completed", "completed", ""}, b110Stopped(result))
			require.Len(t, tr.attempts, 3)
			want := services.TransitionOptions{Outcome: "fail", SessionID: "json-session", FromStatus: "development",
				GuardAdvance: true, SynthesizeBackwardReason: "fail"}
			b110Observe(t, "parser.metadata", b110Attempt{"draft", want, nil}, tr.attempts[0])
			b110TaskHistory(t, env, "parser.history", []b110Move{
				{"development", "draft", failReason}, {"draft", "development", ""}, {"development", "completed", ""},
			})
		})
	}
}

// A repeated fail continues while each rework cycle changes the candidate.
func TestB110_RunLoop_RepeatedFailContinuesUntilCancelled(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true})
	b110Checkout(t, env)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	disp := &b110Dispatcher{t: t, replies: []string{failReply, failReply}}
	disp.beforeReply = func(int) { b110Progress(t, env) }
	tr := &b110Transitioner{EntityTransitioner: svc}
	tr.afterRead = func(info *services.NextStatusInfo) {
		// At this refresh both automatic returns to development have committed.
		// Run checks cancellation before entering the next dispatch.
		if len(tr.attempts) == 4 && info.CurrentStatus == "development" {
			cancel()
		}
	}
	result := b110Run(t, ctx, env, tr, disp, "")
	b110Observe(t, "continuation.cancel", b110Stop{"failed", "development", context.Canceled.Error()}, b110Stopped(result))
	b110Observe(t, "continuation.cancel-launches", 2, disp.launches)
	b110TaskHistory(t, env, "continuation.cancel-history", []b110Move{
		{"development", "draft", failReason}, {"draft", "development", ""},
		{"development", "draft", failReason}, {"draft", "development", ""},
	})
	b110TaskStatus(t, env, "development")
}

func TestB110_RunLoop_GuardedReplay(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true, creator: true, guard: true})
	b110Checkout(t, env)
	claim, err := cli.GetClaimService().Claim(context.Background(), services.ClaimInput{
		EntityType: "task", EntityKey: b110TaskKey, ClaimedBy: "b110-test", SessionID: "sess-b110-replay",
	})
	require.NoError(t, err)
	session := claim.SessionID
	disp := &b110Dispatcher{t: t, replies: []string{failReply, failReply}}
	tr := &b110Transitioner{EntityTransitioner: svc}
	disp.beforeReply = func(launch int) {
		if launch == 2 {
			t.Run("pre", func(t *testing.T) { b110AssertReplayWrites(t, env, session) })
		}
	}
	result := b110Run(t, context.Background(), env, tr, disp, session)
	require.Len(t, tr.attempts, 3)
	require.ErrorIs(t, tr.attempts[2].err, services.ErrAdvanceGuardRepeatRejected)
	b110Observe(t, "continuation.replay-attempt", tr.attempts[0].opts, tr.attempts[2].opts)
	b110Observe(t, "continuation.replay-stop", b110Stop{"failed", "development",
		fmt.Sprintf("transition to draft failed: %v", services.ErrAdvanceGuardRepeatRejected)}, b110Stopped(result))
	b110Observe(t, "continuation.replay-launches", 2, disp.launches)
	t.Run("post", func(t *testing.T) { b110AssertReplayWrites(t, env, session) })
}

func b110AssertReplayWrites(t *testing.T, env *Env, session string) {
	t.Helper()
	b110TaskStatus(t, env, "development")
	b110TaskHistory(t, env, "continuation.replay-history", []b110Move{
		{"development", "draft", failReason}, {"draft", "development", ""},
	})
	b110TaskNote(t, env, failReason)
	rows, err := env.DB.Query(`SELECT g.session_id, g.from_status, g.outcome
		FROM advance_guard_consumptions g JOIN tasks t ON g.entity_id=t.id
		WHERE g.entity_type='task' AND t.key=? ORDER BY g.id`, b110TaskKey)
	require.NoError(t, err)
	defer rows.Close()
	var tuples [][3]string
	for rows.Next() {
		var tuple [3]string
		require.NoError(t, rows.Scan(&tuple[0], &tuple[1], &tuple[2]))
		tuples = append(tuples, tuple)
	}
	require.NoError(t, rows.Err())
	b110Observe(t, "continuation.replay-ledger", [][3]string{
		{session, "development", "fail"}, {session, "draft", "pass"},
	}, tuples)
}

type b110Stop struct{ outcome, status, err string }

func b110Stopped(result *runner.RunResult) b110Stop {
	return b110Stop{result.Outcome, result.FinalStatus, result.Error}
}

func b110Observe(t *testing.T, clause string, want, got any) {
	t.Helper()
	require.Equal(t, want, got, clause)
	t.Logf("B110_WITNESS %s", clause)
}
