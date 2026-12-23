package contracts

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB115TaskCommandsReportAmbiguousHoldWithoutSuccess(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F02", "Dependent")
	c.success(t, "task", "link", "T-E01-F02-001", "--depends-on", "T-E01-F01-001")
	wf := strings.Replace(b115AmbiguousCompletionWorkflow, "shipped: {phase: done, progress_weight: 1.0, action: archive, terminal: true}", "shipped: {phase: done, progress_weight: 1.0, action: archive, terminal: true, outcomes: {pass: completed}}", 1)
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", wf)
	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","database":{"backend":"sqlite","url":"fixture.db"}}`)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='shipped' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	var before int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&before))
	for _, command := range [][]string{
		{"status", "set", "T-E01-F01-001", "completed", "--force", "--reason=fixture"},
		{"task", "set-status", "T-E01-F01-001", "completed", "--force", "--notes=fixture"},
	} {
		t.Run(strings.Join(command[:2], "_"), func(t *testing.T) {
			out, stderr, err := c.command(t, command...)
			require.Error(t, err, "%s %s", out, stderr)
			text := string(out) + stderr
			require.Contains(t, text, "hold_one")
			require.Contains(t, text, "hold_two")
			require.Contains(t, text, "primary")
			var body map[string]any
			require.NoError(t, json.Unmarshal(out, &body), "%s %s", out, stderr)
			require.Equal(t, true, body["error"])
			require.NotContains(t, body, "transitioned")
			require.NotContains(t, body, "changed")
		})
	}
	assertB115TerminalCommandsDoNotTransition(t, c)
	var status string
	var after int
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&status))
	require.Equal(t, "shipped", status)
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F02-001'").Scan(&status))
	require.Equal(t, "draft", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history").Scan(&after))
	require.Equal(t, before, after)
}

func assertB115TerminalCommandsDoNotTransition(t *testing.T, c b119CLI) {
	t.Helper()
	out, stderr, err := c.command(t, "task", "next-status", "T-E01-F01-001", "--status=completed", "--force", "--reason=fixture")
	require.NoError(t, err, "%s %s", out, stderr)
	var preview struct {
		Transitioned bool   `json:"transitioned"`
		Message      string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(out, &preview), string(out))
	require.False(t, preview.Transitioned)
	require.Contains(t, preview.Message, "terminal status")
	out, stderr, err = c.command(t, "status", "advance", "T-E01-F01-001")
	require.NoError(t, err, "%s %s", out, stderr)
	var advance struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(out, &advance), string(out))
	require.Contains(t, advance.Message, "terminal status")
}
