package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB119CreationSubstitutionNeverBecomesOwned(t *testing.T) {
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, b119RecordingCLI(t), config)
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b119CreationSwap), 0700))
	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.Error(t, err, "%s\n%s", out, stderr)
	path := readB119Artifact(t, c.recorder, "creation-path")
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.dir, path)
	}
	require.FileExists(t, filepath.Join(path, "replacement-marker"))
	require.Empty(t, c.launches(t))
}

const b119CreationSwap = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ "${2:-}" = add ]; then
    "$B119_REAL_GIT" "$@"
    path=$3
    "$B119_REAL_GIT" worktree move "$path" "$path-original"
    "$B119_REAL_GIT" worktree add --detach "$path" HEAD
    printf '%s' replacement > "$path/replacement-marker"
    printf '%s' "$path" > "$B119_LAUNCH_DIR/creation-path"
    exit 0
fi
exec "$B119_REAL_GIT" "$@"
`

func TestB119CreationCannotClaimSubstituteWithTransferredBranch(t *testing.T) {
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, b119RecordingCLI(t), config)
	replacement := filepath.Join(t.TempDir(), "replacement")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", replacement, "HEAD")
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	t.Setenv("B119_REPLACEMENT", replacement)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b119TransferredBranchSwap), 0700))
	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.Error(t, err, "%s\n%s", out, stderr)
	path := readB119Artifact(t, c.recorder, "creation-path")
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.dir, path)
	}
	require.FileExists(t, filepath.Join(path, "replacement-marker"))
	require.Empty(t, c.launches(t))
}

const b119TransferredBranchSwap = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ "${2:-}" = add ]; then
    "$B119_REAL_GIT" "$@"
    path=$3
    branch=$5
    "$B119_REAL_GIT" worktree move "$path" "$path-original"
    "$B119_REAL_GIT" -C "$path-original" checkout --detach
    "$B119_REAL_GIT" worktree move "$B119_REPLACEMENT" "$path"
    "$B119_REAL_GIT" -C "$path" checkout "$branch"
    printf '%s' replacement > "$path/replacement-marker"
    printf '%s' "$path" > "$B119_LAUNCH_DIR/creation-path"
    exit 0
fi
exec "$B119_REAL_GIT" "$@"
`

func TestB119CreationCannotClaimRecreatedRegistration(t *testing.T) {
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, b119RecordingCLI(t), config)
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b119RecreatedSwap), 0700))
	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.Error(t, err, "%s\n%s", out, stderr)
	path := readB119Artifact(t, c.recorder, "creation-path")
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.dir, path)
	}
	require.FileExists(t, filepath.Join(path, "replacement-marker"))
	require.Empty(t, c.launches(t))
}

const b119RecreatedSwap = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ "${2:-}" = add ]; then
    "$B119_REAL_GIT" "$@"
    path=$3
    branch=$5
    "$B119_REAL_GIT" worktree remove --force "$path"
    "$B119_REAL_GIT" branch -D "$branch"
    "$B119_REAL_GIT" worktree add "$path" -b "$branch"
    printf '%s' replacement > "$path/replacement-marker"
    printf '%s' "$path" > "$B119_LAUNCH_DIR/creation-path"
    exit 0
fi
exec "$B119_REAL_GIT" "$@"
`
