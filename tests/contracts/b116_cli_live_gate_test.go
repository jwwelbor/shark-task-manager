package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestB116CLIStructuredHoldAppliesRealTaskKickback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = repo
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	for _, role := range []string{"hold", "blocked"} {
		t.Run(role, func(t *testing.T) { runB116LiveGate(t, binary, role) })
	}
}

func runB116LiveGate(t *testing.T, binary, role string) {
	t.Helper()
	f := newB116CLIFixture(t, binary, "spawn_agent", "unused")
	f.shark(t, "task", "create", "E01-F01", "Rework target")
	f.shark(t, "status", "set", "E01-F01-002", "development", "--force", "--reason", "fixture setup")
	configureB116LiveGate(t, f, role)
	envelope := `{"kind":"final","recommended_outcome":"park","evidence":[{"kind":"test","pointer":"proof.txt","summary":"proof"}],"gate_result":{"schema_version":1,"summary":"hold with task rework","kickbacks":[{"entity_key":"T-E01-F01-002","target_status":"draft","reason":"repair child"}]}}`
	t.Setenv("B116_REPLY", envelope)
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	defer db.Close()
	var before int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002')`).Scan(&before))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "E01-F01-001", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	require.NoError(t, err, "stderr: %s", stderrB116(err))
	var result struct {
		Outcome     string `json:"outcome"`
		FinalStatus string `json:"final_status"`
		Stages      []struct {
			GateStatus struct {
				RunID string `json:"run_id"`
			} `json:"gate_status"`
		} `json:"stages"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "paused", result.Outcome, string(out))
	require.Equal(t, "development", result.FinalStatus)
	requireB116CLIStatus(t, f, "E01-F01-001", "development")
	requireB116CLIStatus(t, f, "E01-F01-002", "draft")
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
	require.NotEmpty(t, result.Stages)
	require.NotEmpty(t, result.Stages[0].GateStatus.RunID)
	verifyB116LiveGateReplay(t, f, db, result.Stages[0].GateStatus.RunID, envelope, before)

}
func configureB116LiveGate(t *testing.T, f b116CLIFixture, role string) {
	t.Helper()
	path := filepath.Join(f.project, "shark-data", "workflow", "task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	before, tail, ok := strings.Cut(string(data), "  development:\n")
	require.True(t, ok)
	section, after, ok := strings.Cut(tail, "  draft:\n")
	require.True(t, ok)
	old := "    outcomes:\n      blocked: development\n      fail: draft\n      on_hold: on_hold\n      pass: completed\n    rework_outcomes:\n      fail: development\n"
	replacement := "    result_contract: gate_result_v1\n    outcomes:\n      park: development\n      pass: completed\n    outcome_roles:\n      park: " + role + "\n      pass: success\n    rework_outcomes:\n      fail: development\n      park: draft\n"
	require.Contains(t, section, old)
	section = strings.Replace(section, old, replacement, 1)
	require.NoError(t, os.WriteFile(path, []byte(before+"  development:\n"+section+"  draft:\n"+after), 0600))
}

func verifyB116LiveGateReplay(t *testing.T, f b116CLIFixture, db *sql.DB, runID, envelope string, before int) {
	t.Helper()
	var count int
	var reason string
	query := `SELECT count(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002')`
	require.NoError(t, db.QueryRow(query).Scan(&count))
	require.Equal(t, before+1, count)
	require.NoError(t, db.QueryRow(`SELECT coalesce(rejection_reason,'') FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') ORDER BY id DESC LIMIT 1`).Scan(&reason))
	require.Contains(t, reason, "repair child")
	require.Contains(t, reason, "gatepersist:sub=")
	runDir := filepath.Join(f.project, ".shark", "runs", runID)
	accepted, err := os.ReadFile(filepath.Join(runDir, "result.json"))
	require.NoError(t, err)
	require.Equal(t, envelope, string(accepted))
	state, exists, err := gaterun.LoadOperationState(runDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
	require.Equal(t, gaterun.RetirementRetired, state.RetirementState)
	var active int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_claims WHERE entity_key IN ('T-E01-F01-001','E01-F01-001')`).Scan(&active))
	require.Zero(t, active)
	f.shark(t, "claim", "T-E01-F01-001", "--session", "resume-session")
	f.shark(t, "run", "E01-F01-001", "--resume-run", runID, "--session", "resume-session")
	require.NoError(t, db.QueryRow(query).Scan(&count))
	require.Equal(t, before+1, count, "replay must not repeat task rework")
	after, exists, err := gaterun.LoadOperationState(runDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, state.CompletedSuboperationIDs, after.CompletedSuboperationIDs)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_claims WHERE entity_key IN ('T-E01-F01-001','E01-F01-001')`).Scan(&active))
	require.Zero(t, active, "replay releases its authorized session")
	retained, err := os.ReadFile(filepath.Join(runDir, "result.json"))
	require.NoError(t, err)
	require.Equal(t, accepted, retained)
	requireB116CLIStatus(t, f, "E01-F01-001", "development")
	requireB116CLIStatus(t, f, "E01-F01-002", "draft")
}
