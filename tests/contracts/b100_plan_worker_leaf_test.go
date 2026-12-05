package contracts

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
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

const b100ParkedWorkerWorkflow = `version: "1.0"
start: working
steps:
  alpha: {phase: execution, action: pause, outcomes: {pass: completed}}
  working:
    phase: execution
    action: spawn_agent
    agent: developer
    provider: codex
    model: gpt-6.2-sol
    prompt: "Work the {status} step"
    result_contract: gate_result_v1
    outcomes: {pass: completed, blocked: on_hold}
    outcome_roles: {pass: success, blocked: hold}
  on_hold: {phase: paused, parking: true, action: cascade, outcomes: {pass: working}}
  completed: {phase: done, action: archive, terminal: true}
`

func TestB100PlanParkedWorkerLeafUsesHistoryAndContract(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b100ParkedWorkerWorkflow, "working")
	c.success(t, "task", "create", "E01", "F01", "Finished child")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	c.success(t, "status", "set", "E01-F01", "on_hold", "--reason=fixture")
	before := c.historyFor(t, "E01-F01")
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
	require.Equal(t, "working", result.Status)
	require.Equal(t, "codex", result.Provider)
	require.Equal(t, "gpt-6.2-sol", result.Model)
	require.Contains(t, result.Prompt, "Work the working step")
	sum := sha256.Sum256([]byte(result.Prompt))
	require.Equal(t, hex.EncodeToString(sum[:]), result.SHA)
	require.Equal(t, len([]byte(result.Prompt)), result.Bytes)
	require.Equal(t, "gate_result_v1", result.Contract)
	require.Equal(t, map[string]string{"pass": "success", "blocked": "hold"}, result.Roles)
	c.requireFeatureStatus(t, "on_hold")
	require.Equal(t, before, c.historyFor(t, "E01-F01"))
	var notes, guard int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes").Scan(&notes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&guard))
	require.Equal(t, beforeNotes, notes)
	require.Equal(t, beforeGuard, guard)
}

// Exercise the recursive keyed-next worker response, including options that
// are not present in the existing read-only plan fixtures.
func TestB100NextRecursiveWorkerPreservesDispatchMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, provider, model, effort string
		optIn                         bool
		wantEffort                    string
	}{
		{"codex_opt_in", "codex", "literal-codex-model", "HiGh", true, "HiGh"},
		{"codex_default", "codex", "literal-codex-model", "HiGh", false, "high"},
		{"anthropic_opt_in", "anthropic", "literal-anthropic-model", "HiGh", true, "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workflow := strings.Replace(b100PlanWorkerWorkflow, "provider: codex\n    model: gpt-6.2-sol", "provider: "+tc.provider+"\n    model: "+tc.model+"\n    effort: "+tc.effort, 1)
			require.NotEqual(t, b100PlanWorkerWorkflow, workflow)
			c := newB119CLIWithStatus(t, b119RecordingCLI(t), workflow, "working")
			args := []string{"next", "E01-F01", "--harness=codex", "--harness-version=1.2.3", "--harness-model=literal-harness-model"}
			if tc.optIn {
				args = append(args, "--benchmark-catalog-effort")
			}
			out, stderr, err := c.command(t, args...)
			require.NoError(t, err, "%s %s", out, stderr)
			var got struct {
				Status         string            `json:"status"`
				Provider       string            `json:"provider"`
				Model          string            `json:"model"`
				Effort         string            `json:"effort"`
				Harness        string            `json:"harness"`
				HarnessVersion string            `json:"harness_version"`
				HarnessModel   string            `json:"harness_model"`
				Contract       string            `json:"result_contract"`
				Roles          map[string]string `json:"outcome_roles"`
			}
			require.NoError(t, json.Unmarshal(out, &got), string(out))
			require.Equal(t, "design", got.Status)
			require.Equal(t, tc.provider, got.Provider)
			require.Equal(t, tc.model, got.Model)
			require.Equal(t, tc.wantEffort, got.Effort)
			require.Equal(t, "codex", got.Harness)
			require.Equal(t, "1.2.3", got.HarnessVersion)
			require.Equal(t, "literal-harness-model", got.HarnessModel)
			require.Equal(t, "gate_result_v1", got.Contract)
			require.Equal(t, map[string]string{"pass": "success", "fail": "route_rework"}, got.Roles)
		})
	}
}

