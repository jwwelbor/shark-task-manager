package contracts

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115RecoveryRespectsStoredTerminalAliasesInBothStores(t *testing.T) {
	for _, source := range []string{"legacy", "relationship"} {
		for _, terminal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/terminal=%v", source, terminal), func(t *testing.T) {
				checkB115AliasPrerequisite(t, source, terminal)
			})
		}
	}
}

func checkB115AliasPrerequisite(t *testing.T, source string, terminal bool) {
	t.Helper()
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "create", "E01", "F01", "Other prerequisite")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasTaskWorkflow)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	linkTarget := "T-E01-F01-001"
	legacy := `["T-E01-F01-002"]`
	if source == "relationship" {
		linkTarget = "T-E01-F01-002"
		legacy = `["T-E01-F01-001"]`
	}
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", linkTarget)
	_, err = db.Exec(`UPDATE tasks SET depends_on=? WHERE key='T-E01-F02-001'`, legacy)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tasks SET status='development' WHERE key='T-E01-F02-001'`)
	require.NoError(t, err)
	other := "development"
	if terminal {
		other = "legacy_done"
	}
	_, err = db.Exec(`UPDATE tasks SET status=? WHERE key='T-E01-F01-002'`, other)
	require.NoError(t, err)
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=regression")
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status))
	require.Equal(t, "blocked", status)
	c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force", "--reason=recovery")
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F02-001'`).Scan(&status, &reason))
	if terminal {
		require.Equal(t, "draft", status)
		require.False(t, reason.Valid)
	} else {
		require.Equal(t, "blocked", status)
		require.True(t, reason.Valid)
	}
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status))
	require.Equal(t, other, status)
	assertB115AliasRecoveryHistory(t, db, terminal)
	assertB115AliasPreview(t, c, db, terminal)
	assertB115RecoveredChildReadiness(t, c, db, terminal)

}

func assertB115AliasPreview(t *testing.T, c b119CLI, db *sql.DB, terminal bool) {
	t.Helper()
	var before int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&before))
	out, stderr, err := c.command(t, "task", "next-status", "T-E01-F02-001", "--preview")
	if terminal {
		require.NoError(t, err, "%s %s", out, stderr)
		var result struct {
			Current string `json:"current_status"`
			Choices []struct {
				Status string `json:"status"`
			} `json:"available_transitions"`
			Transitioned bool `json:"transitioned"`
		}
		require.NoError(t, json.Unmarshal(out, &result))
		require.Equal(t, "draft", result.Current)
		require.False(t, result.Transitioned)
		require.NotEmpty(t, result.Choices)
		require.Equal(t, "development", result.Choices[0].Status)
	} else {
		require.Error(t, err)
		require.Contains(t, string(out)+stderr, "dependency not met")
		require.Contains(t, string(out)+stderr, "T-E01-F01-002")
		require.Contains(t, string(out)+stderr, "development")
	}
	var after int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&after))
	require.Equal(t, before, after)
}

func assertB115AliasRecoveryHistory(t *testing.T, db *sql.DB, terminal bool) {
	t.Helper()
	var recoveryAudits int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F02-001') AND from_status='blocked' AND to_status='draft'`).Scan(&recoveryAudits))
	if terminal {
		require.Equal(t, 1, recoveryAudits)
	} else {
		require.Zero(t, recoveryAudits)
	}
}

func TestB115SameTargetKeepsStoredTerminalAliasWithoutCascade(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Root")
	c.success(t, "task", "create", "E01", "F01", "Dependent")
	c.success(t, "task", "link", "T-E01-F01-002", "--depends-on", "T-E01-F01-001")
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b115AliasTaskWorkflow)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`UPDATE tasks SET status='legacy_done' WHERE key='T-E01-F01-001'`)
	require.NoError(t, err)
	var before int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&before))
	out := c.success(t, "status", "set", "T-E01-F01-001", "completed", "--force")
	var result struct {
		Status  string `json:"status"`
		Changed bool   `json:"changed"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.Equal(t, "legacy_done", result.Status)
	require.False(t, result.Changed)
	var status string
	var reason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&status))
	require.Equal(t, "legacy_done", status)
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F01-002'`).Scan(&status, &reason))
	require.Equal(t, "draft", status)
	require.False(t, reason.Valid)
	var after int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&after))
	require.Equal(t, before, after)
}
