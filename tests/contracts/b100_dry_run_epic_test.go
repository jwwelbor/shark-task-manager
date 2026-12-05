package contracts

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestB100ParkingEpicQuestionPreflightSkipsCapture(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b100ParkingEpicWorkflow)
	c.success(t, "status", "set", "E01", "on_hold", "--force", "--reason=fixture")
	c.success(t, "question", "create", "Blocking question", "--summary", "Need answer", "--requester", "owner", "--blocking")
	c.success(t, "question", "configure-workflow", "Q001", "--resolution-owner", "owner", "--responder", "alice")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
 VALUES ('question', (SELECT id FROM questions WHERE key='Q001'), 'feature', (SELECT id FROM features WHERE key='E01-F01'), 'question_blocks')`)
	require.NoError(t, err)
	before := c.historyFor(t, "E01")
	var notes int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notes))
	out, stderr, err := c.command(t, "run", "E01")
	require.NoError(t, err, "%s %s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "paused", result.Outcome)
	require.NotNil(t, result.QuestionBlock)
	require.Equal(t, "Q001", result.QuestionBlock.QuestionKey)
	require.Equal(t, "on_hold", result.FinalStatus)
	require.Empty(t, c.launches(t))
	require.Equal(t, before, c.historyFor(t, "E01"))
	var after int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&after))
	require.Equal(t, notes, after)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "integration", "E01", "run.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestB100ParkingEpicChildLookupFailureSkipsCapture(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b100ParkingEpicWorkflow)
	c.success(t, "status", "set", "E01", "on_hold", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeNotes int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&beforeNotes))
	_, err = db.Exec("ALTER TABLE features RENAME TO b100_hidden_features")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "run", "E01")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "list cascade children")
	require.Contains(t, string(out)+stderr, "features")
	var afterNotes int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&afterNotes))
	require.Equal(t, beforeNotes, afterNotes)
	require.Empty(t, c.launches(t))
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "integration", "E01", "run.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestB100ParkingEpicDryRunStopsAtSyntheticParking(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	workflow := strings.Replace(b100ParkingEpicWorkflow,
		"active: {phase: execution, action: cascade, outcomes: {pass: completed, blocked: on_hold}}",
		"active: {phase: execution, action: advance_status, outcomes: {pass: on_hold}}", 1)
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", workflow)
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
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
	require.Equal(t, "on_hold", result.FinalStatus)
	require.Equal(t, 1, result.StagesCompleted)
	require.Len(t, result.Stages, 1)
	require.Empty(t, c.launches(t))
	require.Equal(t, before, c.historyFor(t, "E01"))
	var status string
	var notes, guard int
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&status))
	require.Equal(t, "active", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&guard))
	require.Equal(t, beforeNotes, notes)
	require.Equal(t, beforeGuard, guard)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "integration", "E01", "run.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
