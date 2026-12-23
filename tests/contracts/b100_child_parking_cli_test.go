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

func TestB100CascadeParkingChildCannotAutomaticallyExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	binary := b119RecordingCLI(t)
	for _, guard := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", guard), func(t *testing.T) { b100CascadeParkingChild(t, binary, guard) })
	}
}

func b100CascadeParkingChild(t *testing.T, binary string, guard bool) {
	t.Helper()
	f := newB116CLIFixture(t, binary, "spawn_agent", "no outcome line")
	f.shark(t, "status", "set", "E01-F01-001", "on_hold", "--force", "--reason=fixture")
	f.shark(t, "status", "set", "E01-F01", "active", "--force", "--reason=fixture")
	b119Write(t, f.project, "shark-data/workflow/task.yaml", b100LegacyParkingWorkflow)
	b119Write(t, f.project, ".sharkconfig.json", fmt.Sprintf(`{"workflow_config":"shark-data/workflow","advance_guard":{"enabled":%t}}`, guard))
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var before, ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&before))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "E01-F01", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	require.NoError(t, ctx.Err())
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s %s", out, stderrB116(err))
	require.Equal(t, "failed", result.Outcome, "%s %s", out, stderrB116(err))
	require.Contains(t, result.Error, "automatic exit from parking")
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
	var status string
	var after int
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "on_hold", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&after))
	require.Equal(t, before, after)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&after))
	require.Equal(t, ledgerBefore, after)
}
