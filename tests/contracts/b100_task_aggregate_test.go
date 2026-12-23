package contracts

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB100AutomaticTaskCompletionRefreshesAggregates(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	path := filepath.Join(c.dir, "shark-data/workflow/task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	start, end := strings.Index(text, "  development:\n"), strings.Index(text, "  draft:\n")
	require.True(t, start >= 0 && end > start)
	step := strings.Replace(text[start:end], "action: spawn_agent", "action: advance_status", 1)
	step = strings.Replace(step, "    agent: developer\n", "", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:start]+step+text[end:]), 0o600))
	c.success(t, "task", "create", "E01", "F01", "Automatic task")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	out, stderr, err := c.command(t, "next", "T-E01-F01-001")
	require.NoError(t, err, "%s %s", out, stderr)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var taskStatus, featureStatus, epicStatus string
	var completed sql.NullString
	var progress float64
	require.NoError(t, db.QueryRow("SELECT status, completed_at FROM tasks WHERE key='T-E01-F01-001'").Scan(&taskStatus, &completed))
	require.Equal(t, "completed", taskStatus)
	require.True(t, completed.Valid)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') AND from_status='development' AND to_status='completed'").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow("SELECT status, progress_pct FROM features WHERE key='E01-F01'").Scan(&featureStatus, &progress))
	require.Equal(t, "completed", featureStatus)
	require.InDelta(t, 100.0, progress, 0.001)
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicStatus))
	require.Equal(t, "completed", epicStatus)
}

func TestB100AutomaticTaskUsesStoredAliasForConditionalWrite(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	path := filepath.Join(c.dir, "shark-data/workflow/task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	start, end := strings.Index(text, "  development:\n"), strings.Index(text, "  draft:\n")
	require.True(t, start >= 0 && end > start)
	step := strings.Replace(text[start:end], "action: spawn_agent", "action: advance_status", 1)
	step = strings.Replace(step, "    agent: developer\n", "", 1)
	step = strings.Replace(step, "    phase: development\n", "    phase: development\n    aliases: [old_development]\n", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:start]+step+text[end:]), 0o600))
	c.success(t, "task", "create", "E01", "F01", "Aliased task")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='old_development' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "next", "T-E01-F01-001")
	require.NoError(t, err, "%s %s", out, stderr)
	var status string
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "completed", status)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') AND from_status='old_development' AND to_status='completed'").Scan(&count))
	require.Equal(t, 1, count)
}

func TestB100AutomaticTaskCompletionUnblocksDependent(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	path := filepath.Join(c.dir, "shark-data/workflow/task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	start, end := strings.Index(text, "  development:\n"), strings.Index(text, "  draft:\n")
	require.True(t, start >= 0 && end > start)
	step := strings.Replace(text[start:end], "action: spawn_agent", "action: advance_status", 1)
	step = strings.Replace(step, "    agent: developer\n", "", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:start]+step+text[end:]), 0o600))
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Dependent", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='blocked', blocked_reason='Prerequisite task T-E01-F01-001 was reopened' WHERE key='T-E01-F01-002'")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "next", "T-E01-F01-001")
	require.NoError(t, err, "%s %s", out, stderr)
	var status string
	var completed sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, completed_at FROM tasks WHERE key='T-E01-F01-001'").Scan(&status, &completed))
	require.Equal(t, "completed", status)
	require.True(t, completed.Valid)
	var reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F01-002'").Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND from_status='blocked' AND to_status='draft'").Scan(&count))
	require.Equal(t, 1, count)
}

func TestB100AutomaticTaskAggregateFailureRollsBack(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	path := filepath.Join(c.dir, "shark-data/workflow/task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	start, end := strings.Index(text, "  development:\n"), strings.Index(text, "  draft:\n")
	require.True(t, start >= 0 && end > start)
	step := strings.Replace(text[start:end], "action: spawn_agent", "action: advance_status", 1)
	step = strings.Replace(step, "    agent: developer\n", "", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:start]+step+text[end:]), 0o600))
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Dependent", "--depends-on", "T-E01-F01-001")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='blocked', blocked_reason='Prerequisite task T-E01-F01-001 was reopened' WHERE key='T-E01-F01-002'")
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TRIGGER b100_fail_task_aggregate BEFORE UPDATE ON features BEGIN SELECT RAISE(ABORT, 'injected task aggregate failure'); END`)
	require.NoError(t, err)
	var historyBefore, ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&historyBefore))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	out, stderr, err := c.command(t, "next", "T-E01-F01-001")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "injected task aggregate failure")
	var status string
	var completed, reason sql.NullString
	require.NoError(t, db.QueryRow("SELECT status, completed_at FROM tasks WHERE key='T-E01-F01-001'").Scan(&status, &completed))
	require.Equal(t, "development", status)
	require.False(t, completed.Valid)
	require.NoError(t, db.QueryRow("SELECT status, blocked_reason FROM tasks WHERE key='T-E01-F01-002'").Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.True(t, reason.Valid)
	var historyAfter, ledgerAfter int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&historyAfter))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerAfter))
	require.Equal(t, historyBefore, historyAfter)
	require.Equal(t, ledgerBefore, ledgerAfter)
}
