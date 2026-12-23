package contracts

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const b100BackwardTaskWorkflow = `version: "1.0"
require_rejection_reason: true
start: development
steps:
  development:
    phase: development
    action: spawn_agent
    agent: developer
    provider: codex
    prompt: "Work the {status} step"
    outcomes: {pass: review}
  review: {phase: review, action: advance_status, outcomes: {pass: development}}
`

func TestB100PlanBackwardTaskRequiresReasonWithoutWrites(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b100BackwardTaskWorkflow)
	c.success(t, "task", "create", "E01", "F01", "Review task")
	c.success(t, "status", "set", "T-E01-F01-001", "review", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeHistory, beforeNotes, beforeGuard int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&beforeHistory))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&beforeNotes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&beforeGuard))
	out, stderr, err := c.command(t, "plan", "T-E01-F01-001")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "backward transition from 'review' to 'development' requires --reason flag")
	workflow := strings.Replace(b100BackwardTaskWorkflow, "require_rejection_reason: true", "require_rejection_reason: false", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", workflow)
	out, stderr, err = c.command(t, "plan", "T-E01-F01-001")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out), `"status": "development"`)
	var status string
	var history, notes, guard int
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "review", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task'").Scan(&history))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&guard))
	require.Equal(t, beforeHistory, history)
	require.Equal(t, beforeNotes, notes)
	require.Equal(t, beforeGuard, guard)
}
