package contracts

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115TwoStoreRecoveryPreservesOrderedCLIResult(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F02", "Legacy dependent")
	c.success(t, "task", "create", "E01", "F02", "Relationship dependent")
	c.success(t, "task", "link", "T-E01-F02-002", "--depends-on", "T-E01-F01-001")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasTaskWorkflow)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='development' WHERE key IN ('T-E01-F02-001','T-E01-F02-002')`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET depends_on='["T-E01-F01-001"]' WHERE key='T-E01-F02-001'`)
	require.NoError(t, err)
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	out := c.success(t, "task", "next-status", "T-E01-F01-001", "--status=completed", "--force", "--reason=recovered")
	var result struct {
		Message       string   `json:"message"`
		AutoUnblocked []string `json:"auto_unblocked"`
		Transitioned  bool     `json:"transitioned"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.True(t, result.Transitioned)
	require.Equal(t, []string{"T-E01-F02-001", "T-E01-F02-002"}, result.AutoUnblocked)
	require.Equal(t, "Transitioned: development -> completed (auto-unblocked: T-E01-F02-001, T-E01-F02-002)", result.Message)
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE key IN ('T-E01-F02-001','T-E01-F02-002') AND status='draft' AND blocked_reason IS NULL AND blocked_at IS NULL`).Scan(&count))
	require.Equal(t, 2, count)
}
