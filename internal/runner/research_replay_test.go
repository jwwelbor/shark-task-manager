package runner

// B119 O3/O8: replay rejects a different registration moved onto the bound
// path, stops on an unusable identity without effects, and a first dispatch
// submits exactly once with the configured provider and model.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// TC-O3-moved: a second registered checkout moved onto the bound path has the
// same path, common directory and HEAD but a different registration.
func TestB119O3ReplayBindingRejectsMovedCheckout(t *testing.T) {
	parent, linked := b119Repo(t)
	in := newB119Ingest(t, parent)
	_, err := IngestSelectedGateResult(context.Background(), in.request("run-moved", linked), ResearchSelection{Gated: true})
	require.NoError(t, err)

	wt := filepath.Dir(filepath.Dir(linked))
	spare := filepath.Join(filepath.Dir(wt), "spare")
	b119Git(t, parent, "worktree", "add", "-q", "-b", "spare", spare)
	b119Git(t, parent, "worktree", "remove", "--force", wt)
	b119Git(t, parent, "worktree", "move", spare, wt)

	_, err = IngestSelectedGateResult(context.Background(), in.request("run-moved", ""), ResearchSelection{})
	require.NoError(t, err)
	replayed := in.transitions.seen[len(in.transitions.seen)-1]
	require.NotNil(t, replayed)
	_, err = replayed.Open(context.Background())
	require.ErrorIs(t, err, checkout.ErrMismatch)
}

// TC-O3-corrupt: a pending result whose identity cannot be decoded fails with a
// run-specific error and no transition effect.
func TestB119O3UnusableIdentityStopsWithoutEffects(t *testing.T) {
	parent, linked := b119Repo(t)
	in := newB119Ingest(t, parent)
	_, err := IngestSelectedGateResult(context.Background(), in.request("run-corrupt", linked), ResearchSelection{Gated: true})
	require.NoError(t, err)
	dir, err := gaterun.RunDir(parent, "run-corrupt")
	require.NoError(t, err)
	identity, _, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	identity.EvidenceRoot = "checkout:{not json"
	data, merr := identity.Marshal()
	require.NoError(t, merr)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "identity.json"), data, 0o600))

	before := len(in.transitions.seen)
	_, err = IngestSelectedGateResult(context.Background(), in.request("run-corrupt", ""), ResearchSelection{})
	require.ErrorContains(t, err, "run-corrupt identity is unusable")
	assert.Len(t, in.transitions.seen, before)
}

// TC-O8: one dispatch per stage, with the configured provider selecting the
// dispatcher and the working directory carrying the bound checkout.
func TestB119O8FirstDispatchSubmitsOnce(t *testing.T) {
	parent, linked := b119Repo(t)
	_, launch, err := b119Drive(t, "feature", "research", b119ResearchOutcomes, parent, linked)
	require.NoError(t, err)
	assert.Equal(t, []string{"launch"}, launch.runs, "exactly one submission")
	assert.Equal(t, []string{linked}, launch.dirs)
}
