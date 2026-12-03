package runner

import (
	"context"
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
