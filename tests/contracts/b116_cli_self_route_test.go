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

// TestB116CLISelfRoute runs a real CLI and database with a bounded local worker.
func TestB116CLISelfRoute(t *testing.T) {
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
	for _, action := range []string{"spawn_agent", "check_or_resume"} {
		for _, reply := range []string{"RECOMMENDED OUTCOME: blocked", "no outcome line"} {
			t.Run(action+"/"+reply, func(t *testing.T) { runB116CLI(t, binary, action, reply) })
		}
	}
}

type b116CLIFixture struct{ project, db, binary, workerDir, count string }

func newB116CLIFixture(t *testing.T, binary, action, reply string) b116CLIFixture {
	t.Helper()
	f := b116CLIFixture{project: t.TempDir(), binary: binary, workerDir: t.TempDir()}
	f.db = filepath.Join(f.project, "fixture.db")
	f.count = filepath.Join(f.workerDir, "calls")
	initCC044Baseline(t, f.project)
	for _, args := range [][]string{{"admin", "init", "--non-interactive"}, {"admin", "install-shark-data"}, {"epic", "create", "Fixture"}, {"feature", "create", "E01", "Fixture"}, {"task", "create", "E01-F01", "Fixture"}} {
		f.shark(t, args...)
	}
	path := filepath.Join(f.project, "shark-data", "workflow", "task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	before, tail, ok := strings.Cut(text, "  development:\n")
	require.True(t, ok)
	tail = strings.Replace(tail, "      blocked: blocked", "      blocked: development", 1)
	tail = strings.Replace(tail, "    action: spawn_agent", "    action: "+action, 1)
	require.NoError(t, os.WriteFile(path, []byte(before+"  development:\n"+tail), 0600))
	f.shark(t, "status", "set", "E01-F01-001", "development", "--force", "--reason", "fixture setup")
	script := "#!/bin/sh\nset -eu\nwhile [ \"$#\" -gt 0 ]; do if [ \"$1\" = --model ]; then shift; printf \"%s\\n\" \"$1\" > \"$B116_MODEL\"; fi; shift; done\nprintf 'call\\n' >> \"$B116_CALLS\"\n[ \"$(wc -l < \"$B116_CALLS\")\" -eq 1 ] || exit 88\nprintf '%s\\n' \"$B116_REPLY\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.workerDir, "claude"), []byte(script), 0700))
	t.Setenv("B116_CALLS", f.count)
	t.Setenv("B116_REPLY", reply)
	t.Setenv("B116_MODEL", filepath.Join(f.workerDir, "model"))
	return f
}
func (f b116CLIFixture) shark(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(f.binary, append(args, "--db", f.db, "--json")...)
	cmd.Dir = f.project
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return out
}
func runB116CLI(t *testing.T, binary, action, reply string) {
	t.Helper()
	f := newB116CLIFixture(t, binary, action, reply)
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
	require.Equal(t, "paused", result.Outcome, string(out))
	require.Equal(t, "development", result.FinalStatus)
	calls, err := os.ReadFile(f.count)
	require.NoError(t, err)
	require.Equal(t, "call\n", string(calls))
	model, err := os.ReadFile(filepath.Join(f.workerDir, "model"))
	require.NoError(t, err)
	require.Equal(t, "sonnet\n", string(model))
	var entity struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark(t, "get", "E01-F01-001"), &entity))
	require.Equal(t, "development", entity.Status)
}
func stderrB116(err error) string {
	if exit, ok := err.(*exec.ExitError); ok {
		return string(exit.Stderr)
	}
	return ""
}
