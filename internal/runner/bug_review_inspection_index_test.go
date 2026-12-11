package runner

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC007InspectionIndexReusedForEachAngle(t *testing.T) {
	id := bugReviewIdentity{Commit: "commit", Tree: "tree", Diff: "diff", Plan: "plan"}
	pred := &bugPredecessor{scope: bugCandidateScope{CandidateCommit: id.Commit, CandidateTree: id.Tree, DiffSHA256: id.Diff, RepairPlanSHA256: id.Plan}, angles: map[string]bugAngle{}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		pred.angles[name] = bugAngle{CandidateIdentity: id, ReviewedFiles: reviewGitPaths{"leaf.go", "input.go"}}
	}
	indexes := make(map[*bugPredecessor]map[string]reviewInspectionIndex)
	unit := bugCarriedUnit{Path: "leaf.go", Inputs: reviewGitPaths{"input.go"}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		require.NoError(t, indexedDirectInspection(indexes, pred, name, unit))
		first := reflect.ValueOf(indexes[pred][name].fresh).Pointer()
		for i := 0; i < 100; i++ {
			require.NoError(t, indexedDirectInspection(indexes, pred, name, unit))
		}
		require.Equal(t, first, reflect.ValueOf(indexes[pred][name].fresh).Pointer())
	}
	require.Len(t, indexes[pred], 6)
	unit.Inputs = []string{"missing.go"}
	require.ErrorContains(t, indexedDirectInspection(indexes, pred, "a", unit), "no direct inspection")
}

func TestTC007SameTreeIsReadOnce(t *testing.T) {
	f := newCreditFixture(t, nil)
	unit := bugCarriedUnit{Path: "leaf-a.md"}
	req := f.fixtureCurrentCapture(f.packet(nil))
	req.EvidenceRoot = f.root
	observer := &reviewWorkObserver{}
	ctx := context.WithValue(context.Background(), reviewWorkObserverKey{}, observer)
	comparison := newReviewComparison(ctx, req, f.scope, []bugCarriedUnit{unit})
	require.NoError(t, comparison.sameEntries(f.predTree, f.predTree, []string{"leaf-a.md"}, true))
	var reads int
	for _, event := range observer.events {
		if event.kind == "tree-read" && event.tree == f.predTree {
			reads++
		}
	}
	require.Equal(t, 1, reads)
}
