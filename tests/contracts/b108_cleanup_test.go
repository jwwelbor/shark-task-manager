package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

const b108RejectRemovalGit = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ "${2:-}" = remove ] && [ -s "$B119_LAUNCH_DIR/cwd" ]; then
    printf '%s\n' "$3" >> "$B119_LAUNCH_DIR/removals"
    printf '%s\n' 'fixture removal refused' >&2
    exit 37
fi
exec "$B119_REAL_GIT" "$@"
`

func TestB108ACT4BoundRemovalWarningKeepsJSONAndRestoresCheckout(t *testing.T) {
	binary := b119RecordingCLI(t)
	t.Run("writable stderr", func(t *testing.T) {
		verifyB108BoundRemovalWarning(t, binary, false)
	})
	t.Run("rejecting stderr", func(t *testing.T) {
		verifyB108BoundRemovalWarning(t, binary, true)
	})
}

func verifyB108BoundRemovalWarning(t *testing.T, binary string, rejectStderr bool) {
	t.Helper()
	c := b108SetUpBoundRemovalRefusal(t, binary)
	args := []string{"run", researchrig.Key, "--worktree"}
	out, stderr := b108RunBoundRemoval(t, c, rejectStderr, args)
	result := b108DecodeRunResult(t, out)
	require.Equal(t, researchrig.Key, result.EntityKey)
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, "specification", result.FinalStatus)
	require.Empty(t, result.Error)
	c.requireFeatureStatus(t, result.FinalStatus)
	require.Equal(t, []string{"codex"}, c.launches(t))
	require.NotContains(t, string(out), "fixture removal refused")
	worker := assertB108CheckoutRestored(t, c)
	assertB108ClaimReleased(t, c)
	runID := b108OnlyLivenessRunID(t, c.dir)
	assertB108LivenessResult(t, c.dir, runID, result.EntityKey, result.Outcome, result.FinalStatus, stderr)
	if !rejectStderr {
		assertB108WritableCleanupWarning(t, stderr, worker, runID)
	}
}

func b108SetUpBoundRemovalRefusal(t *testing.T, binary string) b119CLI {
	t.Helper()
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, binary, config)
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b108RejectRemovalGit), 0o700))
	return c
}

func b108RunBoundRemoval(t *testing.T, c b119CLI, rejectStderr bool, args []string) ([]byte, string) {
	t.Helper()
	if rejectStderr {
		return b108CommandWithRejectingStderr(t, c, args...), ""
	}
	out, stderr, err := c.command(t, args...)
	require.NoError(t, err, "%s\n%s", out, stderr)
	return out, stderr
}

func assertB108CheckoutRestored(t *testing.T, c b119CLI) string {
	t.Helper()
	worker := c.launchCWD(t)
	require.DirExists(t, worker)
	require.Equal(t, researchrig.ValidReport, readB119Artifact(t, worker, c.report))
	removals := strings.Split(strings.TrimSuffix(readB119Artifact(t, c.recorder, "removals"), "\n"), "\n")
	require.Len(t, removals, 1)
	require.Equal(t, worker, removals[0])
	git := exec.Command("git", "worktree", "list", "--porcelain")
	git.Dir = c.dir
	list, err := git.Output()
	require.NoError(t, err)
	require.Contains(t, string(list), "worktree "+worker+"\n")
	return worker
}

func assertB108ClaimReleased(t *testing.T, c b119CLI) {
	t.Helper()
	var atDispatch, afterRun []models.EntityClaim
	require.NoError(t, json.Unmarshal([]byte(readB119Artifact(t, c.recorder, "claims")), &atDispatch))
	require.Len(t, atDispatch, 1)
	require.Equal(t, researchrig.Key, atDispatch[0].EntityKey)
	require.NotEmpty(t, atDispatch[0].SessionID)
	require.NoError(t, json.Unmarshal(c.success(t, "claims"), &afterRun))
	require.Empty(t, afterRun, "the claim observed by the worker must be released")
}

func b108OnlyLivenessRunID(t *testing.T, root string) string {
	t.Helper()
	logFiles, err := filepath.Glob(filepath.Join(root, ".shark", "runs", "*", "run.log"))
	require.NoError(t, err)
	require.Len(t, logFiles, 1, "isolated project must contain the one invocation log")
	return filepath.Base(filepath.Dir(logFiles[0]))
}

func assertB108WritableCleanupWarning(t *testing.T, stderr, worker, runID string) {
	t.Helper()
	want := "warning: failed to remove worktree " + worker + ": git worktree remove failed: exit status 37\noutput: fixture removal refused\n"
	require.Equal(t, 1, strings.Count(stderr, want), "%s", stderr)
	start := strings.Index(stderr, `"msg":"run.start"`)
	warning := strings.Index(stderr, want)
	end := strings.Index(stderr, `"msg":"run.end"`)
	require.GreaterOrEqual(t, start, 0)
	require.Greater(t, warning, start)
	require.Greater(t, end, warning)
	startEvent := b108FindEvent(t, stderr, "run.start", researchrig.Key)
	require.Equal(t, true, startEvent["worktree"])
	require.Equal(t, runID, startEvent["run_id"])
}

func b108CommandWithRejectingStderr(t *testing.T, c b119CLI, cliArgs ...string) []byte {
	t.Helper()
	broken, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	require.NoError(t, err)
	defer broken.Close()
	_, err = broken.Write([]byte("verify sink rejection"))
	require.Error(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := append([]string{"--db", c.dbPath, "--json"}, cliArgs...)
	cmd := exec.CommandContext(ctx, c.binary, args...)
	cmd.Dir, cmd.Stderr = c.dir, broken
	out, err := cmd.Output()
	require.NoError(t, ctx.Err())
	require.NoError(t, err, "%s", out)
	return out
}

func b108DecodeRunResult(t *testing.T, out []byte) runner.RunResult {
	t.Helper()
	var result runner.RunResult
	decoder := json.NewDecoder(bytes.NewReader(out))
	require.NoError(t, decoder.Decode(&result), "%s", out)
	require.ErrorIs(t, decoder.Decode(&struct{}{}), io.EOF)
	return result
}
