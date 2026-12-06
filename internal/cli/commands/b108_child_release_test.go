package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

type b108ChildRunFunc func(context.Context, string, runner.RunOptions) (*runner.RunResult, error)

func (f b108ChildRunFunc) Run(ctx context.Context, key string, opts runner.RunOptions) (*runner.RunResult, error) {
	return f(ctx, key, opts)
}

type b108ReleaseRecorder struct {
	mockRunClaimService
	releaseErr        error
	releaseContextErr error
}

func (r *b108ReleaseRecorder) Release(ctx context.Context, entityType, entityKey, sessionID, outcome string, force bool) (bool, error) {
	r.releaseContextErr = ctx.Err()
	_, _ = r.mockRunClaimService.Release(ctx, entityType, entityKey, sessionID, outcome, force)
	return r.releaseErr == nil, r.releaseErr
}

func TestB108R13_03ChildControllerPreservesReleasePrecedence(t *testing.T) {
	dispatchErr := errors.New("controller sentinel")
	releaseErr := errors.New("release sentinel")
	outstanding := &runner.RunResult{Outcome: "paused", Outstanding: &runner.OutstandingTransition{EntityKey: "T-E01-F01-001", RunID: "recover-this"}}
	emptyOutcome := &runner.RunResult{}
	for _, tc := range []struct {
		name                        string
		result, wantResult          *runner.RunResult
		runErr, releaseErr, wantErr error
		outcome                     string
	}{
		{name: "successful release keeps result", result: outstanding, wantResult: outstanding, outcome: "paused"},
		{name: "successful release keeps controller error", runErr: dispatchErr, wantErr: dispatchErr, outcome: "failed"},
		{name: "release error keeps supplied result", result: outstanding, wantResult: outstanding, releaseErr: releaseErr, wantErr: releaseErr, outcome: "paused"},
		{name: "release error wins over controller error", result: outstanding, wantResult: outstanding, runErr: dispatchErr, releaseErr: releaseErr, wantErr: releaseErr, outcome: "paused"},
		{name: "release error with nil result", runErr: dispatchErr, releaseErr: releaseErr, wantErr: releaseErr, outcome: "failed"},
		{name: "empty result outcome releases as failed", result: emptyOutcome, wantResult: emptyOutcome, outcome: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertB108ChildRelease(t, tc.result, tc.wantResult, tc.runErr, tc.releaseErr, tc.wantErr, tc.outcome)
		})
	}
}

func assertB108ChildRelease(t *testing.T, result, want *runner.RunResult, runErr, releaseErr, wantErr error, outcome string) {
	t.Helper()
	const childKey = "T-E01-F01-001"
	leaseContext, cancel := context.WithCancel(context.Background())
	defer cancel()
	claim := &b108ReleaseRecorder{releaseErr: releaseErr}
	lease := &activeRunLease{
		svc: claim, entityType: "task", entityKey: childKey, sessionID: "child-session", ctx: leaseContext,
	}
	calls := 0
	callback := b108ChildRunFunc(func(ctx context.Context, key string, opts runner.RunOptions) (*runner.RunResult, error) {
		calls++
		require.Same(t, leaseContext, ctx)
		require.Equal(t, childKey, key)
		require.Equal(t, "task", opts.EntityType)
		require.Equal(t, "child-session", opts.SessionID)
		require.Empty(t, claim.releases, "release must follow executing the child")
		return result, runErr
	})
	actual, err := runChildController(context.Background(), callback, lease, "task", childKey, runner.RunOptions{EntityType: "feature", SessionID: "parent-session"})
	require.Equal(t, 1, calls)
	require.True(t, actual == want, "preserve the result pointer supplied by the controller")
	require.ErrorIs(t, err, wantErr)
	if releaseErr != nil {
		require.ErrorContains(t, err, "release cascade child claim for task "+childKey)
	}
	require.NoError(t, claim.releaseContextErr)
	require.Equal(t, []runReleaseCall{{entityType: "task", entityKey: childKey, sessionID: "child-session", outcome: outcome}}, claim.releases)
}
