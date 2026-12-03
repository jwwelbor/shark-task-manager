package contracts

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

const b108RejectRemovalGit = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ "${2:-}" = remove ] &&
   [ "${3:-}" = --force ] && [ -s "$B119_LAUNCH_DIR/cwd" ]; then
    printf '%s\n' "$4" >> "$B119_LAUNCH_DIR/removals"
    printf '%s\n' 'fixture removal refused' >&2
    exit 37
fi
exec "$B119_REAL_GIT" "$@"
`

func TestB108ACT4BoundRemovalWarningKeepsJSONAndRestoresCheckout(t *testing.T) {
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, b119RecordingCLI(t), config)
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b108RejectRemovalGit), 0o700))

	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.NoError(t, err, "%s\n%s", out, stderr)
	result := b108DecodeRunResult(t, out)
	require.Equal(t, researchrig.Key, result.EntityKey)
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, "specification", result.FinalStatus)
	require.Empty(t, result.Error)
	c.requireFeatureStatus(t, "specification")
	require.Equal(t, []string{"codex"}, c.launches(t))

	worker := c.launchCWD(t)
	require.DirExists(t, worker)
	removals := strings.Fields(readB119Artifact(t, c.recorder, "removals"))
	require.Len(t, removals, 1)
	require.Contains(t, removals[0], ".shark-reap-")
	want := "warning: keeping checkout " + worker + ": git worktree remove: exit status 37: fixture removal refused\n"
	require.Equal(t, 1, strings.Count(stderr, want), "%s", stderr)
	require.Equal(t, 1, strings.Count(stderr, "warning: keeping checkout "), "%s", stderr)
	require.NotContains(t, stderr, "warning: failed to remove worktree")
	require.NotContains(t, string(out), "fixture removal refused")
	start := strings.Index(stderr, `"msg":"run.start"`)
	warning := strings.Index(stderr, want)
	end := strings.Index(stderr, `"msg":"run.end"`)
	require.GreaterOrEqual(t, start, 0)
	require.Greater(t, warning, start)
	require.Greater(t, end, warning)
	startEvent := b108FindEvent(t, stderr, "run.start", researchrig.Key)
	require.Equal(t, true, startEvent["worktree"])
	assertB108LivenessResult(t, c.dir, startEvent["run_id"].(string), result.EntityKey, result.Outcome, result.FinalStatus, stderr)
}

func b108DecodeRunResult(t *testing.T, out []byte) runner.RunResult {
	t.Helper()
	var result runner.RunResult
	decoder := json.NewDecoder(bytes.NewReader(out))
	require.NoError(t, decoder.Decode(&result), "%s", out)
	require.ErrorIs(t, decoder.Decode(&struct{}{}), io.EOF)
	return result
}
