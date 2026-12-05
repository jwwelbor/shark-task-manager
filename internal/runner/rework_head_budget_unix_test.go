//go:build !windows

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestB092_CandidateRejectsOversizedUnbornGitDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, match string }{{"head", "--verify -q HEAD"}, {"ref", "show-ref --verify -q"}} {
		t.Run(tc.name, func(t *testing.T) {
			real, err := exec.LookPath("git")
			require.NoError(t, err)
			root := reworkRepo(t)
			nested := filepath.Join(root, "nested")
			require.NoError(t, os.Mkdir(nested, 0700))
			reworkGit(t, nested, "init", "-q")
			bin := t.TempDir()
			script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*%q*) head -c 8192 /dev/zero >&2; exit 1;;\nesac\nexec %q \"$@\"\n", tc.match, real)
			require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755))
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			limits := candidateLimits{elapsed: 10 * time.Second, untracked: 100, fileBytes: 4096, totalBytes: 4096}
			_, err = boundedCandidateDigest(context.Background(), RunOptions{WorkingDir: root}, checkoutPin{}, limits)
			require.ErrorIs(t, err, errCandidateTooLarge, "oversized Git diagnostics must not be classified as an unborn repository")
		})
	}
}

func TestB092_ExpectedExitDoesNotHideJoinedFailures(t *testing.T) {
	err := exec.Command("sh", "-c", "exit 1").Run()
	require.True(t, exitedWith(fmt.Errorf("git: %w", err), 1))
	require.False(t, exitedWith(errors.Join(err, errCandidateTooLarge), 1))
	require.False(t, exitedWith(errors.Join(err, context.Canceled), 1))
	require.False(t, exitedWith(errors.Join(err, errors.New("unexpected")), 1))
}
