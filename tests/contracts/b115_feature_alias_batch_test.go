package contracts

import (
	"database/sql"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func b115AliasWorkflow() string {
	wf := strings.Replace(b115AmbiguousCompletionWorkflow, "terminal: true}", "terminal: true, aliases: [legacy_done]}", 1)
	return strings.Replace(wf, "hold_one: {phase: blocked,", "hold_one: {phase: blocked, primary: true,", 1)
}

func writeB115AliasWorkflow(t *testing.T, c b119CLI) {
	t.Helper()
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasWorkflow())
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
}

func TestB115FeatureCompletionPreservesStoredTerminalAliasAndReleasesDependent(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Already legacy done")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	writeB115AliasWorkflow(t, c)
	assertB115AllAliasComplete(t, c, db)
	assertB115MixedAliasRelease(t, c, db)
}

func assertB115AllAliasComplete(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	var beforeAudits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&beforeAudits))
	out := c.success(t, "feature", "complete", "E01-F01")
	var result struct {
		TotalCount      int            `json:"total_count"`
		CompletedCount  int            `json:"completed_count"`
		AffectedTasks   []string       `json:"affected_tasks"`
		StatusBreakdown map[string]int `json:"status_breakdown"`
		RequiresForce   bool           `json:"requires_force"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.False(t, result.RequiresForce)
	require.Equal(t, 1, result.TotalCount)
	require.Equal(t, 1, result.CompletedCount)
	require.Empty(t, result.AffectedTasks)
	require.Equal(t, map[string]int{"legacy_done": 1}, result.StatusBreakdown)
	var status string
	var afterAudits int
	var progressPct float64
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "legacy_done", status)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&afterAudits))
	require.Equal(t, beforeAudits, afterAudits)
	require.NoError(t, db.QueryRow(`SELECT progress_pct FROM features WHERE key='E01-F01'`).Scan(&progressPct))
	require.InDelta(t, 100.0, progressPct, 0.001)
}

func assertB115MixedAliasRelease(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	c.success(t, "task", "create", "E01", "F01", "Incomplete sibling")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-002")
	_, err := db.Exec(`UPDATE tasks SET status='hold_one', blocked_reason='Prerequisite task T-E01-F01-002 was reopened' WHERE key='T-E01-F02-001'`)
	require.NoError(t, err)
	var beforeT1Audits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&beforeT1Audits))
	assertB115MixedAliasRefused(t, c, db)
	c.success(t, "feature", "complete", "E01-F01", "--force")
	assertB115MixedAliasCompletedState(t, db, beforeT1Audits)
}

func assertB115MixedAliasRefused(t *testing.T, c b119CLI, db *sql.DB) {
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
	require.Equal(t, 1, refusal.CompletedCount)
	require.Equal(t, []string{"T-E01-F01-002"}, refusal.AffectedTasks)
	require.Equal(t, map[string]int{"legacy_done": 1, "draft": 1}, refusal.StatusBreakdown)
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "legacy_done", status)
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status))
	require.Equal(t, "draft", status)
}

func assertB115MixedAliasCompletedState(t *testing.T, db *sql.DB, beforeT1Audits int) {
	t.Helper()
	var status, indexed string
	var reason, blockedAt, completedAt sql.NullString
	var audits int
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "legacy_done", status)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`).Scan(&audits))
	require.Equal(t, beforeT1Audits, audits)
	require.NoError(t, db.QueryRow(`SELECT status, completed_at FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status, &completedAt))
	require.Equal(t, "shipped", status)
	require.True(t, completedAt.Valid)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND from_status='draft' AND to_status='shipped'`).Scan(&audits))
	require.Equal(t, 1, audits)
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason, blocked_at FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason, &blockedAt))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	require.False(t, blockedAt.Valid)
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F01-002'`).Scan(&indexed))
	require.Equal(t, "shipped", indexed)
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'`).Scan(&indexed))
	require.Equal(t, "draft", indexed)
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
	c.success(t, "task", "create", "E01", "F01", "Already legacy done")
	c.success(t, "task", "create", "E01", "F01", "Incomplete sibling")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-002")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='hold_one', blocked_reason='Prerequisite task T-E01-F01-002 was reopened' WHERE key='T-E01-F02-001'`)
	require.NoError(t, err)
	writeB115AliasWorkflow(t, c)
	_, err = db.Exec(`CREATE TRIGGER b115_alias_failure BEFORE UPDATE ON features WHEN OLD.key='E01-F02' BEGIN SELECT RAISE(ABORT,'injected sibling failure'); END`)
	require.NoError(t, err)
	assertB115SiblingRollback(t, c, db)
}

func assertB115SiblingRollback(t *testing.T, c b119CLI, db *sql.DB) {
	t.Helper()
	var beforeEntity int
	var beforeIndex, status, afterIndex string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&beforeEntity))
	require.NoError(t, db.QueryRow(`SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'`).Scan(&beforeIndex))
	out, stderr, err := c.command(t, "feature", "complete", "E01-F01", "--force")
	require.Error(t, err, "%s %s", out, stderr)
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "legacy_done", status)
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status))
	require.Equal(t, "draft", status)
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	require.Equal(t, "hold_one", status)
	require.Equal(t, "Prerequisite task T-E01-F01-002 was reopened", reason.String)
	var after int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&after))
	require.Equal(t, beforeEntity, after)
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
	_, err = db.Exec(`UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='hold_one', blocked_reason='Prerequisite task T-E01-F01-001 was reopened' WHERE key='T-E01-F01-002'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='hold_one', blocked_reason='Prerequisite task T-E01-F01-002 was reopened' WHERE key='T-E01-F02-001'`)
	require.NoError(t, err)
	writeB115AliasWorkflow(t, c)
	c.success(t, "feature", "complete", "E01-F01", "--force")
	var status string
	var reason, completedAt sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason, completed_at FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status, &reason, &completedAt))
	require.Equal(t, "shipped", status)
	require.True(t, completedAt.Valid)
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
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
