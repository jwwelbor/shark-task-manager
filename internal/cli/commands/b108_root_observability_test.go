package commands

import (
	"bytes"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/stretchr/testify/require"
)

func TestB108RootExecutionLeavesTheNextLoggerWritable(t *testing.T) {
	var nextLogs bytes.Buffer
	restoreLogger := testcapture.SaveLoggerState()
	t.Cleanup(func() {
		restoreLogger()
		cli.ResetObservability()
		resetB036RootState(t)
	})
	slog.SetDefault(slog.New(slog.NewTextHandler(&nextLogs, nil)))
	t.Setenv("SHARK_OTEL_ENABLED", "true")
	t.Setenv("SHARK_LOG_FILE", filepath.Join(os.DevNull, "unwritable"))
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte("{}"), 0600))
	withCleanB108AdminInitFlag(t, func(t *testing.T) {
		runB036CLI(t, root, filepath.Join(root, "fixture.db"), "admin", "init", "--non-interactive")
	})

	slog.Info("next test logger is live")
	require.Contains(t, nextLogs.String(), "next test logger is live")
	t.Setenv("SHARK_OTEL_ENABLED", "true")
	t.Setenv("SHARK_LOG_FILE", filepath.Join(os.DevNull, "unwritable"))
	b108RunRootChild(t)
	slog.Info("root output subprocess leaves the parent logger live")
	require.Contains(t, nextLogs.String(), "root output subprocess leaves the parent logger live")
}

type b108AdminInitFlagState struct {
	value   bool
	changed bool
}

func preserveB108AdminInitNonInteractive(t *testing.T) (func(), b108AdminInitFlagState) {
	t.Helper()
	admin, _, err := cli.RootCmd.Find([]string{"admin", "init"})
	require.NoError(t, err)
	flag := admin.Flags().Lookup("non-interactive")
	require.NotNil(t, flag)
	state := b108AdminInitFlagState{value: initNonInteractive, changed: flag.Changed}
	return func() {
		initNonInteractive = state.value
		require.NoError(t, flag.Value.Set(strconv.FormatBool(state.value)))
		flag.Changed = state.changed
	}, state
}

func assertB108AdminInitNonInteractiveRestored(t *testing.T, want b108AdminInitFlagState) {
	t.Helper()
	admin, _, err := cli.RootCmd.Find([]string{"admin", "init"})
	require.NoError(t, err)
	flag := admin.Flags().Lookup("non-interactive")
	require.NotNil(t, flag)
	require.Equal(t, want.value, initNonInteractive)
	require.Equal(t, want.changed, flag.Changed)
}

// Start from a state the CLI must change; verify after the inner cleanup and
// restore the caller's original state when the outer test finishes.
func withCleanB108AdminInitFlag(t *testing.T, run func(*testing.T)) {
	t.Helper()
	restoreOuter, _ := preserveB108AdminInitNonInteractive(t)
	t.Cleanup(restoreOuter)
	admin, _, err := cli.RootCmd.Find([]string{"admin", "init"})
	require.NoError(t, err)
	flag := admin.Flags().Lookup("non-interactive")
	require.NotNil(t, flag)
	require.NoError(t, flag.Value.Set("false"))
	flag.Changed = false
	t.Run("restore admin init flag", func(t *testing.T) {
		restore, _ := preserveB108AdminInitNonInteractive(t)
		t.Cleanup(restore)
		run(t)
	})
	assertB108AdminInitNonInteractiveRestored(t, b108AdminInitFlagState{})
}

// Root initialization installs a logger bound to the current stderr. Restore
// it and the standard logger before another test can use those globals.
func isolateRootTestObservability(t *testing.T) func() {
	t.Helper()
	restoreLogger := testcapture.SaveLoggerState()
	t.Setenv("SHARK_OTEL_ENABLED", "false")
	t.Setenv("SHARK_LOG_FILE", "")
	cli.ResetObservability()
	return func() {
		cli.ResetObservability()
		restoreLogger()
	}
}

// Exercise the root fixture with the standard logger configured independently
// of slog. The captured stderr is closed by the time the command returns.
func TestB108RootFixtureRestoresStandardLoggerAfterCapture(t *testing.T) {
	restoreLogger := testcapture.SaveLoggerState()
	t.Cleanup(func() {
		restoreLogger()
		resetB036RootState(t)
	})
	var slogOutput, standardOutput bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&slogOutput, nil))
	slog.SetDefault(logger)
	log.SetOutput(&standardOutput)
	log.SetFlags(log.Lshortfile)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte("{}"), 0600))
	withCleanB108AdminInitFlag(t, func(t *testing.T) {
		runB036CLI(t, root, filepath.Join(root, "fixture.db"), "admin", "init", "--non-interactive")
	})

	log.Print("ordinary record after the root capture closes")
	require.Same(t, logger, slog.Default())
	require.Same(t, &standardOutput, log.Writer())
	require.Equal(t, log.Lshortfile, log.Flags())
	require.Regexp(t, `^b108_root_observability_test\.go:[0-9]+: ordinary record after the root capture closes\n$`, standardOutput.String())
	require.NotContains(t, slogOutput.String(), "ordinary record after the root capture closes")
}
