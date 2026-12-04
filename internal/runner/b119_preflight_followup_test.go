package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB119_FailedPreflightDoesNotReserveWorktree(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(t.TempDir(), "candidate")
	_, err := NewGitWorktreeCreator().CreateOwnedWorktree(context.Background(), parent, path, "b119-preflight")
	require.Error(t, err)
	require.NoDirExists(t, path, "preflight failure must not block the next attempt")
}

func TestB119_FailedRegistrationPreflightDoesNotReserveWorktree(t *testing.T) {
	parent := t.TempDir()
	cmd := exec.Command("git", "init", "-q", parent)
	require.NoError(t, cmd.Run())
	require.NoError(t, os.WriteFile(filepath.Join(parent, ".git", "worktrees"), []byte("not a directory"), 0600))
	path := filepath.Join(t.TempDir(), "candidate")
	_, err := NewGitWorktreeCreator().CreateOwnedWorktree(context.Background(), parent, path, "b119-registration")
	require.Error(t, err)
	require.NoDirExists(t, path)
}
