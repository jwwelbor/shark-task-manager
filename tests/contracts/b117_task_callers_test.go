package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

func TestB117C04OrdinaryCallersRejectBeforeWritesOrDispatch(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	prerequisite := p.task()
	fakeBin := t.TempDir()
	// Only a fixture executable is available to the dispatcher.
	marker := filepath.Join(fakeBin, "invoked")
	require.NoError(t, os.WriteFile(filepath.Join(fakeBin, "claude"), []byte("#!/bin/sh\nprintf called > \"$B117_MARKER\"\n"), 0o700))
	db := p.database()
	_, err := db.Exec(`CREATE TABLE b117_claim_attempts (entity_key TEXT);
		CREATE TRIGGER b117_count_claims AFTER INSERT ON entity_claims BEGIN
		  INSERT INTO b117_claim_attempts VALUES(new.entity_key);
		END;`)
	require.NoError(t, err)

	for _, tc := range []struct {
		name, cause string
	}{
		{"unmet prerequisite", "dependency not met"},
		{"failed prerequisite read", "invalid depends_on JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := p.in(t)
			key := b117Dependent(p, prerequisite)
			if tc.name == "failed prerequisite read" {
				_, err := db.Exec("UPDATE tasks SET depends_on = '[' WHERE key = ?", key)
				require.NoError(t, err)
			}
			b117CheckOrdinaryCallers(t, p, key, tc.cause)
			result := p.exec([]string{"PATH=" + fakeBin, "B117_MARKER=" + marker}, "", "run", key, "--json")
			require.Equal(t, 1, result.code, result.out)
			require.Contains(t, result.out, tc.cause)
			require.NoFileExists(t, marker)
			var claims int
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM b117_claim_attempts WHERE entity_key = ?", key).Scan(&claims))
			require.Zero(t, claims)
			b117AssertNoWrites(p, key, "draft")
		})
	}
	b117witness.Record(t, "C04.OrdinaryCallersRejectBeforeWritesOrDispatch")
}

func b117CheckOrdinaryCallers(t *testing.T, p *b091Project, key, cause string) {
	t.Helper()
	for _, command := range [][]string{{"status", "advance"}, {"status", "transitions"}, {"next"}, {"plan"}} {
		args := append(command, key, "--json")
		result := p.fails(1, []string{cause}, args...)
		require.NotContains(t, result.json, "\"available_transitions\"")
		require.NotContains(t, result.json, "\"prompt\"")
	}
}

func TestB117C04KeyedResponsesPreserveTaskResultContract(t *testing.T) {
	for _, structured := range []bool{false, true} {
		mode := "legacy"
		if structured {
			mode = "gate_result_v1"
		}
		t.Run(mode, func(t *testing.T) {
			p := newB091Project(t, b091Binary(t))
			b117InstallTaskResultContract(p, structured)
			prerequisite := p.task()
			key := b117Dependent(p, prerequisite)
			p.place(prerequisite, "completed")
			p.place(key, "development")
			for _, command := range []string{"next", "plan"} {
				t.Run(command, func(t *testing.T) {
					b117AssertKeyedResult(p.in(t), key, command, mode)
				})
			}
		})
	}
	b117witness.Record(t, "C04.KeyedResponsesPreserveTaskResultContract")
}

func b117InstallTaskResultContract(p *b091Project, structured bool) {
	p.t.Helper()
	directory := filepath.Join(p.dir, "workflow")
	require.NoError(p.t, os.MkdirAll(directory, 0o700))
	original, err := os.ReadFile(filepath.Join("..", "..", "internal", "sharkdata", "default_data", "workflow", "task.yaml"))
	require.NoError(p.t, err)
	const route = "      pass: completed\n"
	require.Equal(p.t, 1, strings.Count(string(original), route))
	updated := route + "      verified: completed\n"
	if structured {
		updated += "    result_contract: gate_result_v1\n    outcome_roles:\n      pass: success\n      fail: route_rework\n      blocked: blocked\n      on_hold: hold\n      verified: success\n"
	}
	path := filepath.Join(directory, "task.yaml")
	require.NoError(p.t, os.WriteFile(path, []byte(strings.Replace(string(original), route, updated, 1)), 0o600))
	p.config(map[string]any{"workflow_config": directory})
}

func b117AssertKeyedResult(p *b091Project, key, command, mode string) {
	p.t.Helper()
	body := p.decode(p.ok(command, key, "--json"))
	require.Equal(p.t, key, body["entity_key"])
	require.Equal(p.t, "development", body["status"])
	require.Equal(p.t, "spawn_agent", body["action"])
	require.Equal(p.t, "anthropic", body["provider"])
	require.Equal(p.t, "sonnet", body["model"])
	require.Equal(p.t, "high", body["effort"])
	require.Equal(p.t, mode, body["result_contract"])
	if mode == "legacy" {
		require.NotContains(p.t, body, "outcome_roles")
	} else {
		require.Equal(p.t, map[string]any{
			"pass": "success", "fail": "route_rework", "blocked": "blocked", "on_hold": "hold", "verified": "success",
		}, body["outcome_roles"])
	}
}

func TestB117C06DirectCLITransitionsKeepOrdinarySemantics(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	prerequisite := p.task()
	for _, tc := range []struct {
		command         []string
		status, changed string
	}{
		{[]string{"status", "set"}, "status", "changed"},
		{[]string{"task", "set-status"}, "to_status", "transitioned"},
	} {
		t.Run(strings.Join(tc.command, " "), func(t *testing.T) {
			p := p.in(t)
			key := b117Dependent(p, prerequisite)
			args := append(tc.command, key, "development", "--json")
			result := p.decode(p.ok(args...))
			require.Equal(t, "development", result[tc.status])
			require.Equal(t, true, result[tc.changed])
			require.Equal(t, "development", p.status(key))
			action, ok := result["orchestrator_action"].(map[string]any)
			require.True(t, ok, "%v", result)
			require.Equal(t, "anthropic", action["provider"])
			require.Equal(t, "sonnet", action["model"])
			require.Equal(t, "high", action["effort"])
			require.Contains(t, action["instruction"], key)
		})
	}
	b117witness.Record(t, "C06.DirectCLITransitionsKeepOrdinarySemantics")
}
