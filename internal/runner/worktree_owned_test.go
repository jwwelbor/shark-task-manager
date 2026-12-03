package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
)

func TestB119R10RemovalRetriesAnInterruptedQuarantine(t *testing.T) {
	parent, linked := b119Repo(t)
	worktreeRoot := filepath.Dir(filepath.Dir(linked))
	ctx := context.Background()
	binding, err := checkout.Bind(ctx, linked)
	require.NoError(t, err)
	private := worktreeQuarantine(worktreeRoot, binding)
	require.NoError(t, os.Mkdir(filepath.Dir(private), 0o700))
	b119Git(t, parent, "worktree", "move", worktreeRoot, private)
	require.NoDirExists(t, worktreeRoot)
	require.DirExists(t, private)

	require.NoError(t, NewGitWorktreeCreator().RemoveBoundWorktree(ctx, parent, worktreeRoot, binding))
	require.NoDirExists(t, private)
	require.NoDirExists(t, worktreeRoot)
}
