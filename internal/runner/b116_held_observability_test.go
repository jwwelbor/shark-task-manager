package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/require"
)

func TestB116_C5_HeldStageCapturesReplyAndOrderedEvents(t *testing.T) {
	for name, tc := range map[string]struct {
		reply    string
		warnings int
	}{
		"explicit":  {"RECOMMENDED OUTCOME: blocked\n", 0},
		"defaulted": {"worker gave no verdict\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			buf := captureSlog(t)
			step := b099Step("development", map[string]string{"blocked": "development", "pass": "completed"}, "completed")
			transitioner := &b099Transitioner{reads: []b099Read{step}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
			calls := 0
			deps.Dispatchers = b116Dispatcher(&calls, tc.reply)
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			root := t.TempDir()
			obs := obsEnabled(0)
			obs.CaptureAgentTranscripts = true
			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", RunID: "held-run", SessionID: "held-session", ProjectRoot: root, Observability: obs})
			require.NoError(t, err)
			require.Equal(t, "paused", result.Outcome)
			require.Equal(t, 1, calls)
			require.Equal(t, []string{"development"}, transitioner.targets)
			require.Equal(t, "blocked", transitioner.options[0].Outcome)
			require.Equal(t, "held-session", transitioner.options[0].SessionID)
			assertB116HeldEvents(t, parseEvents(t, buf), tc.warnings)
			path := filepath.Join(root, relTranscriptPath("held-run", b099Key, 1, "development", "anthropic"))
			transcript, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, 1, strings.Count(string(transcript), tc.reply))
		})
	}
}

func assertB116HeldEvents(t *testing.T, events []map[string]any, wantWarnings int) {
	t.Helper()
	complete, transition := -1, -1
	warnings := 0
	for i, event := range events {
		switch event["msg"] {
		case "run.stage.complete":
			require.Equal(t, -1, complete)
			complete = i
			require.Equal(t, "held-run", event["run_id"])
		case "run.stage.transition":
			require.Equal(t, -1, transition)
			transition = i
			require.Equal(t, "held-run", event["run_id"])
			require.Equal(t, "development", event["to_status"])
		case "worker reply has no outcome line; holding the entity":
			warnings++
		}
	}
	require.GreaterOrEqual(t, complete, 0)
	require.Greater(t, transition, complete)
	require.Equal(t, wantWarnings, warnings)
}
