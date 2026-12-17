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

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestB116CLIStructuredHoldReportsCanonicalStatus(t *testing.T) {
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
	for _, tc := range []struct{ name, stored, target string }{{"case", "development", "DEVELOPMENT"}, {"alias", "legacy_development", "development"}} {
		t.Run(tc.name, func(t *testing.T) { runB116StoredStatus(t, binary, tc.stored, tc.target) })
	}
}
func runB116StoredStatus(t *testing.T, binary, stored, target string) {
	t.Helper()
	f := newB116CLIFixture(t, binary, "spawn_agent", "unused")
	configureB116LiveGate(t, f, "hold")
	path := filepath.Join(f.project, "shark-data", "workflow", "task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	raw := strings.Replace(string(data), "  development:\n", "  development:\n    aliases: [legacy_development]\n", 1)
	raw = strings.Replace(raw, "      park: development\n", "      park: "+target+"\n", 1)
	require.NoError(t, os.WriteFile(path, []byte(raw), 0600))
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`UPDATE tasks SET status=? WHERE key='T-E01-F01-001'`, stored)
	require.NoError(t, err)
	t.Setenv("B116_REPLY", `{"kind":"final","recommended_outcome":"park","evidence":[],"gate_result":{"schema_version":1,"summary":"held","no_kickback_reason":"waiting"}}`)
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
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	var actual string
	require.NoError(t, db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-001'`).Scan(&actual))
	require.Equal(t, stored, actual)
	require.Equal(t, "paused", result.Outcome, string(out))
	require.Equal(t, "development", result.FinalStatus, string(out))
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
}

func TestB116CLIStandaloneGateOutputsCanonicalStatus(t *testing.T) {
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
	f := newB116CLIFixture(t, binary, "spawn_agent", "unused")
	configureB116LiveGate(t, f, "hold")
	path := filepath.Join(f.project, "shark-data", "workflow", "task.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	raw = []byte(strings.Replace(string(raw), "      park: development\n", "      park: DEVELOPMENT\n", 1))
	require.NoError(t, os.WriteFile(path, raw, 0600))
	resultPath := filepath.Join(f.project, "result.json")
	require.NoError(t, os.WriteFile(resultPath, []byte(`{"kind":"final","recommended_outcome":"park","evidence":[],"gate_result":{"schema_version":1,"summary":"held","no_kickback_reason":"waiting"}}`), 0600))
	f.shark(t, "claim", "T-E01-F01-001", "--session", "standalone-session")
	applied := f.shark(t, "run", "E01-F01-001", "--apply-result", resultPath, "--run-id", "b116-standalone", "--session", "standalone-session")
	var result struct {
		ToStatus string `json:"to_status"`
	}
	require.NoError(t, json.Unmarshal(applied, &result), string(applied))
	require.Equal(t, "development", result.ToStatus, string(applied))
	replayed := f.shark(t, "run", "E01-F01-001", "--apply-result", resultPath, "--run-id", "b116-standalone", "--session", "standalone-session")
	require.NoError(t, json.Unmarshal(replayed, &result), string(replayed))
	require.Equal(t, "development", result.ToStatus, string(replayed))
	requireB116CLIStatus(t, f, "E01-F01-001", "development")
}
