package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestSuccessorOnlyPathsRequireDirectFreshInspection(t *testing.T) {
	f := newCreditFixture(t, nil)
	delta := f.delta
	delta.ChangedFiles = reviewGitPaths{"leaf-b.md", "restored.go"}
	rawDelta, err := json.Marshal(delta)
	require.NoError(t, err)
	f.scope.SuccessorDelta = rawDelta

	// Full-fresh angle packet (carried_units empty) must directly cover restored.go.
	fullFreshMissing := f.packet(func(a *bugAngle) {
		a.CarriedUnits = nil
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md"}
	})
	err = validateBugReviewAnglesWith(fullFreshMissing, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", nil)
	require.ErrorContains(t, err, `coverage incomplete: missing "restored.go"`)

	// Partial omission with carried_units reports only the omitting angles in manifest/required order.
	var partialAngles map[string]bugAngle
	require.NoError(t, json.Unmarshal(f.packet(nil), &partialAngles))
	a := partialAngles["a"]
	a.ReviewedFiles = reviewGitPaths{"leaf-b.md", "restored.go"}
	partialAngles["a"] = a
	partialPacket, err := json.Marshal(partialAngles)
	require.NoError(t, err)
	err = validateBugReviewAnglesWith(partialPacket, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", func(string, bugCarriedUnit) error { return nil })
	require.Error(t, err)
	require.NotContains(t, err.Error(), `angle a: coverage incomplete`)
	for _, name := range []string{"b", "c", "d", "e", "f"} {
		require.ErrorContains(t, err, "angle "+name+`: coverage incomplete: missing "restored.go"`)
	}

	// Positive control: all 6 angles cover restored.go directly while carrying leaf-a.md.
	goodPacket := f.packet(func(a *bugAngle) {
		a.ReviewedFiles = reviewGitPaths{"leaf-b.md", "restored.go"}
	})
	require.NoError(t, validateBugReviewAnglesWith(goodPacket, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", func(string, bugCarriedUnit) error { return nil }))

	// CLI single-reviewer fallback must also include successor-only paths.
	cliBad := &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}, reviewedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	require.ErrorContains(t, cliBad.validateCLI(f.scope), `coverage incomplete: missing "restored.go"`)
	cliGood := &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}, reviewedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md", "restored.go"}}
	require.NoError(t, cliGood.validateCLI(f.scope))
}

func TestSuccessorOnlyPreviewPreservesBaselineArithmeticAndRejectsUninspectedReceipt(t *testing.T) {
	f := newCreditFixture(t, nil)
	delta := f.delta
	delta.ChangedFiles = reviewGitPaths{"leaf-b.md", "restored.go", "temp.go"}
	rawDelta, err := json.Marshal(delta)
	require.NoError(t, err)
	f.scope.SuccessorDelta = rawDelta

	assertSuccessorOnlyPreviewCounts(t, f)
	assertHistoricalReceiptRejectsOmittedSuccessorOnly(t, f, delta, rawDelta)
}

func assertSuccessorOnlyPreviewCounts(t *testing.T, f *creditFixture) {
	t.Helper()
	preview := &ReviewPreview{Units: []ReviewPreviewUnit{}, Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	units := previewProposals{}
	for _, name := range reviewAngleNames {
		units[name] = map[string]bugCarriedUnit{}
	}
	req := f.fixtureCurrentCapture(f.packet(nil))
	evaluatePreview(context.Background(), req, f.scope, f.credit(0), nil, units, preview, previewCapture{}, "test-fresh")
	require.Equal(t, 2, preview.FreshCount)
	require.Equal(t, 0, preview.CarriedCount)
	require.Equal(t, 2, preview.FreshCount+preview.CarriedCount)
	require.Equal(t, []string{"restored.go", "temp.go"}, preview.SuccessorOnlyPaths)
	require.Equal(t, 2, preview.SuccessorOnlyCount)
	previewMixed := &ReviewPreview{
		Units:              []ReviewPreviewUnit{{Path: "leaf-a.md", Angle: "a", Disposition: "carried"}, {Path: "leaf-b.md", Angle: "a", Disposition: "fresh"}},
		SuccessorOnlyPaths: []string{"restored.go", "temp.go"},
		SuccessorOnlyCount: 2,
	}
	countPreviewPaths(previewMixed, f.scope.ChangedFiles)
	require.Equal(t, 1, previewMixed.FreshCount)
	require.Equal(t, 1, previewMixed.CarriedCount)
}

func assertHistoricalReceiptRejectsOmittedSuccessorOnly(t *testing.T, f *creditFixture, delta bugSuccessorDelta, rawDelta json.RawMessage) {
	t.Helper()
	_ = f.seedCreditedSuccessor(3, f.packet(nil))
	priorDir, err := gaterun.ExistingRunDir(f.root, "review-c")
	require.NoError(t, err)
	priorEnv, exists, err := gaterun.ReadResult(priorDir)
	require.NoError(t, err)
	require.True(t, exists)
	priorReq := gatepersist.Request{EntityKey: "B001", RunDir: priorDir, EvidenceRoot: f.root, EnvelopeJSON: priorEnv}
	err = verifyReceiptSuccessorOnlyCoverage(priorReq, f.scope)
	require.ErrorContains(t, err, `angle a: coverage incomplete: missing "restored.go"`)

	g := newCreditFixture(t, nil)
	g.scope.SuccessorDelta = rawDelta
	var partialAngles map[string]bugAngle
	require.NoError(t, json.Unmarshal(g.packet(func(a *bugAngle) {
		a.CarriedUnits = nil
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md"}
	}), &partialAngles))
	pred := &bugPredecessor{scope: g.scope, angles: partialAngles}
	indexes := make(map[*bugPredecessor]map[string]reviewInspectionIndex)
	require.False(t, allAnglesFresh(pred, append([]string{}, g.scope.ChangedFiles...), indexes) && len(successorOnlyPaths(g.scope.ChangedFiles, &delta)) == 0)
}
