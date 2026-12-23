package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
	binary := b119RecordingCLI(t)
	for _, guard := range []bool{false, true} {
		for _, history := range []bool{false, true} {
			t.Run(fmt.Sprintf("guard=%t/history=%t", guard, history), func(t *testing.T) {
				b100LegacyParkingCLI(t, binary, guard, history)
			})
		}
	}
}

func b100LegacyParkingCLI(t *testing.T, binary string, guard, history bool) {
	t.Helper()
	f := newB116CLIFixture(t, binary, "spawn_agent", "no outcome line")
	f.shark(t, "status", "set", "E01-F01-001", "on_hold", "--force", "--reason=fixture")
	b119Write(t, f.project, "shark-data/workflow/task.yaml", b100LegacyParkingWorkflow)
	b119Write(t, f.project, ".sharkconfig.json", fmt.Sprintf(`{"workflow_config":"shark-data/workflow","advance_guard":{"enabled":%t}}`, guard))
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	if !history {
		_, err = db.Exec("DELETE FROM entity_history WHERE entity_type='task'")
		require.NoError(t, err)
		_, err = db.Exec("DELETE FROM task_history")
		require.NoError(t, err)
	}
	var historyBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&historyBefore))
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
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&historyAfter))
	require.Equal(t, historyBefore, historyAfter)
}
