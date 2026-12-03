package runner

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/require"
)

func TestB108R15_02ShortDispatchPreviewIgnoresErrorBudget(t *testing.T) {
	const command = "codex exec -m fixture 'short instruction'"
	obs := config.ObservabilityConfig{Enabled: true, LogTruncateBytes: 4}
	require.Greater(t, len(command), obs.GetLogTruncateBytes())
	require.Less(t, len(command), dispatchCommandMaxBytes)
	buf := captureSlog(t)
	ctx := context.Background()

	emitStageDispatch(ctx, obs, stageDispatchParams{EntityKey: "T-E01-F01-001", Command: command, RunID: "b108-r33"})
	emitStageError(ctx, obs, stageErrorParams{
		EntityKey: "T-E01-F01-001", RunID: "b108-r33", Phase: "dispatch", ExitCode: 37,
		Stderr: "ABCDEFGH", Stdout: "12345678",
	})

	events := parseEvents(t, buf)
	require.Len(t, events, 2)
	requireAttrs(t, events[0], map[string]any{"msg": "run.stage.dispatch", "run_id": "b108-r33", "command": command}, "short preview")
	require.NotContains(t, events[0], "truncated")
	requireAttrs(t, events[1], map[string]any{
		"msg": "run.stage.error", "run_id": "b108-r33", "stderr": "ABCD", "stdout_tail": "5678", "truncated": true,
	}, "error budget")
}

func TestB108R15_02DispatchPreviewDropsPartialTrailingRune(t *testing.T) {
	const limit = 1024
	complete := strings.Repeat("a", limit-1)
	command := complete + "— and the rest"
	buf := captureSlog(t)
	emitStageDispatch(context.Background(), config.ObservabilityConfig{Enabled: true}, stageDispatchParams{Command: command})

	events := parseEvents(t, buf)
	require.Len(t, events, 1)
	preview, ok := events[0]["command"].(string)
	require.True(t, ok)
	require.True(t, utf8.ValidString(preview))
	require.Equal(t, complete, preview)
	require.Equal(t, true, events[0]["truncated"])
}
