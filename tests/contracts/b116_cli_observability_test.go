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

func TestB116CLIHeldRunEmitsOrderedEventsAndEnd(t *testing.T) {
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
	for _, tc := range []struct {
		name, reply string
		warnings    int
	}{{"explicit", "RECOMMENDED OUTCOME: blocked", 0}, {"defaulted", "no outcome line", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB116CLIFixture(t, binary, "spawn_agent", tc.reply)
			path := filepath.Join(f.project, ".sharkconfig.json")
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var cfg map[string]any
			require.NoError(t, json.Unmarshal(data, &cfg))
			cfg["observability"] = map[string]any{"enabled": true, "log_file": "run-events.jsonl", "log_format": "json", "capture_agent_transcripts": true}
			data, err = json.Marshal(cfg)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, data, 0600))
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "run", "E01-F01-001", "--db", f.db, "--json")
			cmd.Dir = f.project
			cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.Output()
			require.NoError(t, err, "stderr: %s", stderrB116(err))
			var result struct {
				Outcome string `json:"outcome"`
			}
			require.NoError(t, json.Unmarshal(out, &result))
			require.Equal(t, "paused", result.Outcome)
			verifyB116CLIEvents(t, f, tc.reply, tc.warnings)
		})
	}
}
func verifyB116CLIEvents(t *testing.T, f b116CLIFixture, reply string, warnings int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.project, "run-events.jsonl"))
	require.NoError(t, err)
	events := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var e map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &e))
		events = append(events, e)
	}
	complete, transition, end := -1, -1, -1
	countWarn := 0
	runID := ""
	for i, e := range events {
		switch e["msg"] {
		case "run.stage.complete":
			require.Equal(t, -1, complete)
			complete = i
			runID, _ = e["run_id"].(string)
		case "run.stage.transition":
			require.Equal(t, -1, transition)
			transition = i
			require.Equal(t, runID, e["run_id"])
		case "run.end":
			require.Equal(t, -1, end)
			end = i
			require.Equal(t, runID, e["run_id"])
			require.Equal(t, "paused", e["outcome"])
		case "worker reply has no outcome line; holding the entity":
			countWarn++
		}
	}
	require.NotEmpty(t, runID)
	require.GreaterOrEqual(t, complete, 0)
	require.Greater(t, transition, complete)
	require.Greater(t, end, transition)
	require.Equal(t, warnings, countWarn)
	transcript, err := os.ReadFile(filepath.Join(f.project, ".shark", "runs", runID, "T-E01-F01-001", "1-development-anthropic.log"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(transcript), reply))
}
