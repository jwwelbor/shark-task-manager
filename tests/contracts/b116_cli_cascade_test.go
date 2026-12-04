package contracts

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestB116CLICascadeHeldChildDoesNotPreventSibling uses the production CLI,
// database and child-run wiring with a deterministic local provider.
func TestB116CLICascadeHeldChildDoesNotPreventSibling(t *testing.T) {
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
	f := newB116CLIFixture(t, binary, "check_or_resume", "unused")
	f.shark(t, "task", "create", "E01-F01", "Second fixture")
	f.shark(t, "status", "set", "E01-F01-002", "development", "--force", "--reason", "fixture setup")
	f.shark(t, "status", "set", "E01-F01", "active", "--force", "--reason", "fixture setup")
	script := "#!/bin/sh\nset -eu\nwhile [ \"$#\" -gt 0 ]; do if [ \"$1\" = --model ]; then shift; printf \"%s\\n\" \"$1\" >> \"$B116_MODEL\"; fi; shift; done\nprintf 'call\\n' >> \"$B116_CALLS\"\ncase $(wc -l < \"$B116_CALLS\") in\n1) printf 'RECOMMENDED OUTCOME: blocked\\n';;\n2) printf 'RECOMMENDED OUTCOME: pass\\n';;\n*) exit 88;;\nesac\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.workerDir, "claude"), []byte(script), 0700))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "E01-F01", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err = cmd.Output()
	require.NoError(t, err, "stderr: %s", stderrB116(err))
	var result struct {
		Outcome     string `json:"outcome"`
		FinalStatus string `json:"final_status"`
		Stages      []struct {
			EntityKey string `json:"entity_key"`
		} `json:"stages"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "paused", result.Outcome, string(out))
	require.Equal(t, "active", result.FinalStatus, string(out))
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\ncall\n", string(calls))
	models, err := os.ReadFile(filepath.Join(f.workerDir, "model"))
	require.NoError(t, err)
	require.Equal(t, "sonnet\nsonnet\n", string(models))
	stages := map[string]int{}
	for _, s := range result.Stages {
		stages[s.EntityKey]++
	}
	require.Equal(t, 1, stages["T-E01-F01-001"], string(out))
	require.Equal(t, 1, stages["T-E01-F01-002"], string(out))
	requireB116CLIStatus(t, f, "E01-F01-001", "development")
	requireB116CLIStatus(t, f, "E01-F01-002", "completed")
}
func requireB116CLIStatus(t *testing.T, f b116CLIFixture, key, want string) {
	t.Helper()
	var entity struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark(t, "get", key), &entity))
	require.Equal(t, want, entity.Status)
}
