package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestExtractExitCodeUsesDatabaseFailureMarker(t *testing.T) {
	err := fmt.Errorf("lookup failed: %w", repoerr.ErrDatabaseFailure)
	require.Equal(t, 2, extractExitCode(err, 1), "repository database failures use exit code 2")
}

func TestRunCLI_ErrorPathRunsExecuteCleanup(t *testing.T) {
	cli.ResetObservability()
	t.Cleanup(cli.ResetObservability)
	origStderr := os.Stderr
	r, w, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = origStderr })

	err = cli.InitObservability(config.ObservabilityConfig{
		Enabled: true, MetricsEnabled: true, Exporter: "stdout", ServiceName: "shark-main-test",
	})
	require.NoError(t, err)
	cli.InitCommandMetrics()

	failingCmd := &cobra.Command{
		Use:               "td287-fail-test",
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE:              func(*cobra.Command, []string) error { return errors.New("boom") },
		SilenceUsage:      true,
		SilenceErrors:     true,
	}
	cli.RootCmd.AddCommand(failingCmd)
	cli.RootCmd.SetArgs([]string{"td287-fail-test"})
	t.Cleanup(func() {
		cli.RootCmd.RemoveCommand(failingCmd)
		cli.RootCmd.SetArgs(nil)
	})

	runErr := runCLI()
	require.EqualError(t, runErr, "boom")
	require.NoError(t, w.Close())
	os.Stderr = origStderr
	var buf bytes.Buffer
	_, copyErr := io.Copy(&buf, r)
	require.NoError(t, copyErr)
	require.NoError(t, r.Close())
	require.Contains(t, buf.String(), "shark.cli")
}
