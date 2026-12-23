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
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

// A competing writer can return to the same parking status before it writes
// either history record. The live fallback must still refuse the automatic exit.
func TestB100ParkingFallbackRefusesDelayedCompetingHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	binary := b119RecordingCLI(t)
	for _, guard := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", guard), func(t *testing.T) {
			b100DelayedHistoryCLI(t, binary, guard)
		})
	}
}

func b100DelayedHistoryCLI(t *testing.T, binary string, guard bool) {
	t.Helper()
	f := b100DelayedHistoryFixture(t, binary, guard)
	ready, release := filepath.Join(f.workerDir, "ready"), filepath.Join(f.workerDir, "release")
	t.Setenv("B100_READY", ready)
	t.Setenv("B100_RELEASE", release)
	b106WriteWorker(t, filepath.Join(f.workerDir, "claude"), "#!/bin/sh\nset -eu\nprintf 'call\\n' >> \"$B116_CALLS\"\ntouch \"$B100_READY\"\nwhile [ ! -f \"$B100_RELEASE\" ]; do sleep 0.05; done\nprintf 'no outcome line\\n'\n")
	b100RunDelayedHistory(t, f, ready, release)
}

func b100DelayedHistoryFixture(t *testing.T, binary string, guard bool) b116CLIFixture {
	t.Helper()
	f := newB116CLIFixture(t, binary, "spawn_agent", "no outcome line")
	f.shark(t, "status", "set", "E01-F01-001", "on_hold", "--force", "--reason=fixture")
	b119Write(t, f.project, "shark-data/workflow/task.yaml", b100LegacyParkingWorkflow)
	b119Write(t, f.project, ".sharkconfig.json", fmt.Sprintf(`{"workflow_config":"shark-data/workflow","advance_guard":{"enabled":%t}}`, guard))
	return f
}

func b100RunDelayedHistory(t *testing.T, f b116CLIFixture, ready, release string) {
	t.Helper()
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	defer db.Close()
	var taskID, before, ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT id FROM tasks WHERE key='T-E01-F01-001'").Scan(&taskID))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", taskID).Scan(&before))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.binary, "run", "E01-F01-001", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	require.Eventually(t, func() bool { _, err := os.Stat(ready); return err == nil }, 20*time.Second, 20*time.Millisecond)
	for _, status := range []string{"development", "on_hold"} {
		_, err = db.Exec("UPDATE tasks SET status=? WHERE id=?", status, taskID)
		require.NoError(t, err)
	}
	var status string
	var count int
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE id=?", taskID).Scan(&status))
	require.Equal(t, "on_hold", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", taskID).Scan(&count))
	require.Equal(t, before, count, "competing history is still delayed")
	require.NoError(t, os.WriteFile(release, nil, 0600))
	_ = cmd.Wait()
	require.NoError(t, ctx.Err(), stderr.String())
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result), "%s %s", stdout.String(), stderr.String())
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "automatic exit from parking")
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE id=?", taskID).Scan(&status))
	require.Equal(t, "on_hold", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", taskID).Scan(&count))
	require.Equal(t, before, count, "automatic exit wrote no history")
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Equal(t, ledgerBefore, count, "automatic exit consumed no guard")
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
	_, err = db.Exec("INSERT INTO task_history (task_id, old_status, new_status) VALUES (?, 'on_hold', 'development'), (?, 'development', 'on_hold')", taskID, taskID)
	require.NoError(t, err)
}
