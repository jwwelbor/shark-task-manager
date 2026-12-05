package contracts

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

const b100ParkingEpicWorkflow = `version: "1.0"
start: active
steps:
  active: {phase: execution, action: cascade, outcomes: {pass: completed, blocked: on_hold}}
  on_hold: {phase: paused, parking: true, action: cascade, outcomes: {pass: active}}
  completed: {phase: done, action: archive, terminal: true, primary: true}
`

func TestB100ParkingEpicDryRunDoesNotCapture(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b100ParkingEpicWorkflow)
	c.success(t, "status", "set", "E01", "on_hold", "--force", "--reason=fixture")
	before := c.historyFor(t, "E01")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeNotes, beforeGuard int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&beforeNotes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&beforeGuard))
	out, stderr, err := c.command(t, "run", "E01", "--dry-run")
	require.NoError(t, err, "%s %s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "paused", result.Outcome)
	require.Contains(t, result.Error, "dry run stopped")
	require.Equal(t, "on_hold", result.FinalStatus)
	require.Empty(t, c.launches(t))
	require.Equal(t, before, c.historyFor(t, "E01"))
	var status string
	var notes, guard int
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&status))
	require.Equal(t, "on_hold", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&guard))
	require.Equal(t, beforeNotes, notes)
	require.Equal(t, beforeGuard, guard)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "integration", "E01", "run.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
