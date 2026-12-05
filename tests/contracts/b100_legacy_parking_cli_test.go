package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

const b100LegacyParkingWorkflow = `version: "1.0"
start: development
steps:
  alpha: {phase: development, action: pause, outcomes: {pass: completed}}
  development: {phase: development, action: pause, outcomes: {pass: completed, blocked: on_hold}}
  on_hold:
    phase: paused
    parking: true
    action: check_or_resume
    agent: developer
    provider: anthropic
    model: sonnet
    prompt: "Check this hold"
  completed: {phase: done, action: archive, terminal: true}
`

func TestB100LegacyParkingFallbackRealCLIStops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	f := newB116CLIFixture(t, b119RecordingCLI(t), "spawn_agent", "no outcome line")
	f.shark(t, "status", "set", "E01-F01-001", "on_hold", "--force", "--reason=fixture")
	b119Write(t, f.project, "shark-data/workflow/task.yaml", b100LegacyParkingWorkflow)
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var historyBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&historyBefore))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.binary, "run", "E01-F01-001", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	require.NoError(t, ctx.Err())
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s %s", out, stderrB116(err))
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "automatic exit from parking")
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
	var status string
	var historyAfter int
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "on_hold", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&historyAfter))
	require.Equal(t, historyBefore, historyAfter)
}
