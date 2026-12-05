package contracts

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const b100HistoryPreviewWorkflow = `version: "1.0"
start: working
steps:
  alpha: {phase: execution, action: pause, outcomes: {pass: completed}}
  working: {phase: execution, action: pause, outcomes: {pass: completed, blocked: on_hold}}
  on_hold: {phase: paused, parking: true, action: cascade, outcomes: {pass: working}}
  completed: {phase: done, action: archive, terminal: true}
`

func TestB100PlanParkingResumeUsesPersistedHistoryWithoutWrites(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b100HistoryPreviewWorkflow, "working")
	c.success(t, "task", "create", "E01", "F01", "Finished child")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	c.success(t, "status", "set", "E01-F01", "on_hold", "--reason=fixture")
	before := c.historyFor(t, "E01-F01")
	var notesBefore, ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notesBefore))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	out, stderr, err := c.command(t, "plan", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	var result map[string]any
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "working", result["status"])
	c.requireFeatureStatus(t, "on_hold")
	require.Equal(t, before, c.historyFor(t, "E01-F01"))
	var notesAfter, ledgerAfter int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notesAfter))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerAfter))
	require.Equal(t, notesBefore, notesAfter)
	require.Equal(t, ledgerBefore, ledgerAfter)
	out, stderr, err = c.command(t, "next", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "error", result["action"])
	require.Contains(t, result["error"], "parking")
	c.requireFeatureStatus(t, "on_hold")
	require.Equal(t, before, c.historyFor(t, "E01-F01"))

	_, err = db.Exec("DELETE FROM entity_history WHERE entity_type='feature' AND entity_id=(SELECT id FROM features WHERE key='E01-F01')")
	require.NoError(t, err)
	withoutHistory := c.historyFor(t, "E01-F01")
	out, stderr, err = c.command(t, "plan", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "error", result["action"])
	require.Contains(t, result["error"], "history holds no earlier step")
	c.requireFeatureStatus(t, "on_hold")
	require.Equal(t, withoutHistory, c.historyFor(t, "E01-F01"))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notesAfter))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerAfter))
	require.Equal(t, notesBefore, notesAfter)
	require.Equal(t, ledgerBefore, ledgerAfter)
}

func TestB100PlanSyntheticParkingCycleStopsWithoutWrites(t *testing.T) {
	workflow := strings.Replace(b100HistoryPreviewWorkflow,
		"working: {phase: execution, action: pause, outcomes: {pass: completed, blocked: on_hold}}",
		"working: {phase: execution, action: advance_status, outcomes: {pass: on_hold}}", 1)
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), workflow, "working")
	c.success(t, "task", "create", "E01", "F01", "Finished child")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	before := c.historyFor(t, "E01-F01")
	var notesBefore, ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notesBefore))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	out, stderr, err := c.command(t, "plan", "E01-F01")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "repeated virtual state")
	c.requireFeatureStatus(t, "working")
	require.Equal(t, before, c.historyFor(t, "E01-F01"))
	var notesAfter, ledgerAfter int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notesAfter))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerAfter))
	require.Equal(t, notesBefore, notesAfter)
	require.Equal(t, ledgerBefore, ledgerAfter)
}
