package contracts

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115RegressionTraversesManualHoldWithoutChangingIt(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F02", "Manual intermediary")
	c.success(t, "task", "create", "E01", "F02", "Descendant")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "task", "link", "T-E01-F02-002", "--depends-on", "T-E01-F02-001")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasTaskWorkflow)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='blocked',blocked_reason='manual wait',blocked_at='2026-01-02 03:04:05' WHERE key='T-E01-F02-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='development' WHERE key='T-E01-F02-002'`)
	require.NoError(t, err)
	var originalAt string
	require.NoError(t, db.QueryRow(`SELECT blocked_at FROM tasks WHERE key='T-E01-F02-001'`).Scan(&originalAt))
	var before int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F02-001')`).Scan(&before))
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	assertB115ManualChain(t, db, before, originalAt)
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=recovered")
	assertB115ManualChain(t, db, before, originalAt)
}

func assertB115ManualChain(t *testing.T, db *sql.DB, before int, originalAt string) {
	t.Helper()
	var status, reason, blockedAt string
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason, &blockedAt))
	require.Equal(t, "blocked", status)
	require.Equal(t, "manual wait", reason)
	require.Equal(t, originalAt, blockedAt)
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F02-001')`).Scan(&count))
	require.Equal(t, before, count)
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F02-002'`).Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.Equal(t, "Prerequisite task T-E01-F01-001 was reopened", reason)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F02-002' AND status='blocked') AND from_status='development' AND to_status='blocked'`).Scan(&count))
	require.Equal(t, 1, count)
}

func TestB115RegressionCycleNeverBlocksRoot(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F01", "Dependent")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasTaskWorkflow)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='completed',depends_on='["T-E01-F01-002"]' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='development',depends_on='["T-E01-F01-001"]' WHERE key='T-E01-F01-002'`)
	require.NoError(t, err)
	out := c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	var result struct {
		Previous string `json:"previous_status"`
		Status   string `json:"status"`
		Changed  bool   `json:"changed"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.Equal(t, "completed", result.Previous)
	require.Equal(t, "development", result.Status)
	require.True(t, result.Changed)
	var status string
	var reason, blockedAt sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status, &reason, &blockedAt))
	require.Equal(t, "development", status)
	require.False(t, reason.Valid)
	require.False(t, blockedAt.Valid)
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.Equal(t, "Prerequisite task T-E01-F01-001 was reopened", reason.String)
	var audits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') AND from_status='completed' AND to_status='development'`).Scan(&audits))
	require.Equal(t, 1, audits)
}
