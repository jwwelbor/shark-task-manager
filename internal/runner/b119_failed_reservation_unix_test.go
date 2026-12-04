//go:build !windows

package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/stretchr/testify/require"
)

func TestB119_FailedGitCreationPreservesReplacement(t *testing.T) {
	parent, _ := b119Repo(t)
	path := filepath.Join(t.TempDir(), "candidate")
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		require.NoError(t, os.Rename(path, path+"-original"))
		require.NoError(t, os.Mkdir(path, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), []byte("replacement"), 0600))
		return exec.CommandContext(ctx, "git", "-C", parent, "branch", "--bad-option")
	}}
	_, err := creator.CreateOwnedWorktree(context.Background(), parent, path, "b119-failed")
	require.ErrorContains(t, err, "git worktree add failed")
	require.ErrorContains(t, err, "reservation retained at "+path)
	data, err := os.ReadFile(filepath.Join(path, "keep"))
	require.NoError(t, err)
	require.Equal(t, "replacement", string(data))
}

func TestB119_FailedGitCreationPreservesNonemptyReservation(t *testing.T) {
	parent, _ := b119Repo(t)
	path := filepath.Join(t.TempDir(), "candidate")
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), []byte("partial"), 0600))
		return exec.CommandContext(ctx, "git", "-C", parent, "branch", "--bad-option")
	}}
	_, err := creator.CreateOwnedWorktree(context.Background(), parent, path, "b119-failed")
	require.ErrorContains(t, err, "git worktree add failed")
	require.ErrorContains(t, err, "reservation retained at "+path)
	data, err := os.ReadFile(filepath.Join(path, "keep"))
	require.NoError(t, err)
	require.Equal(t, "partial", string(data))
}

func TestB119_FailedReservationDoesNotOverwriteConcurrentOccupant(t *testing.T) {
	parent, _ := b119Repo(t)
	common, err := worktreeCommonDir(context.Background(), parent)
	require.NoError(t, err)
	before, err := worktreeRegistrations(common)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "candidate")
	reservation, identity, err := reserveOwnedWorktree(path)
	require.NoError(t, err)
	require.NoError(t, os.Rename(path, path+"-original"))
	require.NoError(t, os.Mkdir(path, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), []byte("replacement"), 0600))
	var quarantined string
	rename := func(from, to string) error {
		if from == path {
			require.NoError(t, fileops.RenameExclusive(from, to))
			quarantined = to
			require.NoError(t, os.Mkdir(path, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), []byte("new occupant"), 0600))
			return nil
		}
		return fileops.RenameExclusive(from, to)
	}
	cleanupErr := cleanupFailedReservationWithRename(path, common, before, reservation, identity, rename)
	require.ErrorContains(t, cleanupErr, "retained at")
	live, err := os.ReadFile(filepath.Join(path, "keep"))
	require.NoError(t, err)
	require.Equal(t, "new occupant", string(live))
	retained, err := os.ReadFile(filepath.Join(quarantined, "keep"))
	require.NoError(t, err)
	require.Equal(t, "replacement", string(retained))
	require.Contains(t, cleanupErr.Error(), quarantined)
}

func TestB119_FailedGitCreationRetainsReservationWhenRegistrationsChange(t *testing.T) {
	parent, _ := b119Repo(t)
	common, err := worktreeCommonDir(context.Background(), parent)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "candidate")
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		require.NoError(t, os.Mkdir(filepath.Join(common, "worktrees", "new-registration"), 0700))
		return exec.CommandContext(ctx, "git", "-C", parent, "branch", "--bad-option")
	}}
	_, err = creator.CreateOwnedWorktree(context.Background(), parent, path, "b119-failed")
	require.ErrorContains(t, err, "registrations changed")
	require.DirExists(t, path)
}

func TestB119_FailedGitCreationPreservesEmptyReplacement(t *testing.T) {
	parent, _ := b119Repo(t)
	path := filepath.Join(t.TempDir(), "candidate")
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		require.NoError(t, os.Rename(path, path+"-original"))
		require.NoError(t, os.Mkdir(path, 0700))
		return exec.CommandContext(ctx, "git", "-C", parent, "branch", "--bad-option")
	}}
	_, err := creator.CreateOwnedWorktree(context.Background(), parent, path, "b119-failed")
	require.ErrorContains(t, err, "identity changed")
	require.DirExists(t, path, "an empty replacement is not our reservation")
}

func TestB119_ReservationOpenFailurePreservesConcurrentReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "candidate")
	expected := errors.New("injected open failure")
	_, _, err := reserveOwnedWorktreeWithOpen(path, func(string) (*os.Root, error) {
		require.NoError(t, os.Rename(path, path+"-original"))
		require.NoError(t, os.Mkdir(path, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), []byte("replacement"), 0600))
		return nil, expected
	})
	require.ErrorIs(t, err, expected)
	require.ErrorContains(t, err, "reservation may be retained at "+path)
	data, err := os.ReadFile(filepath.Join(path, "keep"))
	require.NoError(t, err)
	require.Equal(t, "replacement", string(data))
}
