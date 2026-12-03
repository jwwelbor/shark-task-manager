package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

const b108TopLevelSession = "top-level-session"

type b108BoundRefusal struct {
	recordingCreator
	binding checkout.Binding
}

func (c *b108BoundRefusal) RemoveBoundWorktree(_ context.Context, _, path string, binding checkout.Binding) error {
	c.removed = append(c.removed, path)
	c.binding = binding
	return c.removeErr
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
