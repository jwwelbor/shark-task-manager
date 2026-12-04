package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB119ForeignReplacementBetweenEligibilityAndBindingNeverLaunches(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	worker := filepath.Join(t.TempDir(), "worker")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", worker, "HEAD")
	foreign := filepath.Join(t.TempDir(), "foreign")
	require.NoError(t, os.Mkdir(foreign, 0700))
	researchrig.Git(t, foreign, "init", "-q")
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	t.Setenv("B119_SWAP_WORKER", worker)
	t.Setenv("B119_SWAP_FOREIGN", foreign)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b119EligibilitySwap), 0700))
	out, stderr, err := c.command(t, "run", researchrig.Key, "--workdir="+worker)
	require.Error(t, err, "%s\n%s", out, stderr)
	require.FileExists(t, filepath.Join(c.recorder, "eligibility-swap"))
	require.Empty(t, c.launches(t))
}

const b119EligibilitySwap = `#!/bin/sh
set -eu
case " $* " in
  *" --absolute-git-dir "*)
    if [ ! -e "$B119_LAUNCH_DIR/eligibility-swap" ]; then
      : > "$B119_LAUNCH_DIR/eligibility-swap"
      "$B119_REAL_GIT" -C "$B119_PARENT" worktree move "$B119_SWAP_WORKER" "$B119_SWAP_WORKER-original"
      mv "$B119_SWAP_FOREIGN" "$B119_SWAP_WORKER"
    fi
  ;;
esac
exec "$B119_REAL_GIT" "$@"
`

func TestB119ForeignReplacementBeforeFreshApplyHasNoWrites(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	worker := filepath.Join(t.TempDir(), "worker")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", worker, "HEAD")
	foreign := filepath.Join(t.TempDir(), "foreign")
	require.NoError(t, os.Mkdir(foreign, 0700))
	researchrig.Git(t, foreign, "init", "-q")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	t.Setenv("B119_SWAP_WORKER", worker)
	t.Setenv("B119_SWAP_FOREIGN", foreign)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(b119EligibilitySwap), 0700))
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	before := c.history(t)
	out, stderr, err := c.command(t, "run", researchrig.Key, "--apply-result=apply.json", "--run-id=eligibility-swap", "--session="+session, "--workdir="+worker)
	require.Error(t, err, "%s\n%s", out, stderr)
	require.FileExists(t, filepath.Join(c.recorder, "eligibility-swap"))
	require.Equal(t, before, c.history(t))
	require.NoFileExists(t, filepath.Join(c.dir, ".shark", "runs", "eligibility-swap", "result.json"))
}
