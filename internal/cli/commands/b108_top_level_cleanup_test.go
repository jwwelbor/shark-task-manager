package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

const b108TopLevelSession = "top-level-session"

type b108BoundRefusal struct {
	recordingCreator
	binding  checkout.Binding
	onRemove func()
}

type b108CompiledBoundRefusal struct {
	*runner.GitWorktreeCreator
	path     string
	binding  checkout.Binding
	failOnce bool
	onRemove func()
}

func (c *b108CompiledBoundRefusal) CreateOwnedWorktree(ctx context.Context, project, path, branch string) (checkout.Binding, error) {
	binding, err := c.GitWorktreeCreator.CreateOwnedWorktree(ctx, project, path, branch)
	if err == nil {
		c.path, c.binding = path, binding
	}
	return binding, err
}

func (c *b108CompiledBoundRefusal) RemoveBoundWorktree(ctx context.Context, project, path string, binding checkout.Binding) error {
	if c.onRemove != nil {
		c.onRemove()
	}
	if c.failOnce {
		c.failOnce = false
		return errors.New("bound removal refused")
	}
	return c.GitWorktreeCreator.RemoveBoundWorktree(ctx, project, path, binding)
}

func (c *b108BoundRefusal) RemoveBoundWorktree(_ context.Context, _, path string, binding checkout.Binding) error {
	if c.onRemove != nil {
		c.onRemove()
	}
	c.removed = append(c.removed, path)
	c.binding = binding
	return c.removeErr
}

type b108CleanupLiveness struct {
	order    *[]string
	finished bool
}

func (l *b108CleanupLiveness) Start()                     {}
func (l *b108CleanupLiveness) Observe(runner.RunProgress) {}
func (l *b108CleanupLiveness) Stop()                      { *l.order = append(*l.order, "stop") }
func (l *b108CleanupLiveness) Finish(*runner.RunResult) {
	*l.order = append(*l.order, "finish")
	l.finished = true
}

type b108CleanupClaimRecorder struct {
	b108ReleaseRecorder
	order *[]string
}

func (r *b108CleanupClaimRecorder) Release(ctx context.Context, entityType, entityKey, sessionID, outcome string, force bool) (bool, error) {
	*r.order = append(*r.order, "release")
	return r.b108ReleaseRecorder.Release(ctx, entityType, entityKey, sessionID, outcome, force)
}

type b108WarningAttempt struct {
	text string
	err  error
}

type b108RejectingWarning struct {
	attempts []b108WarningAttempt
	err      error
}

func (w *b108RejectingWarning) Write(p []byte) (int, error) {
	w.attempts = append(w.attempts, b108WarningAttempt{text: string(p), err: w.err})
	return 0, w.err
}

func TestB108ACT4BoundRemovalWarningRejectionPreservesRunResult(t *testing.T) {
	ctx := context.Background()
	project := t.TempDir()
	worker := bindWorktree(t, project, "b108-bound-refusal")
	binding, err := checkout.Bind(ctx, worker)
	require.NoError(t, err)
	refusal := &b108BoundRefusal{recordingCreator: recordingCreator{removeErr: errors.New("bound removal refused")}}
	owned := &runCheckout{creator: refusal, path: binding.Root, entityType: "task", binding: binding}
	require.NoError(t, owned.publishOwner(ctx, project))

	sentinel := errors.New("bound cleanup warning writer refused")
	warning := &b108RejectingWarning{err: sentinel}
	result := &runner.RunResult{EntityKey: b108LeaseChild, Outcome: "completed", FinalStatus: "completed"}
	s := &runInvocation{project: project, key: result.EntityKey, result: result, checkout: owned}
	oldJSON := cli.GlobalConfig.JSON
	t.Cleanup(func() { cli.GlobalConfig.JSON = oldJSON })
	cli.GlobalConfig.JSON = true
	out, stderr, err := b108CaptureRun(t, func() error {
		defer s.teardown(ctx, warning)
		return outputRunResult(result)
	})
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Len(t, warning.attempts, 1)
	require.Equal(t, "warning: keeping checkout "+binding.Root+": bound removal refused\n", warning.attempts[0].text)
	require.ErrorIs(t, warning.attempts[0].err, sentinel)
	require.Equal(t, []string{binding.Root}, refusal.removed)
	require.Equal(t, binding, refusal.binding)
	require.Same(t, result, s.result)
	var decoded runner.RunResult
	require.NoError(t, json.Unmarshal([]byte(out), &decoded))
	require.Equal(t, *result, decoded)
}

