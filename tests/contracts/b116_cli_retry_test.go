package contracts

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestB116CLISharedTargetFailRetriesWithConfiguredModel(t *testing.T) {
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
	path := filepath.Join(f.project, "shark-data", "workflow", "task.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	before, tail, ok := strings.Cut(string(raw), "  development:\n")
	require.True(t, ok)
	changed := strings.Replace(tail, "      fail: draft", "      fail: development", 1)
	require.NotEqual(t, tail, changed)
	require.NoError(t, os.WriteFile(path, []byte(before+"  development:\n"+changed), 0600))
	script := "#!/bin/sh\nset -eu\nwhile [ \"$#\" -gt 0 ]; do if [ \"$1\" = --model ]; then shift; printf '%s\\n' \"$1\" >> \"$B116_MODEL\"; fi; shift; done\nprintf 'call\\n' >> \"$B116_CALLS\"\ncase $(wc -l < \"$B116_CALLS\") in\n1) printf 'RECOMMENDED OUTCOME: fail\\n';;\n2) printf 'RECOMMENDED OUTCOME: pass\\n';;\n*) exit 88;;\nesac\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.workerDir, "claude"), []byte(script), 0700))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "E01-F01-001", "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err = cmd.Output()
	require.NoError(t, err, "stderr: %s", stderrB116(err))
	var result struct {
		Outcome     string `json:"outcome"`
		FinalStatus string `json:"final_status"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.Equal(t, "completed", result.Outcome, string(out))
	require.Equal(t, "completed", result.FinalStatus)
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\ncall\n", string(calls))
	models, err := os.ReadFile(filepath.Join(f.workerDir, "model"))
	require.NoError(t, err)
	require.Equal(t, "sonnet\nsonnet\n", string(models))
}
