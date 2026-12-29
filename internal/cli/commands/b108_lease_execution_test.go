package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	testutil "github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

const (
	b108LeaseChild   = "T-E01-F01-001"
	b108LeaseSibling = "T-E01-F01-002"
	b108LeaseFeature = "E01-F01"
)

const b108LeaseCascadeWorkflow = `version: "1.0"
start: active
steps:
  active:
    phase: execution
    action: cascade
    outcomes: {pass: completed}
  completed:
    phase: done
    action: archive
    terminal: true
`

type b108ExecutingClaimRecorder struct {
	mockRunClaimService
	mu            sync.Mutex
	claimErrorKey string
	claimError    error
	onClaim       func(services.ClaimInput)
	onRelease     func(string)
	lostKey       string
	entered       <-chan struct{}
	renewed       []runHeartbeatCall
	releaseErrs   []error
}

func (r *b108ExecutingClaimRecorder) TTL() time.Duration { return 3 * time.Millisecond }

func (r *b108ExecutingClaimRecorder) Claim(_ context.Context, in services.ClaimInput) (*models.EntityClaim, error) {
	if r.onClaim != nil {
		r.onClaim(in)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.claims = append(r.claims, in)
	if in.EntityKey == r.claimErrorKey {
		return nil, r.claimError
	}
	return &models.EntityClaim{EntityType: in.EntityType, EntityKey: in.EntityKey, SessionID: "session-" + in.EntityKey}, nil
}

func (r *b108ExecutingClaimRecorder) Heartbeat(ctx context.Context, entityType, key, session string, _ *float64, note string) error {
	if key == r.lostKey {
		select {
		case <-r.entered:
		case <-ctx.Done():
			return nil
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.renewed = append(r.renewed, runHeartbeatCall{entityType, key, session, note})
	if key == r.lostKey {
		return errors.New("B108 renewal failed after dispatch")
	}
	return nil
}

func (r *b108ExecutingClaimRecorder) Release(ctx context.Context, entityType, key, session, outcome string, force bool) (bool, error) {
	if r.onRelease != nil {
		r.onRelease(outcome)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.releaseErrs = append(r.releaseErrs, ctx.Err())
	return r.mockRunClaimService.Release(ctx, entityType, key, session, outcome, force)
}

type b108LeaseWorker struct {
	dispatch func(context.Context, runner.DispatchInput) (*runner.DispatchResult, error)
}

func (w b108LeaseWorker) Name() string { return "recording" }

func (w b108LeaseWorker) Preflight(runner.DispatchInput) error { return nil }

func (w b108LeaseWorker) BuildCommand(runner.DispatchInput) (string, error) {
	return "recording-worker", nil
}

func (w b108LeaseWorker) Dispatch(ctx context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
	return w.dispatch(ctx, input)
}

func TestB108R14_02LeaseFailureCancelsTheExecutingController(t *testing.T) {
	for _, caller := range []struct{ typ, key string }{{"task", b108LeaseChild}, {"feature", b108LeaseFeature}} {
		t.Run(caller.typ, func(t *testing.T) {
			testB108ExecutingLeaseLoss(t, caller.typ, caller.key)
		})
	}
}

func testB108ExecutingLeaseLoss(t *testing.T, callerType, callerKey string) {
	t.Helper()
	root := setupB108RunCommandFixture(t, false)
	entered := make(chan struct{})
	claims := &b108ExecutingClaimRecorder{lostKey: b108LeaseChild, entered: entered}
	withRunClaimSvcOverride(t, claims)
	incoming := context.Background()
	s := prepareB108NativeRun(t, root, callerType, callerKey, incoming)
	var executions []string
	var dispatchErr, parentErr error
	worker := b108LeaseWorker{dispatch: func(ctx context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
		executions = append(executions, input.EntityKey)
		if len(executions) == 1 {
			close(entered)
		}
		timeout := time.NewTimer(time.Second)
		defer timeout.Stop()
		select {
		case <-ctx.Done():
			dispatchErr = ctx.Err()
		case <-timeout.C:
			dispatchErr = errors.New("controller kept the live incoming context")
		}
		if callerType == "feature" {
			parentErr = s.lease.ctx.Err()
		}
		return nil, dispatchErr
	}}
	s.wiring.dispatchers[""], s.wiring.dispatchers["claude"], s.wiring.dispatchers["anthropic"] = worker, worker, worker
	runB108PreparedCommand(t, s, incoming)

	require.Equal(t, []string{b108LeaseChild}, executions)
	require.ErrorIs(t, dispatchErr, context.Canceled)
	require.NoError(t, incoming.Err())
	require.NoError(t, parentErr)
	require.Equal(t, "failed", s.result.Outcome)
	assertB108LostClaim(t, claims, callerType)
	info, err := buildTransitioner(incoming, "task")
	require.NoError(t, err)
	next, err := info.GetNextStatus(incoming, b108LeaseChild)
	require.NoError(t, err)
	require.Equal(t, "development", next.CurrentStatus)
}

func assertB108LostClaim(t *testing.T, claims *b108ExecutingClaimRecorder, callerType string) {
	t.Helper()
	require.Contains(t, claims.renewed, runHeartbeatCall{"task", b108LeaseChild, "session-" + b108LeaseChild, "shark run active"})
	want := []runReleaseCall{{entityType: "task", entityKey: b108LeaseChild, sessionID: "session-" + b108LeaseChild, outcome: "failed"}}
	if callerType == "feature" {
		want = append(want, runReleaseCall{entityType: "feature", entityKey: b108LeaseFeature, sessionID: "session-" + b108LeaseFeature, outcome: "failed"})
	}
	require.Equal(t, want, claims.releases)
	for _, err := range claims.releaseErrs {
		require.NoError(t, err, "release uses a live cleanup context")
	}
}

func TestB108R14_03RealCascadeDistinguishesContentionFromClaimFailure(t *testing.T) {
	for _, busy := range []bool{true, false} {
		t.Run(fmt.Sprintf("busy=%t", busy), func(t *testing.T) {
			verifyB108CascadeClaimResult(t, busy)
		})
	}
}

func verifyB108CascadeClaimResult(t *testing.T, busy bool) {
	t.Helper()
	root := setupB108RunCommandFixture(t, true)
	cause := errors.New("claim storage failed")
	if busy {
		cause = claimrepo.ErrAlreadyClaimed
	}
	claims := &b108ExecutingClaimRecorder{claimErrorKey: b108LeaseChild, claimError: fmt.Errorf("fixture claim: %w", cause)}
	withRunClaimSvcOverride(t, claims)
	ctx := context.Background()
	s := prepareB108NativeRun(t, root, "feature", b108LeaseFeature, ctx)
	var dispatched []string
	worker := b108LeaseWorker{dispatch: func(_ context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
		dispatched = append(dispatched, input.EntityKey)
		return &runner.DispatchResult{Stdout: "RECOMMENDED OUTCOME: pass\n"}, nil
	}}
	s.wiring.dispatchers[""], s.wiring.dispatchers["claude"], s.wiring.dispatchers["anthropic"] = worker, worker, worker
	probe, err := s.runChild(s.lease.ctx, "task", b108LeaseChild, runner.RunOptions{EntityType: "task", WorkingDir: root})
	if busy {
		require.NoError(t, err)
		require.Equal(t, &runner.RunResult{EntityKey: b108LeaseChild, Outcome: "paused", Error: "cascade child task " + b108LeaseChild + " is already claimed"}, probe)
	} else {
		require.Nil(t, probe)
		require.ErrorIs(t, err, cause)
		require.ErrorContains(t, err, "claim cascade child task "+b108LeaseChild)
	}
	require.Empty(t, dispatched)
	require.Empty(t, claims.releases)
	runB108PreparedCommand(t, s, ctx)
	if busy {
		require.Equal(t, []string{b108LeaseSibling}, dispatched)
		require.Contains(t, claims.releases, runReleaseCall{entityType: "task", entityKey: b108LeaseSibling, sessionID: "session-" + b108LeaseSibling, outcome: "completed"})
	} else {
		require.Empty(t, dispatched)
		require.Equal(t, "failed", s.result.Outcome)
		require.Contains(t, s.result.Error, "claim storage failed")
	}
	for _, release := range claims.releases {
		require.NotEqual(t, b108LeaseChild, release.entityKey, "claim failure does not release the busy or failed child's lease")
	}
}

func prepareB108NativeRun(t *testing.T, root, entityType, key string, ctx context.Context) *runInvocation {
	t.Helper()
	s := &runInvocation{args: []string{key}, runID: generateRunID(), entityType: entityType, key: key}
	require.NoError(t, s.begin())
	require.Equal(t, root, s.project)
	// Stop the recorder and release the lease even if a probe fails.
	t.Cleanup(func() {
		if s.rec != nil {
			s.teardown(ctx, io.Discard)
		}
	})
	paused, err := s.prepare(ctx)
	require.NoError(t, err)
	require.False(t, paused)
	return s
}

func runB108PreparedCommand(t *testing.T, s *runInvocation, ctx context.Context) {
	t.Helper()
	_, _, err := b108CaptureRun(t, func() error {
		return s.launch(ctx)
	})
	require.NoError(t, err)
	s.teardown(ctx, io.Discard)
	s.rec = nil
}

func setupB108RunCommandFixture(t *testing.T, sibling bool) string {
	t.Helper()
	fakeBin := t.TempDir()
	if runtime.GOOS == "windows" {
		require.NoError(t, os.WriteFile(filepath.Join(fakeBin, "claude.exe"), nil, 0o600))
	} else {
		require.NoError(t, os.WriteFile(filepath.Join(fakeBin, "claude"), []byte("#!/bin/sh\nexit 97\n"), 0o700))
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dbPath := filepath.Join(root, "fixture.db")
	fixture := testutil.WriteWorkflowIndexFixture(t)
	oldConfig := *cli.GlobalConfig
	oldInterval := runHeartbeatMinimumInterval
	t.Cleanup(func() {
		cli.ResetServices()
		cli.ResetWorkflowService()
		cli.ResetDB()
		resetB036RootState(t)
		config.ClearWorkflowCache()
		resetB036TemplateState()
		*cli.GlobalConfig = oldConfig
		runHeartbeatMinimumInterval = oldInterval
	})
	writeB036Config(t, root, fixture)
	setupB036Project(t, root, dbPath, fixture)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.BundleRoot, "workflow/feature.yaml"), []byte(b108LeaseCascadeWorkflow), 0644))
	runB036CLI(t, root, dbPath, "status", "set", b108LeaseFeature, "active", "--force", "--reason=lease fixture")
	if sibling {
		runB036CLI(t, root, dbPath, "task", "create", "E01", "F01", "Unblocked sibling")
		runB036CLI(t, root, dbPath, "status", "set", b108LeaseSibling, "development", "--force", "--reason=lease fixture")
	}
	t.Chdir(root)
	cli.ResetServices()
	cli.ResetWorkflowService()
	cli.ResetDB()
	config.ClearWorkflowCache()
	resetB036TemplateState()
	cli.GlobalConfig.DBPath = dbPath
	cli.GlobalConfig.ConfigFile = filepath.Join(root, ".sharkconfig.json")
	cli.GlobalConfig.JSON = true
	templates.SetConfiguredTemplateDir(fixture.ExpectedPromptsDir)
	templates.SetConfiguredSharkDataPath(fixture.BundleRoot)
	runHeartbeatMinimumInterval = 5 * time.Millisecond
	return root
}
