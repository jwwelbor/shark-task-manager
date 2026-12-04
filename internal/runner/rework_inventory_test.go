package runner

// TC-C23: sharing the untracked listing must not change the bug candidate
// inventory digest of an existing checkout shape.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goldenBugInventory was computed by the inventory before the listing was
// shared.
const goldenBugInventory = "dad24e888f0a4eafef2bf2c22ff8e4552440b4790a2f8ecc0c53df31eb8f182e"

func TestB092_C23_BugInventoryDigestUnchanged(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	reworkWrite(t, root, "source.txt", "staged\n")
	reworkGit(t, root, "add", "source.txt")
	reworkWrite(t, root, "source.txt", "unstaged\n")
	reworkWrite(t, root, "b/new.txt", "new\n")
	reworkWrite(t, root, "a.txt", "a\n")
	reworkWrite(t, root, ".shark/runs/run-a/result.json", "{}")
	require.NoError(t, os.Symlink("a.txt", filepath.Join(root, "link")))
	reworkGit(t, root, "worktree", "add", "-q", "--detach", filepath.Join(root, DefaultWorktreeBaseDir, "child"))

	digest, err := ReviewSourceInventory(context.Background(), root)

	require.NoError(t, err)
	assert.Equal(t, goldenBugInventory, digest)
}
