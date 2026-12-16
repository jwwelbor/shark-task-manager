package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRetainedBugWorktreeRequiresUnambiguousCheckout(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	path, err := RetainedBugWorktree(context.Background(), root, "B001")
	require.NoError(t, err)
	require.Empty(t, path)
	base := filepath.Join(root, DefaultWorktreeBaseDir)
	require.NoError(t, os.MkdirAll(base, 0700))
	first := filepath.Join(base, "first")
	reworkGit(t, root, "worktree", "add", "-q", "-b", "shark-run-B001-1", first)
	path, err = RetainedBugWorktree(context.Background(), root, "B001")
	require.NoError(t, err)
	require.Equal(t, first, path)
	otherProject := filepath.Join(root, "other-project")
	require.NoError(t, os.MkdirAll(filepath.Join(otherProject, DefaultWorktreeBaseDir), 0700))
	other := filepath.Join(otherProject, DefaultWorktreeBaseDir, "other")
	reworkGit(t, root, "worktree", "add", "-q", "-b", "shark-run-B001-other", other)
	path, err = RetainedBugWorktree(context.Background(), root, "B001")
	require.NoError(t, err)
	require.Equal(t, first, path, "a sibling project worktree must not be reused")
	second := filepath.Join(base, "second")
	reworkGit(t, root, "worktree", "add", "-q", "-b", "shark-run-B001-2", second)
	_, err = RetainedBugWorktree(context.Background(), root, "B001")
	require.ErrorContains(t, err, "multiple retained worktrees")
}
