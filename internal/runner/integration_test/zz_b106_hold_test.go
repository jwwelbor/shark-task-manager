package integration_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

func TestB106_A3_ShippedTaskHoldWritesNoBlockerNote(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell")
	}
	for _, reply := range []string{"no verdict", "**RECOMMENDED OUTCOME: pass**"} {
		t.Run(reply, func(t *testing.T) { b106RealHold(t, reply) })
	}
}

func b106RealHold(t *testing.T, reply string) {
	t.Helper()
	env := NewZeroConfigEnv(t)
	defer env.Cleanup()
	ctx := context.Background()
	key := "IT-E01-F01-001"
	env.SeedTask(ctx, "IT-E01", "IT-E01-F01", key, "Implement feature", "development")
	var before int
	require.NoError(t, env.DB.QueryRowContext(ctx, "SELECT count(*) FROM entity_notes").Scan(&before))
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":%q}'\n", reply)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	env.Dispatchers["anthropic"] = runner.NewClaudeDispatcher()
	ctrl := newController(t, env)
	result, err := ctrl.Run(ctx, key, runner.RunOptions{})
	require.NoError(t, err)
	require.Equal(t, "paused", result.Outcome, result.Error)
	require.Equal(t, "blocked", result.FinalStatus)
	task, err := env.NewTaskService().GetTask(ctx, key)
	require.NoError(t, err)
	require.Equal(t, "blocked", string(task.Status))
	var after int
	require.NoError(t, env.DB.QueryRowContext(ctx, "SELECT count(*) FROM entity_notes").Scan(&after))
	require.Equal(t, before, after)
}
