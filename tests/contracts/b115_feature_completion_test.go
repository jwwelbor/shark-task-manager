package contracts

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115FeatureCompletionReleasesCrossFeatureDependent(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%v", force), func(t *testing.T) { checkB115FeatureCompletion(t, force) })
	}
}

func checkB115FeatureCompletion(t *testing.T, force bool) {
	t.Helper()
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
	args := []string{"feature", "complete", "E01-F01"}
	if force {
		args = append(args, "--force")
	}
	out := c.success(t, args...)
	var result struct {
		TotalCount      int            `json:"total_count"`
		CompletedCount  int            `json:"completed_count"`
		StatusBreakdown map[string]int `json:"status_breakdown"`
		AffectedTasks   []string       `json:"affected_tasks"`
		RequiresForce   bool           `json:"requires_force"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, 1, result.TotalCount)
	require.Equal(t, 1, result.CompletedCount)
	if force {
		require.Empty(t, result.AffectedTasks)
		require.Equal(t, map[string]int{"completed": 1}, result.StatusBreakdown)
	} else {
		require.Equal(t, []string{"T-E01-F01-001"}, result.AffectedTasks)
		require.Equal(t, map[string]int{"ready_for_review": 1}, result.StatusBreakdown)
	}
	require.False(t, result.RequiresForce)
	assertB115CompletionAudit(t, db)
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
	var entityHistory int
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
	var afterEntityHistory int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&afterEntityHistory))
	require.Equal(t, entityHistory, afterEntityHistory)
}

const b115AmbiguousCompletionWorkflow = `version: "1.0"
start: draft
steps:
  draft: {phase: planning, action: pause, outcomes: {pass: completed}}
  completed: {phase: development, progress_weight: 0.1, action: pause, outcomes: {pass: shipped}}
  shipped: {phase: done, progress_weight: 1.0, action: archive, terminal: true}
  hold_one: {phase: blocked, action: pause, parking: true}
  hold_two: {phase: blocked, action: pause, parking: true}
`

func TestB115FeatureCompletionReportsAmbiguousHoldAndRollsBack(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='shipped' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AmbiguousCompletionWorkflow)
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
	b115AssertAmbiguousRegression(t, c, db)
	b115AssertForceCompleteIgnoresAmbiguousHold(t, c, db)
}

func b115AssertAmbiguousRegression(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	var before int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&before))
	out, stderr, err := c.command(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=regression")
	require.Error(t, err, "%s %s", out, stderr)
	var envelope struct {
		Error   bool   `json:"error"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(out, &envelope), string(out))
	require.True(t, envelope.Error)
	require.Equal(t, "COMMAND_ERROR", envelope.Code)
	output := string(out) + stderr
	require.Contains(t, envelope.Message, "ambiguous")
	for _, token := range []string{"ambiguous", "hold_one", "hold_two", "primary"} {
		require.Contains(t, output, token)
	}
	require.NotContains(t, output, "does not exist")
	require.NotContains(t, output, "feature list")

	assertB115ConflictingPrimaryText(t, c)
	var status string
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "shipped", status)
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F02-001'").Scan(&status))
	require.Equal(t, "draft", status)
	var after int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&after))
	require.Equal(t, before, after)
	assertB115CorrectedHoldSelection(t, c, db)
}

func assertB115CorrectedHoldSelection(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	corrected := strings.Replace(b115AmbiguousCompletionWorkflow, "hold_one: {phase: blocked,", "hold_one: {phase: blocked, primary: true,", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", corrected)
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=regression")
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'").Scan(&status, &reason))
	require.Equal(t, "hold_one", status)
	require.True(t, reason.Valid)
	require.Contains(t, reason.String, "T-E01-F01-001")
}

func b115AssertForceCompleteIgnoresAmbiguousHold(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AmbiguousCompletionWorkflow)
	c.success(t, "feature", "complete", "E01-F01", "--force")
	var status string
	var reason, completedAt sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, completed_at FROM tasks WHERE key='T-E01-F01-001'").Scan(&status, &completedAt))
	require.Equal(t, "shipped", status)
	require.True(t, completedAt.Valid)
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'").Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
}

func assertB115ConflictingPrimaryText(t *testing.T, c b119CLI) {
	t.Helper()
	// Repeat the command in text mode with conflicting primary declarations.
	multiplePrimaries := strings.ReplaceAll(b115AmbiguousCompletionWorkflow, "phase: blocked, action:", "phase: blocked, primary: true, action:")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", multiplePrimaries)
	cmd := exec.Command(c.binary, "--db", c.dbPath, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=regression")
	cmd.Dir = c.dir
	textOutput, textErr := cmd.CombinedOutput()
	require.Error(t, textErr, string(textOutput))
	require.Contains(t, string(textOutput), "ambiguous")
	require.Contains(t, string(textOutput), "hold_one")
	require.Contains(t, string(textOutput), "hold_two")
	require.Contains(t, string(textOutput), "primary")
	require.NotContains(t, string(textOutput), "does not exist")
}

func assertB115CompletionAudit(t *testing.T, db *sql.DB) {
	t.Helper()
	var auditCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') AND from_status='ready_for_review' AND to_status='completed' AND changed_by='shark-cli' AND notes='Force-completed via feature cascade' AND forced=1`).Scan(&auditCount))
	require.Equal(t, 1, auditCount)
}
