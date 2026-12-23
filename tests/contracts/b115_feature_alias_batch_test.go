package contracts

import (
	"database/sql"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115FeatureCompletionRegressesStoredTerminalAlias(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	wf := strings.Replace(b115AmbiguousCompletionWorkflow, "terminal: true}", "terminal: true, aliases: [legacy_done]}", 1)
	wf = strings.Replace(wf, "hold_one: {phase: blocked,", "hold_one: {phase: blocked, primary: true,", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", wf)
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
	assertB115AliasCompletionRefused(t, c, db)
	out := c.success(t, "feature", "complete", "E01-F01", "--force")
	var result struct {
		TotalCount      int            `json:"total_count"`
		CompletedCount  int            `json:"completed_count"`
		AffectedTasks   []string       `json:"affected_tasks"`
		StatusBreakdown map[string]int `json:"status_breakdown"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.Equal(t, 1, result.TotalCount)
	require.Equal(t, 1, result.CompletedCount)
	require.Equal(t, []string{"T-E01-F01-001"}, result.AffectedTasks)
	require.Equal(t, map[string]int{"legacy_done": 1}, result.StatusBreakdown)
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "completed", status)
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	require.Equal(t, "hold_one", status)
	require.Equal(t, "Prerequisite task T-E01-F01-001 was reopened", reason.String)
	var indexed string
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F01-001'`).Scan(&indexed))
	require.Equal(t, "completed", indexed)
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'`).Scan(&indexed))
	require.Equal(t, "hold_one", indexed)
	var audits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') AND from_status='legacy_done' AND to_status='completed'`).Scan(&audits))
	require.Equal(t, 1, audits)
	assertB115AliasBatchRecovery(t, c, db)
}

func assertB115AliasCompletionRefused(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	preview, err := c.run("feature", "complete", "E01-F01")
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, "%s", preview)
	require.Equal(t, 3, exitErr.ExitCode(), "%s\n%s", preview, exitErr.Stderr)
	var refusal struct {
		RequiresForce   bool           `json:"requires_force"`
		CompletedCount  int            `json:"completed_count"`
		AffectedTasks   []string       `json:"affected_tasks"`
		StatusBreakdown map[string]int `json:"status_breakdown"`
	}
	require.NoError(t, json.Unmarshal(preview, &refusal), "%s", preview)
	require.True(t, refusal.RequiresForce)
	require.Zero(t, refusal.CompletedCount)
	require.Equal(t, []string{"T-E01-F01-001"}, refusal.AffectedTasks)
	require.Equal(t, map[string]int{"legacy_done": 1}, refusal.StatusBreakdown)
	var before string
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&before))
	require.Equal(t, "legacy_done", before)
}

func TestB115ForceCompletionBackupFailureDoesNotMutate(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Incomplete task")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var before int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&before))
	out, stderr, err := c.command(t, "feature", "complete", "E01-F01", "--force")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "failed to create backup")
	var state string
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&state))
	require.Equal(t, "draft", state)
	var after int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&after))
	require.Equal(t, before, after)
}

func TestB115AliasFeatureCompletionRollsBackOnSiblingRefreshFailure(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	wf := strings.Replace(b115AmbiguousCompletionWorkflow, "terminal: true}", "terminal: true, aliases: [legacy_done]}", 1)
	wf = strings.Replace(wf, "hold_one: {phase: blocked,", "hold_one: {phase: blocked, primary: true,", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", wf)
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
	_, err = db.Exec(`CREATE TRIGGER b115_alias_failure BEFORE UPDATE ON features WHEN OLD.key='E01-F02' BEGIN SELECT RAISE(ABORT,'injected sibling failure'); END`)
	require.NoError(t, err)
	var beforeEntity int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&beforeEntity))
	var beforeIndex string
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'`).Scan(&beforeIndex))
	out, stderr, err := c.command(t, "feature", "complete", "E01-F01", "--force")
	require.Error(t, err, "%s %s", out, stderr)
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "legacy_done", status)
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	var after int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&after))
	require.Equal(t, beforeEntity, after)
	var afterIndex string
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'`).Scan(&afterIndex))
	require.Equal(t, beforeIndex, afterIndex)
}

func TestB115FeatureBatchTraversesProtectedChildToOtherFeature(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F01", "Protected child")
	c.success(t, "task", "create", "E01", "F02", "External dependent")
	c.success(t, "task", "link", "T-E01-F01-002", "--depends-on", "T-E01-F01-001")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-002")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	wf := strings.Replace(b115AmbiguousCompletionWorkflow, "terminal: true}", "terminal: true, aliases: [legacy_done]}", 1)
	wf = strings.Replace(wf, "hold_one: {phase: blocked,", "hold_one: {phase: blocked, primary: true,", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", wf)
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
	c.success(t, "feature", "complete", "E01-F01", "--force")
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status, &reason))
	require.Equal(t, "completed", status)
	require.False(t, reason.Valid)
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	require.Equal(t, "hold_one", status)
	require.Equal(t, "Prerequisite task T-E01-F01-001 was reopened", reason.String)
	var audits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND notes='Force-completed via feature cascade'`).Scan(&audits))
	require.Equal(t, 1, audits)
}

func TestB115NonterminalFeatureBatchDoesNotChangeDependentHolds(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F02", "Active dependent")
	c.success(t, "task", "create", "E01", "F02", "Manual hold")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "task", "link", "T-E01-F02-002", "--depends-on", "T-E01-F01-001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='hold_one',blocked_reason='manual hold' WHERE key='T-E01-F02-002'`)
	require.NoError(t, err)
	wf := strings.Replace(b115AmbiguousCompletionWorkflow, "hold_one: {phase: blocked,", "hold_one: {phase: blocked, primary: true,", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", wf)
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
	var before int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id IN (SELECT id FROM tasks WHERE feature_id=(SELECT id FROM features WHERE key='E01-F02'))`).Scan(&before))
	c.success(t, "feature", "complete", "E01-F01", "--force")
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F02-002'`).Scan(&status, &reason))
	require.Equal(t, "hold_one", status)
	require.Equal(t, "manual hold", reason.String)
	var after int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id IN (SELECT id FROM tasks WHERE feature_id=(SELECT id FROM features WHERE key='E01-F02'))`).Scan(&after))
	require.Equal(t, before, after)
}

func assertB115AliasBatchRecovery(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	c.success(t, "status", "set", "T-E01-F01-001", "shipped", "--force", "--reason=recovered")
	var status string
	var reason sql.NullString
	var at sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason, &at))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	require.False(t, at.Valid)
	var audits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F02-001') AND from_status='hold_one' AND to_status='draft'`).Scan(&audits))
	require.Equal(t, 1, audits)
	var indexed string
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'`).Scan(&indexed))
	require.Equal(t, "draft", indexed)
}
