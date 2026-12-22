package contracts

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestB115UpdateCommandsEmitPersistedLifecycleFields(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Fixture")
	// Pre-E43-F02: settle task_history -> entity_history reconciliation on read
	// before snapshotting beforeEntityHistory (task create writes task_history only until E43-F02).
	c.success(t, "get", "T-E01-F01-001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, unified := range []bool{false, true} {
		for _, variant := range []string{"normal", "parallel", "clear"} {
			for _, held := range []bool{false, true} {
				t.Run(fmt.Sprintf("unified=%t/%s/held=%t", unified, variant, held), func(t *testing.T) {
					checkB115MetadataCLI(t, c, db, unified, variant, held)
				})
			}
		}
	}
}

func checkB115MetadataCLI(t *testing.T, c b119CLI, db *sql.DB, unified bool, variant string, held bool) {
	t.Helper()
	status := "draft"
	var reason, blockedAt any
	if held {
		status, reason, blockedAt = "blocked", "Auto-blocked: fixture", "2026-01-02 03:04:05"
	}
	_, err := db.Exec("UPDATE tasks SET status=?, blocked_reason=?, blocked_at=? WHERE key='T-E01-F01-001'", status, reason, blockedAt)
	require.NoError(t, err)
	var beforeTaskHistory, beforeEntityHistory int
	var beforeProgress float64
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&beforeTaskHistory))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&beforeEntityHistory))
	require.NoError(t, db.QueryRow("SELECT progress_pct FROM features WHERE key='E01-F01'").Scan(&beforeProgress))
	args := []string{"task", "update", "T-E01-F01-001", "--title=updated title"}
	if unified {
		args = []string{"update", "T-E01-F01-001", "--title=updated title"}
	}
	if variant == "parallel" {
		args = append(args, "--parallel")
	} else if variant == "clear" {
		args = append(args, "--depends-on=")
	}
	out := c.success(t, args...)
	var result models.Task
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "updated title", result.Title)
	require.Equal(t, models.TaskStatus(status), result.Status)
	require.Equal(t, held, result.BlockedAt.Valid)
	if held {
		require.NotNil(t, result.BlockedReason)
		require.Equal(t, "Auto-blocked: fixture", *result.BlockedReason)
		require.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), result.BlockedAt.Time)
	} else {
		require.Nil(t, result.BlockedReason)
	}
	var afterTaskHistory, afterEntityHistory int
	var afterProgress float64
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&afterTaskHistory))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&afterEntityHistory))
	require.NoError(t, db.QueryRow("SELECT progress_pct FROM features WHERE key='E01-F01'").Scan(&afterProgress))
	require.Equal(t, beforeTaskHistory, afterTaskHistory)
	require.Equal(t, beforeEntityHistory, afterEntityHistory)
	require.Equal(t, beforeProgress, afterProgress)
}

func TestB115MetadataCLISizeSetClearAndOmit(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Size fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, unified := range []bool{false, true} {
		args := []string{"task", "update", "T-E01-F01-001"}
		if unified {
			args = []string{"update", "T-E01-F01-001"}
		}
		c.success(t, append(append([]string{}, args...), "--size=L")...)
		var size sql.NullInt64
		require.NoError(t, db.QueryRow(`SELECT size FROM tasks WHERE key='T-E01-F01-001'`).Scan(&size))
		require.Equal(t, sql.NullInt64{Int64: 5, Valid: true}, size)
		c.success(t, append(append([]string{}, args...), "--title=unchanged size")...)
		require.NoError(t, db.QueryRow(`SELECT size FROM tasks WHERE key='T-E01-F01-001'`).Scan(&size))
		require.Equal(t, sql.NullInt64{Int64: 5, Valid: true}, size)
		c.success(t, append(append([]string{}, args...), "--size=clear")...)
		require.NoError(t, db.QueryRow(`SELECT size FROM tasks WHERE key='T-E01-F01-001'`).Scan(&size))
		require.False(t, size.Valid)
	}
}
