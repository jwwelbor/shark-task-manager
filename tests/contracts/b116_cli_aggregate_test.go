package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// TestB116CLIHoldRefreshesStaleParents verifies the task service post-hook
// through a real CLI run, while the task's own transition remains a no-op.
func TestB116CLIHoldRefreshesStaleParents(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = repo
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	f := newB116CLIFixture(t, binary, "check_or_resume", "RECOMMENDED OUTCOME: blocked")
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`UPDATE features SET status='completed', progress_pct=97 WHERE key='E01-F01'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE epics SET status='completed' WHERE key='E01'`)
	require.NoError(t, err)
	before := b116TaskRecords(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "E01-F01-001", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err = cmd.Output()
	require.NoError(t, err, "stderr: %s", stderrB116(err))
	var result struct {
		Outcome     string `json:"outcome"`
		FinalStatus string `json:"final_status"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, "development", result.FinalStatus)
	require.Equal(t, before, b116TaskRecords(t, db), "self-route must not add task history or guard consumption")
	var feature, epic string
	var progress float64
	require.NoError(t, db.QueryRow(`SELECT status,progress_pct FROM features WHERE key='E01-F01'`).Scan(&feature, &progress))
	require.NoError(t, db.QueryRow(`SELECT status FROM epics WHERE key='E01'`).Scan(&epic))
	require.Equal(t, "active", feature)
	require.InDelta(t, 10.0, progress, 0.001)
	require.Equal(t, "active", epic)
}

type b116Records struct{ taskHistory, entityHistory, guards int }

func b116TaskRecords(t *testing.T, db *sql.DB) b116Records {
	t.Helper()
	var r b116Records
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM task_history WHERE task_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&r.taskHistory))
	require.Zero(t, r.taskHistory)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&r.entityHistory))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM advance_guard_consumptions WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&r.guards))
	return r
}
