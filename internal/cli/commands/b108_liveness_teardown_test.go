package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

type b108LivenessProbe struct {
	*runner.LivenessRecorder
	calls    []string
	result   *runner.RunResult
	started  bool
	finished bool
	runID    string
	onStop   func()
	onFinish func()
}

func (p *b108LivenessProbe) Start() {
	p.LivenessRecorder.Start()
	p.started = true
	p.calls = append(p.calls, "start")
}

func (p *b108LivenessProbe) Stop() {
	p.LivenessRecorder.Stop()
	p.calls = append(p.calls, "stop")
	if p.onStop != nil {
		p.onStop()
	}
}

func (p *b108LivenessProbe) Finish(result *runner.RunResult) {
	p.calls = append(p.calls, "finish")
	p.result = result
	p.finished = true
	p.LivenessRecorder.Finish(result)
	if p.onFinish != nil {
		p.onFinish()
	}
}

func TestB108ACT2TC018InvocationStopsBeforeFinishingWithLateResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("recording dispatcher uses a POSIX shell")
	}
	for _, tc := range []struct{ name, workerOutcome, runOutcome, finalStatus string }{
		{"success", "pass", "completed", "completed"},
		{"pause", "blocked", "paused", "blocked"},
		{"pre-iteration error", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertB108InvocationLiveness(t, tc.workerOutcome, tc.runOutcome, tc.finalStatus)
		})
	}
}

func TestB108RecorderIsStartedWhenTheRunClaimIsAcquired(t *testing.T) {
	requireB108POSIXRecordingDispatcher(t)
	root := setupB108RunCommandFixture(t, false)
	recordB108LivenessWorker(t, "pass")
	probe := observeB108Recorder(t)
	var observed bool
	claims := &b108ExecutingClaimRecorder{onClaim: func(in services.ClaimInput) {
		if in.EntityKey == b108LeaseChild {
			observed = true
			require.True(t, probe.started, "actual recorder Start must precede lease acquisition")
		}
	}}
	withRunClaimSvcOverride(t, claims)
	defer isolateRootTestObservability(t)()
	cli.RootCmd.SetArgs([]string{"run", b108LeaseChild, "--json", "--db", filepath.Join(root, "fixture.db"),
		"--config", filepath.Join(root, ".sharkconfig.json")})
	_, _, err := b108CaptureRun(t, cli.RootCmd.Execute)
	require.NoError(t, err)
	require.True(t, observed, "the command must acquire the expected run claim")
}

func TestB108RecorderIsStartedAtPreflightEntry(t *testing.T) {
	requireB108POSIXRecordingDispatcher(t)
	root := setupB108RunCommandFixture(t, false)
	recordB108LivenessWorker(t, "pass")
	probe := observeB108Recorder(t)
	original := observeRunPreflightEntry
	var observed bool
	observeRunPreflightEntry = func(invocation *runInvocation) {
		observed = true
		require.Same(t, probe, invocation.rec, "preflight must observe the actual recorder")
		require.True(t, probe.started, "the actual recorder Start must complete before entering preflight")
	}
	t.Cleanup(func() { observeRunPreflightEntry = original })
	withRunClaimSvcOverride(t, &b108ExecutingClaimRecorder{})
	defer isolateRootTestObservability(t)()
	cli.RootCmd.SetArgs([]string{"run", b108LeaseChild, "--json", "--db", filepath.Join(root, "fixture.db"),
		"--config", filepath.Join(root, ".sharkconfig.json")})
	_, _, err := b108CaptureRun(t, cli.RootCmd.Execute)
	require.NoError(t, err)
	require.True(t, observed, "the production invocation must enter preflight")
}

func assertB108InvocationLiveness(t *testing.T, workerOutcome, outcome, finalStatus string) {
	t.Helper()
	root := setupB108RunCommandFixture(t, false)
	recordB108LivenessWorker(t, workerOutcome)
	if workerOutcome == "" {
		hideB108TaskAfterClaim(t)
	}
	probe := observeB108Recorder(t)
	defer isolateRootTestObservability(t)()
	cli.RootCmd.SetArgs([]string{"run", b108LeaseChild, "--json", "--db", filepath.Join(root, "fixture.db"),
		"--config", filepath.Join(root, ".sharkconfig.json")})
	stdout, _, err := b108CaptureRun(t, cli.RootCmd.Execute)

	require.Equal(t, []string{"start", "stop", "finish"}, probe.calls)
	if workerOutcome == "" {
		require.ErrorContains(t, err, "failed to get status for "+b108LeaseChild)
		require.Nil(t, probe.result)
		return
	}
	require.NoError(t, err)
	require.NotNil(t, probe.result)
	require.Equal(t, b108LeaseChild, probe.result.EntityKey)
	require.Equal(t, outcome, probe.result.Outcome)
	require.Equal(t, finalStatus, probe.result.FinalStatus)
	resultBytes, err := json.Marshal(probe.result)
	require.NoError(t, err)
	require.JSONEq(t, string(resultBytes), stdout, "Finish must receive the result returned by the invocation")
	require.FileExists(t, filepath.Join(root, "worker-ran"))
}

func observeB108Recorder(t *testing.T) *b108LivenessProbe {
	t.Helper()
	probe := &b108LivenessProbe{}
	original := newRunLivenessRecorder
	newRunLivenessRecorder = func(root, id, key string, jsonMode bool, start time.Time) runLiveness {
		probe.runID = id
		probe.LivenessRecorder = runner.NewLivenessRecorder(root, id, key, jsonMode, start)
		return probe
	}
	t.Cleanup(func() {
		newRunLivenessRecorder = original
		// Also stop the goroutine when the omission counterfactual fails.
		if probe.LivenessRecorder != nil {
			probe.LivenessRecorder.Stop()
		}
	})
	return probe
}

func recordB108LivenessWorker(t *testing.T, workerOutcome string) {
	t.Helper()
	requireB108POSIXRecordingDispatcher(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("B108_LIVENESS_OUTCOME", workerOutcome)
	const worker = `#!/bin/sh
set -eu
printf 'worker invoked\n' > worker-ran
case "${0##*/}" in
  claude) printf '{"type":"result","subtype":"success","is_error":false,"result":"RECOMMENDED OUTCOME: %s\\n"}\n' "$B108_LIVENESS_OUTCOME" ;;
  *) printf 'RECOMMENDED OUTCOME: %s\n' "$B108_LIVENESS_OUTCOME" ;;
esac
`
	for _, name := range []string{"claude", "codex"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(worker), 0o700))
	}
}

func requireB108POSIXRecordingDispatcher(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("recording dispatcher uses a POSIX shell")
	}
}

func hideB108TaskAfterClaim(t *testing.T) {
	t.Helper()
	db, err := cli.GetDB(t.Context())
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TRIGGER b108_hide_liveness_task AFTER INSERT ON entity_claims
		WHEN NEW.entity_type = 'task'
		BEGIN UPDATE tasks SET key = 'T-E01-F01-099' WHERE key = 'T-E01-F01-001'; END`)
	require.NoError(t, err)
}
