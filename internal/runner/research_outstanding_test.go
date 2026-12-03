package runner

// B119 O4: an accepted non-bug research result whose transition did not apply
// is reported so its checkout is kept; a failure before anything was
// persisted reports nothing to resume.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

func outstandingStage(t *testing.T, project string, binding *checkout.Binding) spawnStage {
	t.Helper()
	return spawnStage{
		stageRun: stageRun{key: "E01-F01", status: "research", opts: RunOptions{EntityType: "feature", ProjectRoot: project, RunID: "run1", ResearchCheckout: binding}},
		stageN:   1,
	}
}

func TestB119R12IdentityOnlyDoesNotAdvertiseResume(t *testing.T) {
	project := t.TempDir()
	binding := &checkout.Binding{Root: "/wt/proj", GitDir: "/g", Marker: "m"}
	stage := outstandingStage(t, project, binding)

	require.Nil(t, outstandingFor(stage), "nothing persisted yet: nothing to resume")

	runID := gateStageRunID("run1", "E01-F01", 1)
	dir, err := gaterun.RunDir(project, runID)
	require.NoError(t, err)
	encoded, err := binding.Encode()
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("E01-F01", "feature", "research", "research", []byte(b119Envelope))
	require.NoError(t, err)
	digest, err = gaterun.BindSelectedCheckout(digest, encoded)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: "E01-F01", EntityType: "feature", SourceStatus: "research", Gate: "research", OperationDigest: digest, EvidenceRoot: encoded})
	require.NoError(t, err)

	require.Nil(t, outstandingFor(stage), "identity alone has no result to resume")
	_, err = gaterun.CreateResult(dir, []byte(b119Envelope))
	require.NoError(t, err)

	got := outstandingFor(stage)
	require.NotNil(t, got, "an accepted result with an unapplied transition must be reported")
	require.Equal(t, OutstandingTransition{EntityKey: "E01-F01", RunID: runID, CheckoutPath: "/wt/proj"}, *got)

	require.Nil(t, outstandingFor(outstandingStage(t, project, nil)), "no selected checkout, nothing to retain")
}

func TestB119O4UnreadableRunIdentityRetainsCheckout(t *testing.T) {
	project := t.TempDir()
	binding := &checkout.Binding{Root: "/wt/proj", GitDir: "/g", Marker: "m"}
	stage := outstandingStage(t, project, binding)
	runID := gateStageRunID("run1", "E01-F01", 1)
	dir, err := gaterun.RunDir(project, runID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "identity.json"), 0o700))

	require.Equal(t, &OutstandingTransition{EntityKey: "E01-F01", RunID: runID, CheckoutPath: binding.Root, RecoveryUncertain: true}, outstandingFor(stage))
}