func TestB108BoundCleanupRunsBeforeFinishAndRelease(t *testing.T) {
	ctx := context.Background()
	project := t.TempDir()
	worker := bindWorktree(t, project, "b108-cleanup-order")
	binding, err := checkout.Bind(ctx, worker)
	require.NoError(t, err)
	var order []string
	probe := &b108CleanupLiveness{order: &order}
	claim := &b108CleanupClaimRecorder{order: &order}
	refusal := &b108BoundRefusal{recordingCreator: recordingCreator{removeErr: errors.New("bound removal refused")}}
	owned := &runCheckout{creator: refusal, path: binding.Root, entityType: "task", binding: binding}
	require.NoError(t, owned.publishOwner(ctx, project))
	refusal.onRemove = func() {
		order = append(order, "cleanup")
		require.False(t, probe.finished, "bound removal must be observed before liveness Finish")
		require.Empty(t, claim.releases, "bound removal must be observed while the claim is active")
	}
	s := &runInvocation{project: project, key: b108LeaseChild, result: &runner.RunResult{EntityKey: b108LeaseChild, Outcome: "completed"},
		checkout: owned, rec: probe, lease: &activeRunLease{svc: claim, entityType: "task", entityKey: b108LeaseChild, sessionID: b108TopLevelSession}}
	s.teardown(ctx, io.Discard)
	require.Equal(t, []string{"cleanup", "stop", "finish", "release"}, order)
	require.Equal(t, []runReleaseCall{{entityType: "task", entityKey: b108LeaseChild, sessionID: b108TopLevelSession, outcome: "completed"}}, claim.releases)
	var problems []string
	if !b108CleanupOrderValid(order) {
		problems = append(problems, "cleanup boundary did not precede recorder completion and claim release")
	}
	mutated := []string{"stop", "finish", "release", "cleanup"}
	if b108CleanupOrderValid(mutated) {
		problems = append(problems, "cleanup-after-Finish-and-Release counterfactual escaped")
	}
	require.Empty(t, problems)
}

func TestB108CompiledWorktreeCleanupObservesLiveLeaseAndRecorder(t *testing.T) {
	requireB108POSIXRecordingDispatcher(t)
	root := setupB108RunCommandFixture(t, false)
	initializeB108GitProject(t, root)
	recordB108LivenessWorker(t, "pass")
	probe := observeB108Recorder(t)
	creator := &b108CompiledBoundRefusal{GitWorktreeCreator: runner.NewGitWorktreeCreator(), failOnce: true}
	var runID string
	t.Cleanup(func() {
		if runID != "" {
			_ = reapCreatedCheckout(context.Background(), runner.NewGitWorktreeCreator(), root, runID)
		}
	})
	oldCreator := newRunWorktreeCreator
	newRunWorktreeCreator = func() ownedRunWorktreeCreator { return creator }
	t.Cleanup(func() { newRunWorktreeCreator = oldCreator })
	var order []string
	claims := &b108ExecutingClaimRecorder{
		onClaim: func(in services.ClaimInput) {
			if in.EntityKey == b108LeaseChild {
				order = append(order, "claim")
			}
		},
		onRelease: func(string) { order = append(order, "release") },
	}
	withRunClaimSvcOverride(t, claims)
	creator.onRemove = func() {
		order = append(order, "cleanup")
		require.True(t, probe.started, "the recorder must have started")
		require.False(t, probe.finished, "cleanup must precede recorder Finish")
		require.Empty(t, claims.releases, "the lease must still be active at bound removal")
	}
	probe.onStop = func() { order = append(order, "stop") }
	probe.onFinish = func() { order = append(order, "finish") }
	defer isolateRootTestObservability(t)()
	cli.RootCmd.SetArgs([]string{"run", b108LeaseChild, "--worktree", "--json", "--db", filepath.Join(root, "fixture.db"),
		"--config", filepath.Join(root, ".sharkconfig.json")})
	stdout, stderr, err := b108CaptureRun(t, cli.RootCmd.Execute)
	require.NoError(t, err, "stderr: %s", stderr)
	runID = probe.runID
	assertB108CompiledCleanupResult(t, stdout, stderr, creator, root, runID, order)
}

