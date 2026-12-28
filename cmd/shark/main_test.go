package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestExtractExitCodeUsesDatabaseFailureMarker(t *testing.T) {
	err := fmt.Errorf("lookup failed: %w", repoerr.ErrDatabaseFailure)
	require.Equal(t, 2, extractExitCode(err, 1), "repository database failures use exit code 2")
}

func saveAndRestoreDBFlag(t *testing.T) {
	t.Helper()
	dbFlag := cli.RootCmd.PersistentFlags().Lookup("db")
	origVal, origChanged := dbFlag.Value.String(), dbFlag.Changed
	t.Cleanup(func() {
		if err := dbFlag.Value.Set(origVal); err != nil {
			t.Errorf("restore --db flag: %v", err)
		}
		dbFlag.Changed = origChanged
	})
}

func captureStream(t *testing.T, target **os.File, fn func()) string {
	t.Helper()
	orig := *target
	r, w, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	*target = w
	fn()
	require.NoError(t, w.Close())
	*target = orig
	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	return buf.String()
}

func TestHandleExecuteError_ExitErrorAndDatabaseClassification(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

	cases := []struct {
		name string
		err  error
		want int
	}{
		{name: "nil", err: nil, want: 0},
		{name: "not_found_service", err: &services.NotFoundError{Name: "missing-tag"}, want: 1},
		{name: "exit_error_1", err: cli.NewExitError(1, errors.New("missing")), want: 1},
		{name: "db_failure_beats_exit_1", err: cli.NewExitError(1, fmt.Errorf("wrap: %w", repoerr.ErrDatabaseFailure)), want: 2},
		{name: "deadline_exceeded_beats_exit_1", err: cli.NewExitError(1, context.DeadlineExceeded), want: 2},
		{name: "canceled_beats_exit_1", err: cli.NewExitError(1, context.Canceled), want: 2},
		{name: "exit_error_2", err: cli.NewExitError(2, errors.New("system")), want: 2},
		{name: "exit_error_3", err: cli.NewExitError(3, errors.New("invalid")), want: 3},
		{name: "wrapped_exit_error_3", err: fmt.Errorf("outer: %w", cli.NewExitError(3, errors.New("invalid"))), want: 3},
		{name: "legacy_prefix_3", err: errors.New("exit code 3: bad flag"), want: 3},
		{name: "field_not_found_4", err: &cli.FieldNotFoundError{Field: "nope"}, want: 4},
		{name: "field_not_found_beats_exit_2", err: cli.NewExitError(2, &cli.FieldNotFoundError{Field: "nope"}), want: 4},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/human", func(t *testing.T) {
			cli.GlobalConfig.JSON = false
			if tc.err == nil {
				require.Equal(t, 0, extractExitCode(nil, 1))
				return
			}
			var code int
			_ = captureStream(t, &os.Stderr, func() { code = handleExecuteError(tc.err) })
			require.Equal(t, tc.want, code)
		})
	}

	t.Run("silent_json_suppresses_duplicate_output", func(t *testing.T) {
		assertSilentJSONOutput(t)
	})

	t.Run("non_silent_json_emits_single_object", func(t *testing.T) {
		assertNonSilentJSONOutput(t)
	})
}

func assertSilentJSONOutput(t *testing.T) {
	t.Helper()
	cli.GlobalConfig.JSON = true
	var code int
	out := captureStream(t, &os.Stdout, func() {
		code = handleExecuteError(cli.NewSilentExitError(2, errors.New("already printed")))
	})
	require.Equal(t, 2, code)
	require.Empty(t, out)
}

func assertNonSilentJSONOutput(t *testing.T) {
	t.Helper()
	cli.GlobalConfig.JSON = true
	var code int
	out := captureStream(t, &os.Stdout, func() {
		code = handleExecuteError(cli.NewExitError(3, errors.New("bad input")))
	})
	require.Equal(t, 3, code)
	var parsed cli.CLIError
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	require.True(t, parsed.Error)
	require.Equal(t, cli.ErrCodeCommandError, parsed.Code)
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

	dbPath := filepath.Join(t.TempDir(), "cleanup.db")
	var openedDB interface{ Ping() error }
	failingCmd := &cobra.Command{
		Use:               "td287-fail-test",
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(*cobra.Command, []string) error {
			db, dbErr := cli.GetDB(t.Context())
			if dbErr != nil {
				return dbErr
			}
			openedDB = db
			return errors.New("boom")
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	saveAndRestoreDBFlag(t)
	cli.RootCmd.AddCommand(failingCmd)
	cli.RootCmd.SetArgs([]string{"--db", dbPath, "td287-fail-test"})
	t.Cleanup(func() {
		cli.RootCmd.RemoveCommand(failingCmd)
		cli.RootCmd.SetArgs(nil)
	})

	runErr := runCLI()
	require.EqualError(t, runErr, "boom")
	require.NotNil(t, openedDB)
	require.Error(t, openedDB.Ping(), "CloseDB must close the global DB handle on CLI error")
	require.NoError(t, w.Close())
	os.Stderr = origStderr
	var buf bytes.Buffer
	_, copyErr := io.Copy(&buf, r)
	require.NoError(t, copyErr)
	require.NoError(t, r.Close())
	require.Contains(t, buf.String(), "shark.cli")
}

// sharkCommand builds a CLI subprocess isolated to dir and returns its stdout
// and stderr buffers.
func sharkCommand(dir string, args ...string) (*exec.Cmd, *bytes.Buffer, *bytes.Buffer) {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = []string{runMainEnv + "=1", "HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = out, errOut
	return cmd, out, errOut
}
