package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func TestB119R03ExplicitReplayDoesNotMarkReplacement(t *testing.T) {
	const runID = "explicit-replacement"
	r := failFirstIngest(t, runID)
	worktree := filepath.Dir(filepath.Dir(r.Linked))
	researchrig.Git(t, r.Repo, "worktree", "remove", "--force", worktree)
	researchrig.Git(t, r.Repo, "worktree", "add", "--detach", worktree, "HEAD")
	marker := filepath.Join(ingestCheckoutGitDir(t, r, runID), "shark-checkout-marker")
	require.NoFileExists(t, marker)
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	require.Error(t, rigIngest(r, runID, r.Linked, true))
	require.NoFileExists(t, marker)
	r.RequireNoWrites(t)
}

func ingestCheckoutGitDir(t *testing.T, r *researchrig.Rig, runID string) string {
	t.Helper()
	binding, err := checkout.Decode(ingestIdentity(t, r, runID).EvidenceRoot)
	require.NoError(t, err)
	require.NotNil(t, binding)
	return binding.GitDir
}

func TestB119R05ExplicitParentCannotReplayWorkerBoundResult(t *testing.T) {
	const runID = "explicit-parent"
	r := failFirstIngest(t, runID)
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	require.ErrorContains(t, rigIngest(r, runID, r.Parent, true), "conflicts")
	r.RequireNoWrites(t)
	require.NoError(t, rigIngest(r, runID, "", false), "omitting the selection replays the original binding")
	requireAdvanced(t, r)
}

func TestB119R03OrphanResultDoesNotMarkSuppliedCheckout(t *testing.T) {
	const runID = "orphan-replacement"
	r := failFirstIngest(t, runID)
	dir, err := gaterun.RunDir(r.Parent, runID)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(dir, "identity.json")))
	replacement := filepath.Join(r.Base, "unmarked")
	researchrig.Git(t, r.Repo, "worktree", "add", "--detach", replacement, "HEAD")
	marker := filepath.Join(r.Repo, ".git", "worktrees", "unmarked", "shark-checkout-marker")
	require.NoFileExists(t, marker)
	project := filepath.Join(replacement, "sub", "proj")
	r.WriteReport(t, project, researchrig.ValidReport)

	require.ErrorContains(t, rigIngest(r, runID, project, true), "no durable identity binding")
	require.NoFileExists(t, marker)
	r.RequireNoWrites(t)
}
