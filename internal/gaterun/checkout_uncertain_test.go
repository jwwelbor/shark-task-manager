package gaterun

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/stretchr/testify/require"
)

func TestB119CheckoutDependencyRejectsUnverifiableIdentity(t *testing.T) {
	project := t.TempDir()
	binding := checkout.Binding{Root: "/worktree", GitDir: "/git", Marker: "marker"}
	journal, err := LockCheckoutRuns(context.Background(), project, binding)
	require.NoError(t, err)
	defer func() { require.NoError(t, journal.Close()) }()
	require.NoError(t, journal.Track("dependent"))
	dir, err := RunDir(project, "dependent")
	require.NoError(t, err)
	_, err = CreateResult(dir, []byte(`{"kind":"final"}`))
	require.NoError(t, err)
	_, err = CreateIdentity(dir, RunIdentity{RunID: "dependent", EntityKey: "E01-F01", EntityType: "feature", Gate: "research", OperationDigest: "unverified"})
	require.NoError(t, err)
	_, err = journal.Pending()
	require.Error(t, err, "an accepted result with unverifiable identity must retain the checkout")
}
