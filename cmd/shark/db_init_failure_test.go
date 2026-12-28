package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runMainEnv makes the test binary behave as the shark CLI. A subprocess is
// required because an unrecovered panic would kill the whole test run.
const runMainEnv = "SHARK_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// runSharkWithBrokenDB runs the CLI against a database whose parent directory
// is a regular file, so initialization always fails.
func runSharkWithBrokenDB(t *testing.T, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	cfg := filepath.Join(dir, ".sharkconfig.json")
	require.NoError(t, os.WriteFile(cfg, []byte("{}"), 0o600))

	args = append(args, "--json", "--config", cfg, "--db", filepath.Join(blocker, "shark.db"))
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = []string{runMainEnv + "=1", "HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut

	var exitErr *exec.ExitError
	require.True(t, errors.As(cmd.Run(), &exitErr), "command must fail; stdout: %s", out.String())
	return out.String(), errOut.String(), exitErr.ExitCode()
}

// A DB-init failure under --json must keep the machine-readable error contract
// that host automation parses (B138). Exit code 2 alone proves nothing: an
// uncaught Go panic also exits 2.
func TestB138_DBInitFailureEmitsCommandErrorJSON(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "list bugs", args: []string{"list", "bugs", "--all"}},
		{name: "bug get", args: []string{"bug", "get", "B001"}},
		{name: "task list", args: []string{"task", "list"}},
		{name: "question list", args: []string{"question", "list"}},
		{name: "sprint list", args: []string{"sprint", "list"}},
		{name: "tags list", args: []string{"tags", "list"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code := runSharkWithBrokenDB(t, tt.args...)

			assert.Equal(t, 2, code)
			assert.NotContains(t, stderr, "panic:")
			assert.NotContains(t, stderr, "goroutine ")

			var got cli.CLIError
			dec := json.NewDecoder(strings.NewReader(stdout))
			require.NoError(t, dec.Decode(&got), "stdout: %q stderr: %q", stdout, stderr)
			assert.False(t, dec.More(), "stdout must hold exactly one JSON object: %q", stdout)
			assert.True(t, got.Error)
			assert.Equal(t, cli.ErrCodeCommandError, got.Code)
			assert.Contains(t, got.Message, "failed to get database")
		})
	}
}
