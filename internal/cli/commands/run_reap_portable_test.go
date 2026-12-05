package commands

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

// Resume and direct apply both use this production reaper after transition.
func TestB119ResumedReaperRemovesOwnedWorktree(t *testing.T) {
	const runID = "reap-portable"
	worktree := bindWorktree(t, t.TempDir(), runID)
	project := filepath.Join(filepath.Dir(worktree), "repo")
	binding, err := checkout.Bind(context.Background(), worktree)
	require.NoError(t, err)
	encoded, err := binding.Encode()
	require.NoError(t, err)
	dir, err := gaterun.RunDir(project, runID)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: "E01-F01", EntityType: "feature", Gate: "research", OperationDigest: "fixture", EvidenceRoot: encoded})
	require.NoError(t, err)
	require.NoError(t, writeCreatedCheckout(project, runID, worktree))
	require.NoError(t, reapCreatedCheckout(context.Background(), runner.NewGitWorktreeCreator(), project, runID))
	require.NoDirExists(t, worktree)
}
