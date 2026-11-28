package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A16: task next-status with its service replaced by a fake.

func b091RunTaskNext(t *testing.T, jsonMode bool, svc *b091Service, flags map[string]string) (string, error) {
	t.Helper()
	original := newTaskNextStatusService
	t.Cleanup(func() { newTaskNextStatusService = original })
	newTaskNextStatusService = func() taskNextStatusService { return svc }
	b091Flags(t, taskNextStatusCmd, flags)
	taskNextStatusCmd.SetContext(context.Background())
	return b091Output(t, jsonMode, func() error { return runTaskNextStatus(taskNextStatusCmd, []string{"e01-f01-001"}) })
}

func TestB091TaskNext_P38_ReadError(t *testing.T) {
	cause := errors.New("boom")
	svc := &b091Service{infoErr: cause}
	_, err := b091RunTaskNext(t, false, svc, nil)
	require.ErrorIs(t, err, cause)
	assert.EqualError(t, err, "failed to get task status: boom")
	assert.Empty(t, svc.calls)
}

func TestB091TaskNext_P38_TerminalMessageNeedsNoTransitions(t *testing.T) {
	info := b091Info(b091TaskKey, "omega")
	info.IsTerminal = true
	svc := &b091Service{info: info}
	out, err := b091RunTaskNext(t, false, svc, nil)
	require.NoError(t, err)
	assert.Contains(t, out, "Task is in terminal status 'omega' - no transitions available")
	assert.Empty(t, svc.calls)

	listed := b091Info(b091TaskKey, "omega", "bravo")
	listed.IsTerminal = true
	moving := &b091Service{info: listed}
	_, err = b091RunTaskNext(t, false, moving, nil)
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "bravo"}}, moving.calls)
}

func TestB091TaskNext_P40_StatusFlag(t *testing.T) {
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "Bravo")}
	_, err := b091RunTaskNext(t, false, svc, map[string]string{"status": "BRAVO"})
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "Bravo"}}, svc.calls)

	rejected := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo")}
	out, err := b091RunTaskNext(t, false, rejected, map[string]string{"status": "delta"})
	require.EqualError(t, err, "invalid transition")
	assert.Contains(t, out, "  - bravo")
	assert.Empty(t, rejected.calls)

	forced := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo")}
	_, err = b091RunTaskNext(t, false, forced, map[string]string{"status": "delta", "force": "true"})
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "delta", Opts: services.TransitionOptions{Force: true}}}, forced.calls)
}

// b091DocProject makes the working directory a project holding notes.md.
func b091DocProject(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte("{}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.md"), []byte("why"), 0o600))
	t.Chdir(dir)
}

func TestB091TaskNext_P41_Options(t *testing.T) {
	b091DocProject(t)
	t.Setenv("SHARK_ACTOR", "env-actor")
	for _, flags := range []map[string]string{
		{"force": "true", "reason": "why", "reason-doc": "notes.md"},
		{"force": "true", "reason": "why", "reason-doc": "notes.md", "status": "bravo"},
	} {
		svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo")}
		_, err := b091RunTaskNext(t, false, svc, flags)
		require.NoError(t, err)
		assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "bravo", Opts: services.TransitionOptions{
			Force: true, Reason: "why", DocumentPath: "notes.md",
		}}}, svc.calls)
	}
}

func TestB091TaskNext_P44_ResultHandling(t *testing.T) {
	result := &services.TransitionResult{
		ToStatus: "bravo", Transitioned: true,
		Message: "auto-unblocked: K2, K3",
	}
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo"), result: result}
	out, err := b091RunTaskNext(t, false, svc, map[string]string{"status": "bravo"})
	require.NoError(t, err)
	assert.Contains(t, out, "Transitioned: alpha -> bravo")
	assert.Contains(t, out, "K2")
	assert.Contains(t, out, "K3")

	out, err = b091RunTaskNext(t, true, svc, map[string]string{"status": "bravo"})
	require.NoError(t, err)
	assert.Regexp(t, `"auto_unblocked": \[\s*"K2",\s*"K3"\s*\]`, out)
}

func TestB091TaskNext_P44_ErrorWrapped(t *testing.T) {
	cause := errors.New("boom")
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo"), transErr: cause}
	_, err := b091RunTaskNext(t, false, svc, nil)
	require.ErrorIs(t, err, cause)
	assert.EqualError(t, err, "failed to transition status: boom")
}
