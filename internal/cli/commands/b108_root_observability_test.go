package commands

import (
	"bytes"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/stretchr/testify/require"
)

func TestB108RootExecutionLeavesTheNextLoggerWritable(t *testing.T) {
	var nextLogs bytes.Buffer
	oldSlog, oldWriter := slog.Default(), log.Writer()
	t.Cleanup(func() {
		slog.SetDefault(oldSlog)
		log.SetOutput(oldWriter)
		cli.ResetObservability()
		resetB036RootState(t)
	})
	slog.SetDefault(slog.New(slog.NewTextHandler(&nextLogs, nil)))
	t.Setenv("SHARK_OTEL_ENABLED", "true")
	t.Setenv("SHARK_LOG_FILE", filepath.Join(os.DevNull, "unwritable"))
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte("{}"), 0600))
	runB036CLI(t, root, filepath.Join(root, "fixture.db"), "admin", "init", "--non-interactive")

	slog.Info("next test logger is live")
	require.Contains(t, nextLogs.String(), "next test logger is live")
	t.Setenv("SHARK_OTEL_ENABLED", "true")
	t.Setenv("SHARK_LOG_FILE", filepath.Join(os.DevNull, "unwritable"))
	b108RunRootChild(t)
	slog.Info("root output subprocess leaves the parent logger live")
	require.Contains(t, nextLogs.String(), "root output subprocess leaves the parent logger live")
}

// Root initialization installs a logger bound to the current stderr. Restore
// it and the standard logger before another test can use those globals.
func isolateRootTestObservability(t *testing.T) func() {
	t.Helper()
	previousSlog, previousWriter := slog.Default(), log.Writer()
	t.Setenv("SHARK_OTEL_ENABLED", "false")
	t.Setenv("SHARK_LOG_FILE", "")
	cli.ResetObservability()
	return func() {
		cli.ResetObservability()
		slog.SetDefault(previousSlog)
		log.SetOutput(previousWriter)
	}
}
