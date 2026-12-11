package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestActiveReviewFindingsRequireFreshPrimaryAndReactivate(t *testing.T) {
	state := newActiveReviewFindings()
	finding := bugReviewDecision{File: "a.go", Rule: "R1", RelatedFiles: json.RawMessage(`["shared.go"]`)}
	require.NoError(t, state.observe(activeReviewEvent{complete: true, findings: []bugReviewDecision{finding}}))
	require.Error(t, state.requireUnaffected(bugCarriedUnit{Path: "other.go", Inputs: []string{"shared.go"}}))
	for _, event := range []activeReviewEvent{
		{},
		{complete: false, fresh: map[string]bool{"a.go": true}},
		{complete: true, fresh: map[string]bool{"other.go": true}},
		{complete: true, fresh: map[string]bool{"a.go": true}, findings: []bugReviewDecision{finding}},
	} {
		require.NoError(t, state.observe(event))
		require.Error(t, state.requireUnaffected(bugCarriedUnit{Path: "a.go"}))
	}
	require.NoError(t, state.observe(activeReviewEvent{complete: true, fresh: map[string]bool{"a.go": true}}))
	require.NoError(t, state.requireUnaffected(bugCarriedUnit{Path: "a.go"}))
	require.NoError(t, state.observe(activeReviewEvent{complete: true, findings: []bugReviewDecision{finding}}))
	require.Error(t, state.requireUnaffected(bugCarriedUnit{Path: "shared.go"}))
}

func TestActiveReviewFindingsRejectUnknownScope(t *testing.T) {
	state := newActiveReviewFindings()
	require.Error(t, state.observe(activeReviewEvent{complete: true, findings: []bugReviewDecision{{File: "a.go", Rule: "R1"}}}))
	require.Error(t, state.observe(activeReviewEvent{complete: true, findings: []bugReviewDecision{{File: "a.go", RelatedFiles: json.RawMessage(`[]`)}}}))
}

func TestFreshPrimaryRequiresAllSixDirectInspections(t *testing.T) {
	pred := &bugPredecessor{angles: map[string]bugAngle{}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		pred.angles[name] = bugAngle{ReviewedFiles: reviewGitPaths{"a.go"}}
	}
	indexes := func() map[*bugPredecessor]map[string]reviewInspectionIndex {
		return make(map[*bugPredecessor]map[string]reviewInspectionIndex)
	}
	require.True(t, allAnglesInspected(indexes(), pred, "a.go"))
	angle := pred.angles["a"]
	angle.CarriedUnits = []bugCarriedUnit{{Path: "a.go"}}
	pred.angles["a"] = angle
	require.False(t, allAnglesInspected(indexes(), pred, "a.go"))
	delete(pred.angles, "a")
	require.False(t, allAnglesInspected(indexes(), pred, "a.go"))
}

func TestActiveReviewUnknownBarrierNeedsCompleteFullFreshReview(t *testing.T) {
	state := newActiveReviewFindings()
	require.NoError(t, state.observe(activeReviewEvent{unknown: true}))
	unit := bugCarriedUnit{Path: "a.go"}
	require.Error(t, state.requireUnaffected(unit))
	require.NoError(t, state.observe(activeReviewEvent{fullFresh: true}))
	require.Error(t, state.requireUnaffected(unit))
	require.NoError(t, state.observe(activeReviewEvent{complete: true, fullFresh: true}))
	require.NoError(t, state.requireUnaffected(unit))
}

func TestActiveReviewAngleFindingPreventsClearance(t *testing.T) {
	state := newActiveReviewFindings()
	finding := bugReviewDecision{File: "a.go", Rule: "R1", RelatedFiles: json.RawMessage(`[]`)}
	require.NoError(t, state.observe(activeReviewEvent{complete: true, findings: []bugReviewDecision{finding}}))
	key := activeFindingKey{path: "a.go", rule: "R1"}
	require.NoError(t, state.observe(activeReviewEvent{complete: true, fresh: map[string]bool{"a.go": true}, angleFindings: map[activeFindingKey]bool{key: true}}))
	require.Error(t, state.requireUnaffected(bugCarriedUnit{Path: "a.go"}))
}

func TestActiveReviewEventRequiresReceipt(t *testing.T) {
	req := tc001CoverageFixture(t)
	_, err := activeReviewEventFromReceipt(context.Background(), req)
	require.ErrorContains(t, err, "coverage receipt")
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	event, err := activeReviewEventFromReceipt(context.Background(), req)
	require.NoError(t, err)
	require.True(t, event.complete, "validated v3 coverage is complete")
}

func TestUnknownEventCannotClearKnownFinding(t *testing.T) {
	state := newActiveReviewFindings()
	finding := bugReviewDecision{File: "a.go", Rule: "R1", RelatedFiles: json.RawMessage(`[]`)}
	require.NoError(t, state.observe(activeReviewEvent{complete: true, findings: []bugReviewDecision{finding}}))
	require.NoError(t, state.observe(activeReviewEvent{complete: true, unknown: true, fresh: map[string]bool{"a.go": true}}))
	require.Len(t, state.impacts, 1)
}

func TestOrderedActiveReviewEventsRejectUnprovenOrderAndDedupeReplay(t *testing.T) {
	finding := bugReviewDecision{File: "a.go", Rule: "R1", RelatedFiles: json.RawMessage(`[]`)}
	events := []orderedActiveReviewEvent{
		{order: 2, run: "r1", digest: "d1", event: activeReviewEvent{complete: true, findings: []bugReviewDecision{finding}}},
		{order: 3, run: "r1", digest: "d1", event: activeReviewEvent{complete: true, fresh: map[string]bool{"a.go": true}}},
	}
	state, err := foldOrderedActiveReviewEvents(events)
	require.NoError(t, err)
	require.Error(t, state.requireUnaffected(bugCarriedUnit{Path: "a.go"}), "replay must not clear finding")
	events[1].order = 1
	_, err = foldOrderedActiveReviewEvents(events)
	require.ErrorContains(t, err, "order")
}
