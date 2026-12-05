package contracts

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB100PlanBugAdmissionFailsWithoutWrites(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "bug", "create", "Plan admission fixture")
	c.success(t, "status", "set", "B001", "plan_review", "--force", "--reason=fixture")
	path := filepath.Join(c.dir, "shark-data/workflow/bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	start := strings.Index(text, "  plan_review:\n")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(text[start:], "\n  research:\n")
	require.Greater(t, end, 0)
	end += start
	step := text[start:end]
	require.Contains(t, step, "action: spawn_agent")
	step = strings.Replace(step, "action: spawn_agent", "action: advance_status", 1)
	step = strings.Replace(step, "    agent: tech-lead\n", "", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:start]+step+text[end:]), 0o600))
	before := c.historyFor(t, "B001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeLedger int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&beforeLedger))
	out, stderr, err := c.command(t, "plan", "B001")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "a validated gate result is required")
	require.Equal(t, before, c.historyFor(t, "B001"))
	var status string
	var afterLedger int
	require.NoError(t, db.QueryRow("SELECT status FROM bugs WHERE key='B001'").Scan(&status))
	require.Equal(t, "plan_review", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&afterLedger))
	require.Equal(t, beforeLedger, afterLedger)

	// Remove the admission contract while keeping the same pass route and source.
	roleIndex := strings.Index(step, "\n    outcome_roles:")
	require.Greater(t, roleIndex, 0)
	ungated := strings.Replace(step[:roleIndex], "    result_contract: gate_result_v1\n", "", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:start]+ungated+text[end:]), 0o600))
	out, stderr, err = c.command(t, "plan", "B001")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out), `"status": "development"`)
	require.Equal(t, before, c.historyFor(t, "B001"))
	require.NoError(t, db.QueryRow("SELECT status FROM bugs WHERE key='B001'").Scan(&status))
	require.Equal(t, "plan_review", status)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&afterLedger))
	require.Equal(t, beforeLedger, afterLedger)
}
