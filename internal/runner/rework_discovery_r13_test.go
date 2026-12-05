//go:build !windows

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB092_R13_ProjectRepositoryDiscovery(t *testing.T) {
	isolateGit(t)
	selected := reworkRepo(t)
	t.Run("plain directory is unowned", func(t *testing.T) {
		_, err := limitedDigest(t, selected, t.TempDir(), defaultCandidateLimits)
		require.NoError(t, err)
	})
	t.Run("broken worktree marker fails closed", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /missing-b092-gitdir\n"), 0600))
		_, err := limitedDigest(t, selected, dir, defaultCandidateLimits)
		require.Error(t, err)
	})
	t.Run("damaged bare repository fails closed", func(t *testing.T) {
		dir := t.TempDir()
		reworkGit(t, dir, "init", "--bare", "-q")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "HEAD"), []byte("invalid\n"), 0600))
		_, err := limitedDigest(t, selected, dir, defaultCandidateLimits)
		require.Error(t, err)
	})
	t.Run("discovery override fails closed", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", dir)
		_, err := limitedDigest(t, selected, dir, defaultCandidateLimits)
		require.Error(t, err)
	})
	t.Run("cancelled snapshot fails", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := snapshotCheckout(ctx, selected, t.TempDir(), defaultCandidateLimits)
		require.Error(t, err)
	})
}

func TestB092_R13_CachedDiffReceivesPinnedFlags(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	sub := addSubmodule(t, root, "sm")
	reworkGit(t, sub, "commit", "--allow-empty", "-qm", "next")
	reworkGit(t, root, "add", "sm")
	ignoreSubmoduleChanges(t, root)
	real, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := t.TempDir()
	record := filepath.Join(bin, "args")
	script := fmt.Sprintf("#!/bin/sh\ncase \" $* \" in *\" diff \"*\" --cached \"*) printf '%%s\\n' \"$@\" > %q;; esac\nexec %q \"$@\"\n", record, real)
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_ = projectDigest(t, root, root)
	args, err := os.ReadFile(record)
	require.NoError(t, err)
	require.Contains(t, strings.Split(string(args), "\n"), "--ignore-submodules=dirty")
	require.Contains(t, strings.Split(string(args), "\n"), "--submodule=short")
}

func TestB092_R13_RepositoryAbsenceFailsOnAmbiguity(t *testing.T) {
	isolateGit(t)
	dir := t.TempDir()
	exit := exec.Command("sh", "-c", "exit 128").Run()
	require.Error(t, exit)
	require.NoError(t, proveNoProjectRepository(context.Background(), dir, exit))
	require.Error(t, proveNoProjectRepository(context.Background(), dir, errors.Join(exit, errCandidateTooLarge)))
	require.Error(t, proveNoProjectRepository(context.Background(), dir, exec.ErrNotFound))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, proveNoProjectRepository(ctx, dir, exit), context.Canceled)
	ordinaryFile := filepath.Join(dir, "not-directory")
	require.NoError(t, os.WriteFile(ordinaryFile, []byte("x"), 0600))
	require.Error(t, proveNoProjectRepository(context.Background(), ordinaryFile, exit))
}
