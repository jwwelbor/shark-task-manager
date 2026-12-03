package runner

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/stretchr/testify/require"
)

func TestB119OwnedWorktreeOrdinaryCleanup(t *testing.T) {
	parent, linked := b119Repo(t)
	root := filepath.Dir(filepath.Dir(linked))
	binding, err := checkout.Bind(context.Background(), linked)
	require.NoError(t, err)
	require.NoError(t, NewGitWorktreeCreator().RemoveBoundWorktree(context.Background(), parent, root, binding))
	require.NoDirExists(t, root)
}

func TestB119OwnedWorktreeCreationAndCleanup(t *testing.T) {
	parent, _ := b119Repo(t)
	path := filepath.Join(t.TempDir(), "created")
	creator := NewGitWorktreeCreator()
	binding, err := creator.CreateOwnedWorktree(context.Background(), parent, path, "b119-owned")
	require.NoError(t, err)
	require.NoError(t, creator.RemoveBoundWorktree(context.Background(), parent, path, binding))
	require.NoDirExists(t, path)
}

func TestB119RejectedOwnedCreationClosesReservationBeforeRollback(t *testing.T) {
	parent, _ := b119Repo(t)
	path := filepath.Join(t.TempDir(), "rejected")
	ctx := context.Background()
	common, err := worktreeCommonDir(ctx, parent)
	require.NoError(t, err)
	before, err := worktreeRegistrations(common)
	require.NoError(t, err)
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if len(args) == 5 && args[0] == "worktree" && args[1] == "add" {
			args = append([]string(nil), args...)
			args[4] = "b119-unexpected-branch"
		}
		return worktreeGitCommand(ctx, name, args...)
	}}

	_, err = creator.CreateOwnedWorktree(ctx, parent, path, "b119-requested-branch")
	require.ErrorContains(t, err, "branch")
	require.NoDirExists(t, path)
	registrations, err := worktreeRegistrations(common)
	require.NoError(t, err)
	require.Equal(t, before, registrations)
}
