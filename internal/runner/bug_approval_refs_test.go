package runner

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

// An approved reference beside a contradicting one identifies two artifacts,
// whichever side carries the pair and whichever comes first.
func TestTC005EvidenceMatchNeedsExactlyOneReferencePerSide(t *testing.T) {
	const kind = "bug_review_material_dispositions"
	approved := workercontrol.EvidenceRef{Kind: kind, Pointer: "approved.json", Summary: "sha256:aa"}
	other := workercontrol.EvidenceRef{Kind: kind, Pointer: "other.json", Summary: "sha256:bb"}
	one := []workercontrol.EvidenceRef{approved}
	require.NoError(t, matchingBugEvidence(one, one, kind))
	for _, pair := range [][]workercontrol.EvidenceRef{{approved, other}, {other, approved}, {approved, approved}} {
		require.Error(t, matchingBugEvidence(pair, one, kind), "current %v", pair)
		require.Error(t, matchingBugEvidence(one, pair, kind), "prior %v", pair)
	}
	require.Error(t, matchingBugEvidence(one, nil, kind))
	require.Error(t, matchingBugEvidence(nil, one, kind))
}
