package contracts

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115FeatureCompletionReleasesCrossFeatureDependent(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "create", "E01", "F02", "Manual hold")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-002", "blocked", "--force", "--reason=manual")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET blocked_reason='manual hold' WHERE key='T-E01-F02-002'")
	require.NoError(t, err)
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	c.success(t, "status", "set", "T-E01-F01-001", "ready_for_review", "--force", "--reason=fixture")
	out := c.success(t, "feature", "complete", "E01-F01")
	var result struct {
		TotalCount    int      `json:"total_count"`
		AffectedTasks []string `json:"affected_tasks"`
		RequiresForce bool     `json:"requires_force"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, 1, result.TotalCount)
	require.Equal(t, []string{"T-E01-F01-001"}, result.AffectedTasks)
	require.False(t, result.RequiresForce)
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'").Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-002'").Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.Equal(t, "manual hold", reason.String)
}

func TestB115FeatureCompletionRollsBackDependentRelease(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	c.success(t, "status", "set", "T-E01-F01-001", "ready_for_review", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var history, entityHistory int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&history))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&entityHistory))
	_, err = db.Exec(`CREATE TRIGGER b115_fail_completion BEFORE UPDATE ON features WHEN OLD.key='E01-F02' BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	require.NoError(t, err)
	out, stderr, err := c.command(t, "feature", "complete", "E01-F01")
	require.Error(t, err, "%s %s", out, stderr)
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "ready_for_review", status)
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'").Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.True(t, reason.Valid)
	var afterHistory, afterEntityHistory int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&afterHistory))
	require.Equal(t, history, afterHistory)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&afterEntityHistory))
	require.Equal(t, entityHistory, afterEntityHistory)
}