func initializeB108GitProject(t *testing.T, root string) {
	t.Helper()
	hooks := filepath.Join(t.TempDir(), "hooks")
	require.NoError(t, os.Mkdir(hooks, 0700))
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.name", "B108 test"}, {"config", "user.email", "b108@example.invalid"}, {"add", "-f", ".sharkconfig.json"}, {"commit", "-m", "fixture"}} {
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + hooks}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

func assertB108CompiledCleanupResult(t *testing.T, stdout, stderr string, creator *b108CompiledBoundRefusal, root, runID string, order []string) {
	t.Helper()
	wantWarning := "warning: keeping checkout " + creator.path + ": bound removal refused\n"
	require.Equal(t, 1, strings.Count(stderr, wantWarning), "compiled cleanup must emit the exact warning once on stderr")
	require.NotContains(t, stdout, "warning: keeping checkout", "cleanup diagnostics must not leak to JSON stdout")
	var result runner.RunResult
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	require.Equal(t, "completed", result.Outcome)
	require.NotEmpty(t, runID)
	require.NoError(t, reapCreatedCheckout(context.Background(), runner.NewGitWorktreeCreator(), root, runID))
	require.Equal(t, []string{"claim", "cleanup", "stop", "finish", "release"}, order)
	require.False(t, b108CleanupOrderValid([]string{"stop", "finish", "release", "cleanup"}),
		"cleanup-after-Finish-and-Release counterfactual must fail the boundary assertion")
}

func b108CleanupOrderValid(order []string) bool {
	if len(order) != 4 {
		return false
	}
	return order[0] == "cleanup" && order[1] == "stop" && order[2] == "finish" && order[3] == "release"
}

func TestB108TopLevelReleaseWarningPreservesPrimaryOutcome(t *testing.T) {
	primaryErr := errors.New("primary command failed")
	for _, tc := range []struct {
		name    string
		result  *runner.RunResult
		err     error
		outcome string
	}{
		{"success", &runner.RunResult{EntityKey: b108LeaseChild, Outcome: "completed"}, nil, "completed"},
		{"primary error", nil, primaryErr, "failed"},
		{"empty result outcome", &runner.RunResult{EntityKey: b108LeaseChild}, nil, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("writable stderr", func(t *testing.T) {
				checkB108ReleaseWarning(t, tc.result, tc.err, tc.outcome, false)
			})
			t.Run("rejecting stderr", func(t *testing.T) {
				checkB108ReleaseWarning(t, tc.result, tc.err, tc.outcome, true)
			})
		})
	}
}

func checkB108ReleaseWarning(t *testing.T, result *runner.RunResult, primaryErr error, outcome string, rejecting bool) {
	t.Helper()
	claim := &b108ReleaseRecorder{releaseErr: errors.New("lease store unavailable")}
	s := &runInvocation{key: b108LeaseChild, result: result, lease: &activeRunLease{
		svc: claim, entityType: "task", entityKey: b108LeaseChild, sessionID: b108TopLevelSession,
	}}
	out, stderr, err := b108CaptureRun(t, func() error {
		warn := os.Stderr
		if rejecting {
			warn = rejectingFile(t)
		}
		defer s.teardown(context.Background(), warn)
		return primaryErr
	})
	require.ErrorIs(t, err, primaryErr)
	require.True(t, result == s.result, "teardown must preserve the primary result")
	require.Empty(t, out)
	if rejecting {
		require.Empty(t, stderr)
	} else {
		require.Equal(t, "warning: failed to release run claim for "+b108LeaseChild+": lease store unavailable\n", stderr)
	}
	require.Equal(t, []runReleaseCall{{entityType: "task", entityKey: b108LeaseChild, sessionID: b108TopLevelSession, outcome: outcome}}, claim.releases)
	require.NoError(t, claim.releaseContextErr)
}

func TestB108TopLevelTeardownWithNoLeaseSkipsRelease(t *testing.T) {
	claim := &b108ReleaseRecorder{releaseErr: errors.New("lease store unavailable")}
	withRunClaimSvcOverride(t, claim)
	s := &runInvocation{key: b108LeaseChild}
	var stderr bytes.Buffer
	s.teardown(context.Background(), &stderr)
	require.Empty(t, claim.releases)
	require.Empty(t, stderr.String())
}
