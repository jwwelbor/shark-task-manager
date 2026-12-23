package contracts

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

// The child starts as a runnable step and acquires its own lease. A concurrent
// park while the worker runs must not be undone by the automatic fallback.
func TestB100CascadeChildWithOwnLeaseCannotExitCompetingPark(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	binary := b119RecordingCLI(t)
	for _, guard := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", guard), func(t *testing.T) { b100CascadeChildLease(t, binary, guard) })
	}
}

func b100CascadeChildLease(t *testing.T, binary string, guard bool) {
	t.Helper()
	f := newB116CLIFixture(t, binary, "spawn_agent", "no outcome line")
	f.shark(t, "status", "set", "E01-F01", "active", "--force", "--reason=fixture")
	wf := strings.Replace(b100LegacyParkingWorkflow, "  development: {phase: development, action: pause, outcomes: {pass: completed, blocked: on_hold}}", "  development: {phase: development, action: spawn_agent, agent: developer, provider: anthropic, model: sonnet, prompt: Work}", 1)
	b119Write(t, f.project, "shark-data/workflow/task.yaml", wf)
	b119Write(t, f.project, ".sharkconfig.json", fmt.Sprintf(`{"workflow_config":"shark-data/workflow","advance_guard":{"enabled":%t}}`, guard))
	ready, release := filepath.Join(f.workerDir, "ready"), filepath.Join(f.workerDir, "release")
	t.Setenv("B100_READY", ready)
	t.Setenv("B100_RELEASE", release)
	b106WriteWorker(t, filepath.Join(f.workerDir, "claude"), "#!/bin/sh\nset -eu\nprintf 'call\\n' >> \"$B116_CALLS\"\ntouch \"$B100_READY\"\nwhile [ ! -f \"$B100_RELEASE\" ]; do sleep 0.05; done\nprintf 'no outcome line\\n'\n")
	b100RunLeasedChild(t, f, ready, release)
}

func b100RunLeasedChild(t *testing.T, f b116CLIFixture, ready, release string) {
	t.Helper()
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var before, ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&before))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.binary, "run", "E01-F01", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	require.Eventually(t, func() bool { _, e := os.Stat(ready); return e == nil }, 20*time.Second, 20*time.Millisecond)
	var session string
	require.NoError(t, db.QueryRow("SELECT session_id FROM entity_claims WHERE entity_type='task' AND entity_key='T-E01-F01-001'").Scan(&session))
	require.NotEmpty(t, session)
	_, err = db.Exec("UPDATE tasks SET status='on_hold' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(release, nil, 0600))
	_ = cmd.Wait()
	require.NoError(t, ctx.Err(), stderr.String())
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result), "%s %s", stdout.String(), stderr.String())
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "automatic exit from parking")
	var status string
	var after int
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "on_hold", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&after))
	require.Equal(t, before, after)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&after))
	require.Equal(t, ledgerBefore, after)
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
}
