package contracts

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115TaskRegressionBlocksAndRecoveryReleasesDependent(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Dependent", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F01-002", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F01-002'").Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.True(t, reason.Valid)
	require.Equal(t, "Prerequisite task T-E01-F01-001 was reopened", reason.String)
	var indexedStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F01-002'").Scan(&indexedStatus))
	require.Equal(t, "blocked", indexedStatus)
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=recovered")
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F01-002'").Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	require.NoError(t, db.QueryRow("SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F01-002'").Scan(&indexedStatus))
	require.Equal(t, "draft", indexedStatus)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND from_status='blocked' AND to_status='draft'").Scan(&count))
	require.Equal(t, 1, count)
}

func TestB115CrossFeatureRegressionRefreshesDependentProgress(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var progress float64
	require.NoError(t, db.QueryRow("SELECT progress_pct FROM features WHERE key='E01-F02'").Scan(&progress))
	require.InDelta(t, 10.0, progress, 0.001)
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	var status string
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F02-001'").Scan(&status))
	require.Equal(t, "blocked", status)
	require.NoError(t, db.QueryRow("SELECT progress_pct FROM features WHERE key='E01-F02'").Scan(&progress))
	require.InDelta(t, 0.0, progress, 0.001)
	var indexedStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'").Scan(&indexedStatus))
	require.Equal(t, "blocked", indexedStatus)
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=recovered")
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F02-001'").Scan(&status))
	require.Equal(t, "draft", status)
	require.NoError(t, db.QueryRow("SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'").Scan(&indexedStatus))
	require.Equal(t, "draft", indexedStatus)
}

func TestB115CrossFeatureRefreshFailureRollsBackRegression(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeHistory, beforeEntityHistory int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&beforeHistory))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&beforeEntityHistory))
	_, err = db.Exec(`CREATE TRIGGER b115_fail_second_feature BEFORE UPDATE ON features WHEN OLD.key='E01-F02' BEGIN SELECT RAISE(ABORT, 'injected second feature failure'); END`)
	require.NoError(t, err)
	out, stderr, err := c.command(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "injected second feature failure")
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "completed", status)
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F02-001'").Scan(&status, &reason))
	require.Equal(t, "development", status)
	require.False(t, reason.Valid)
	var progress float64
	require.NoError(t, db.QueryRow("SELECT progress_pct FROM features WHERE key='E01-F02'").Scan(&progress))
	require.InDelta(t, 10.0, progress, 0.001)
	var history, entityHistory int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history").Scan(&history))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&entityHistory))
	require.Equal(t, beforeHistory, history)
	require.Equal(t, beforeEntityHistory, entityHistory)
	var rootIndex, dependentIndex string
	require.NoError(t, db.QueryRow("SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F01-001'").Scan(&rootIndex))
	require.NoError(t, db.QueryRow("SELECT status FROM entity_search_fts WHERE entity_type='task' AND key='T-E01-F02-001'").Scan(&dependentIndex))
	require.Equal(t, "completed", rootIndex)
	require.Equal(t, "development", dependentIndex)
}

const b115AliasTaskWorkflow = `version: "1.0"
start: draft
steps:
  draft: {phase: planning, action: pause, outcomes: {pass: development}}
  development: {phase: development, progress_weight: 0.1, action: pause, outcomes: {pass: completed, blocked: blocked}}
  completed: {phase: done, progress_weight: 1.0, action: archive, terminal: true, aliases: [legacy_done]}
  blocked: {phase: blocked, progress_weight: 0, action: pause, parking: true}
`

func TestB115TaskRegressionRecognizesTerminalAlias(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasTaskWorkflow)
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Dependent", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-002", "development", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	var status string
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-002'").Scan(&status))
	require.Equal(t, "blocked", status)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') AND from_status='legacy_done' AND to_status='development'").Scan(&count))
	require.Equal(t, 1, count)
}

func TestB115RegressionReopensEpicWithRootProvenance(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Unfinished sibling")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var epicStatus, featureStatus, note string
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicStatus))
	require.Equal(t, "active", epicStatus)
	for _, key := range []string{"E01-F01", "E01-F02"} {
		require.NoError(t, db.QueryRow("SELECT status FROM features WHERE key=?", key).Scan(&featureStatus))
		require.Equal(t, "active", featureStatus)
	}
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*), MAX(notes) FROM entity_history WHERE entity_type='epic' AND entity_id=(SELECT id FROM epics WHERE key='E01') AND from_status='completed' AND to_status='active'").Scan(&count, &note))
	require.Equal(t, 1, count)
	require.Equal(t, "auto_reopen: triggered by T-E01-F01-001 regression (task)", note)
}

func TestB115RegressionReopensSiblingFeatureWithDependentProvenance(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Unfinished sibling")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01-F02", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01-F02", "active", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01-F02", "completed", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "completed", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeFeatureCount int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=(SELECT id FROM features WHERE key='E01-F02') AND from_status='completed' AND to_status='active'").Scan(&beforeFeatureCount))
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	var status, featureNote, epicNote string
	require.NoError(t, db.QueryRow("SELECT status FROM features WHERE key='E01-F02'").Scan(&status))
	require.Equal(t, "active", status)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=(SELECT id FROM features WHERE key='E01-F02') AND from_status='completed' AND to_status='active'").Scan(&count))
	require.Equal(t, beforeFeatureCount+1, count)
	require.NoError(t, db.QueryRow("SELECT notes FROM entity_history WHERE entity_type='feature' AND entity_id=(SELECT id FROM features WHERE key='E01-F02') AND from_status='completed' AND to_status='active' ORDER BY id DESC LIMIT 1").Scan(&featureNote))
	require.Equal(t, "auto_reopen: triggered by T-E01-F02-001 regression (task)", featureNote)
	require.NoError(t, db.QueryRow("SELECT COUNT(*), MAX(notes) FROM entity_history WHERE entity_type='epic' AND entity_id=(SELECT id FROM epics WHERE key='E01') AND from_status='completed' AND to_status='active'").Scan(&count, &epicNote))
	require.Equal(t, 1, count)
	require.Equal(t, "auto_reopen: triggered by E01-F02 regression (feature)", epicNote)
}
