package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestB119IdentityOnlyRetryRejectsMissingCheckoutBeforeAcceptance(t *testing.T) {
	parent, linked := b119Repo(t)
	in := newB119Ingest(t, parent)
	binding, err := checkout.Bind(context.Background(), linked)
	require.NoError(t, err)
	encoded, err := binding.Encode()
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("E01-F01", "feature", "research", "research", []byte(b119Envelope))
	require.NoError(t, err)
	digest, err = gaterun.BindSelectedCheckout(digest, encoded)
	require.NoError(t, err)
	dir, err := gaterun.RunDir(parent, "identity-only")
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: "identity-only", EntityKey: "E01-F01", EntityType: "feature", SourceStatus: "research", Gate: "research", OperationDigest: digest, EvidenceRoot: encoded})
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(filepath.Dir(filepath.Dir(linked))))
	_, err = IngestSelectedGateResult(context.Background(), in.request("identity-only", ""), ResearchSelection{})
	require.Error(t, err)
	_, accepted, err := gaterun.ReadResult(dir)
	require.NoError(t, err)
	require.False(t, accepted)
	require.Empty(t, in.transitions.seen)
}
