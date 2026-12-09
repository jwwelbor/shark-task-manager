package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestTC002TreePresenceProtectsV2WithoutChangingV1(t *testing.T) {
	f := newCreditFixture(t, nil)
	req := f.fixtureCurrentCapture(f.packet(nil))
	req.EvidenceRoot = f.root
	comparison := newReviewComparison(context.Background(), req, f.scope, []bugCarriedUnit{{Path: "leaf-a.md", Inputs: reviewGitPaths{"absent-input.go"}}})
	require.NoError(t, comparison.sameEntries(f.predTree, f.scope.CandidateTree, []string{"absent-input.go"}, false))
	require.ErrorContains(t, comparison.sameEntries(f.predTree, f.scope.CandidateTree, []string{"absent-input.go"}, true), "no tree entry")
	require.NoError(t, comparison.sameEntries(f.predTree, f.scope.CandidateTree, []string{"leaf-a.md"}, true))
}

func TestTC007TreeEvidenceRequiresPresenceInBothTrees(t *testing.T) {
	f := newCreditFixture(t, func(f *creditFixture, git func(...string) string) {
		require.NoError(t, os.WriteFile(filepath.Join(f.root, "new-input.md"), []byte("new\n"), 0600))
		git("add", "new-input.md")
	})
	req := f.fixtureCurrentCapture(f.packet(nil))
	req.EvidenceRoot = f.root
	unit := bugCarriedUnit{Path: "leaf-a.md", Inputs: reviewGitPaths{"new-input.md"}}
	comparison := newReviewComparison(context.Background(), req, f.scope, []bugCarriedUnit{unit})
	require.ErrorContains(t, comparison.sameEntries(f.predTree, f.scope.CandidateTree, []string{"new-input.md"}, true), "no tree entry")
	require.ErrorContains(t, comparison.sameEntries(f.scope.CandidateTree, f.predTree, []string{"new-input.md"}, true), "no tree entry")
}
