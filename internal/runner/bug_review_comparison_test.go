package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReviewComparisonIndexesOnceAcrossAngles(t *testing.T) {
	f := newCreditFixture(t, nil)
	packet := f.packet(func(angle *bugAngle) { angle.CarriedUnits[0].Version = 2 })
	req := f.fixtureCurrentCapture(packet)
	req.EvidenceRoot = f.root
	var angles map[string]bugAngle
	require.NoError(t, json.Unmarshal(packet, &angles))
	unit := angles["a"].CarriedUnits[0]
	for _, phase := range []string{"admission", "qa"} {
		t.Run(phase, func(t *testing.T) {
			comparison := newReviewComparison(context.Background(), req, f.scope, []bugCarriedUnit{unit})
			pred := &bugPredecessor{scope: bugCandidateScope{CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree}}
			for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
				require.NoError(t, comparison.declared(angle, unit))
				require.NoError(t, comparison.verifyAncestry(pred, 2))
				require.NoError(t, comparison.sameEntries(f.predTree, f.scope.CandidateTree, []string{"leaf-a.md"}))
			}
			require.Equal(t, 1, comparison.manifestReads)
			require.Equal(t, 1, comparison.ancestryReads)
			require.Equal(t, 2, comparison.treeReads, "one indexed read per compared tree")
		})
	}
}

func TestReviewTreeIndexPreservesLiteralPathBytes(t *testing.T) {
	entries := map[string]string{}
	data := []byte("100644 blob abc\tspace and\ttab\x00" + "100755 blob def\tline\n" + string([]byte{0xff}) + "\x00")
	require.NoError(t, indexReviewTree(entries, data))
	require.Equal(t, "100644 blob abc", entries["space and\ttab"])
	require.Equal(t, "100755 blob def", entries["line\n"+string([]byte{0xff})])
	require.Error(t, indexReviewTree(map[string]string{}, []byte("truncated")))
}
