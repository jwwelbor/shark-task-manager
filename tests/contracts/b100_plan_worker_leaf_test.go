package contracts

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

const b100PlanWorkerWorkflow = `version: "1.0"
start: working
steps:
  working: {phase: execution, action: advance_status, outcomes: {pass: design}}
  design:
    phase: specification
    action: spawn_agent
    agent: developer
    provider: codex
    model: gpt-6.2-sol
    prompt: "Work the {status} step"
    result_contract: gate_result_v1
    outcomes: {pass: completed, fail: working}
    outcome_roles: {pass: success, fail: route_rework}
  completed: {phase: done, action: archive, terminal: true}
`

func TestB100PlanWorkerLeafUsesVirtualStatusAndContract(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b100PlanWorkerWorkflow, "working")
	before := c.historyFor(t, "E01-F01")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeNotes, beforeGuard int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&beforeNotes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&beforeGuard))
	out, stderr, err := c.command(t, "plan", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	var result struct {
		Status   string            `json:"status"`
		Provider string            `json:"provider"`
		Model    string            `json:"model"`
		Prompt   string            `json:"prompt"`
		SHA      string            `json:"prompt_sha256"`
		Bytes    int               `json:"prompt_bytes"`
		Contract string            `json:"result_contract"`
		Roles    map[string]string `json:"outcome_roles"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "design", result.Status)
	require.Equal(t, "codex", result.Provider)
	require.Equal(t, "gpt-6.2-sol", result.Model)
	require.Contains(t, result.Prompt, "Work the design step")
	sum := sha256.Sum256([]byte(result.Prompt))
	require.Equal(t, hex.EncodeToString(sum[:]), result.SHA)
	require.Equal(t, len([]byte(result.Prompt)), result.Bytes)
	require.Equal(t, "gate_result_v1", result.Contract)
	require.Equal(t, map[string]string{"pass": "success", "fail": "route_rework"}, result.Roles)
	c.requireFeatureStatus(t, "working")
	require.Equal(t, before, c.historyFor(t, "E01-F01"))
	var notes, guard int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&guard))
	require.Equal(t, beforeNotes, notes)
	require.Equal(t, beforeGuard, guard)
}