func TestB100PlanWorkerLeavesPreserveEffortAndHarness(t *testing.T) {
	for _, parked := range []bool{false, true} {
		t.Run(fmt.Sprintf("parked=%t", parked), func(t *testing.T) {
			source := b100PlanWorkerWorkflow
			if parked {
				source = b100ParkedWorkerWorkflow
			}
			wf := strings.Replace(source, "model: gpt-6.2-sol\n", "model: gpt-6.2-sol\n    effort: HiGh\n", 1)
			require.NotEqual(t, source, wf)
			c := newB119CLIWithStatus(t, b119RecordingCLI(t), wf, "working")
			if parked {
				c.success(t, "task", "create", "E01", "F01", "Finished child")
				db, err := sql.Open("sqlite", c.dbPath)
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
				require.NoError(t, err)
				c.success(t, "status", "set", "E01-F01", "on_hold", "--reason=fixture")
			}
			before := c.historyFor(t, "E01-F01")
			t.Setenv("SHARK_HARNESS", "codex")
			t.Setenv("SHARK_HARNESS_VERSION", "1.2.3")
			t.Setenv("SHARK_HARNESS_MODEL", "literal-harness-model")
			out, stderr, err := c.command(t, "plan", "E01-F01")
			require.NoError(t, err, "%s %s", out, stderr)
			var got struct {
				Status         string `json:"status"`
				Provider       string `json:"provider"`
				Model          string `json:"model"`
				Effort         string `json:"effort"`
				Harness        string `json:"harness"`
				HarnessVersion string `json:"harness_version"`
				HarnessModel   string `json:"harness_model"`
			}
			require.NoError(t, json.Unmarshal(out, &got), string(out))
			expectedStatus := "design"
			if parked {
				expectedStatus = "working"
			}
			require.Equal(t, expectedStatus, got.Status)
			require.Equal(t, "codex", got.Provider)
			require.Equal(t, "gpt-6.2-sol", got.Model)
			require.Equal(t, "high", got.Effort)
			require.Equal(t, "codex", got.Harness)
			require.Equal(t, "1.2.3", got.HarnessVersion)
			require.Equal(t, "literal-harness-model", got.HarnessModel)
			require.Equal(t, before, c.historyFor(t, "E01-F01"))
		})
	}
}

func TestB100NextCascadeWorkerUsesSelectedStepContract(t *testing.T) {
	for _, tc := range []struct {
		name, provider, model string
		optIn                 bool
		wantEffort            string
	}{
		{"codex_opt_in", "codex", "literal-codex-model", true, "HiGh"},
		{"codex_default", "codex", "literal-codex-model", false, "high"},
		{"anthropic_opt_in", "anthropic", "literal-anthropic-model", true, "high"},
	} {
		for _, structured := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/structured=%t", tc.name, structured), func(t *testing.T) {
				c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
				c.success(t, "task", "create", "E01", "F01", "Worker")
				taskWorkflow := strings.Replace(b100PlanWorkerWorkflow, "provider: codex\n    model: gpt-6.2-sol", "provider: "+tc.provider+"\n    model: "+tc.model+"\n    effort: HiGh", 1)
				require.NotEqual(t, b100PlanWorkerWorkflow, taskWorkflow)
				if !structured {
					taskWorkflow = strings.Replace(taskWorkflow, "    result_contract: gate_result_v1\n", "", 1)
					taskWorkflow = strings.Replace(taskWorkflow, "    outcome_roles: {pass: success, fail: route_rework}\n", "", 1)
				}
				b119Write(t, c.dir, "shark-data/workflow/task.yaml", taskWorkflow)
				db, err := sql.Open("sqlite", c.dbPath)
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				_, err = db.Exec(`UPDATE tasks SET status='working' WHERE key='T-E01-F01-001'`)
				require.NoError(t, err)
				args := []string{"next", "E01-F01", "--harness=codex", "--harness-version=1.2.3", "--harness-model=literal-harness-model"}
				if tc.optIn {
					args = append(args, "--benchmark-catalog-effort")
				}
				out, stderr, err := c.command(t, args...)
				require.NoError(t, err, "%s %s", out, stderr)
				b100AssertCascadeWorker(t, out, tc.provider, tc.model, tc.wantEffort, structured)
			})
		}
	}
}

func b100AssertCascadeWorker(t *testing.T, out []byte, provider, model, wantEffort string, structured bool) {
	t.Helper()
	var got struct {
		Key            string            `json:"entity_key"`
		Status         string            `json:"status"`
		Provider       string            `json:"provider"`
		Model          string            `json:"model"`
		Effort         string            `json:"effort"`
		Harness        string            `json:"harness"`
		HarnessVersion string            `json:"harness_version"`
		HarnessModel   string            `json:"harness_model"`
		Contract       string            `json:"result_contract"`
		Roles          map[string]string `json:"outcome_roles"`
	}
	require.NoError(t, json.Unmarshal(out, &got), string(out))
	require.Equal(t, "T-E01-F01-001", got.Key)
	require.Equal(t, "design", got.Status)
	require.Equal(t, provider, got.Provider)
	require.Equal(t, model, got.Model)
	require.Equal(t, wantEffort, got.Effort)
	require.Equal(t, "codex", got.Harness)
	require.Equal(t, "1.2.3", got.HarnessVersion)
	require.Equal(t, "literal-harness-model", got.HarnessModel)
	if structured {
		require.Equal(t, "gate_result_v1", got.Contract)
		require.Equal(t, map[string]string{"pass": "success", "fail": "route_rework"}, got.Roles)
	} else {
		require.Equal(t, "legacy", got.Contract)
		require.Empty(t, got.Roles)
	}
}
