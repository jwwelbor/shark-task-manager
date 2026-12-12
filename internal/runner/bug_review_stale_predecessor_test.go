package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// applyFailedReview records a complete failed review as parent-applied history
// and leaves f.run/f.digest on it.
func applyFailedReview(t *testing.T, f *creditFixture, run string, noteID, historyID int64) {
	t.Helper()
	applyCompleteReview(t, f, run, "fail", noteID, historyID)
}

// applyPassedReview is applyFailedReview for a complete passing review.
func applyPassedReview(t *testing.T, f *creditFixture, run string, noteID, historyID int64) {
	t.Helper()
	applyCompleteReview(t, f, run, "pass", noteID, historyID)
}

func applyCompleteReview(t *testing.T, f *creditFixture, run, outcome string, noteID, historyID int64) {
	t.Helper()
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	req := tc001CoverageFixtureRun(t, f.root, run, scope, false, outcome, nil)
	build := buildFailedReviewCoverage
	if outcome == "pass" {
		build = buildSuccessfulReviewCoverage
	}
	record, err := build(context.Background(), req, nil)
	require.NoError(t, err)
	_, err = gaterun.CreateReviewCoverage(req.RunDir, record)
	require.NoError(t, err)
	_, err = gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	target, role, ok := fixtureBugRoute("code_review", outcome)
	require.True(t, ok)
	meta, err := json.Marshal(bugApprovalNote{Gate: "code_review", Role: string(role), Outcome: outcome, RunID: run, Digest: digest})
	require.NoError(t, err)
	metadata, from := string(meta), "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", outcome, run, digest)
	f.run, f.digest = run, digest
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: noteID, Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: historyID, FromStatus: &from, ToStatus: target, Notes: &reason})
	tc004BindSummary(t, f)
}

// TC-001 (UAT3 B2): a successor captured against review A must not claim A's
// inspection once a later complete review B was applied, at admission or at the
// QA replay of an acceptance that postdates B. B placed after the acceptance is
// outside the replay window and must not disturb it.
func TestTC001StaleFailedPredecessorIsRefusedAtAdmissionAndQA(t *testing.T) {
	requireStalePredecessorRefused(t, applyFailedReview)
}

// TC-001 (UAT3 B2): the passed predecessor loads through its own path and is
// held to the same latest-applied-review rule as the failed one.
func TestTC001StalePassedPredecessorIsRefusedAtAdmissionAndQA(t *testing.T) {
	requireStalePredecessorRefused(t, applyPassedReview)
}

// requireStalePredecessorRefused credits review A, recorded by applyA, against
// a later review B at admission and on both sides of QA's replay window.
func requireStalePredecessorRefused(t *testing.T, applyA func(*testing.T, *creditFixture, string, int64, int64)) {
	t.Helper()
	fresh := func(t *testing.T) *creditFixture {
		f := newCreditFixture(t, nil)
		f.scope.RepairPlanSHA256 = strings.Repeat("f", 64)
		f.notes, f.history = bugApprovalNotes{}, bugApprovalHistory{}
		return f
	}
	packet := func(f *creditFixture, run, digest string) []byte {
		f.run, f.digest = run, digest
		return f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	}

	t.Run("admission", func(t *testing.T) {
		a := fresh(t)
		applyA(t, a, "review-fail", 1, 2)
		runA, digestA := a.run, a.digest
		require.NoError(t, a.check(packet(a, runA, digestA), a.credit(0)), "A is the immediate review")
		applyFailedReview(t, a, "review-b", 3, 4)
		require.ErrorContains(t, a.check(packet(a, runA, digestA), a.credit(0)), "latest applied review", "admission after B")
	})
	t.Run("qa replay", func(t *testing.T) {
		qa := fresh(t)
		applyA(t, qa, "review-fail", 1, 2)
		runA, digestA := qa.run, qa.digest
		applyFailedReview(t, qa, "review-b", 3, 4)
		credit := qa.acceptSuccessor(7, 7)
		require.ErrorContains(t, qa.check(packet(qa, runA, digestA), credit), "latest applied review", "QA replay of an acceptance after B")
	})
	t.Run("review applied after acceptance", func(t *testing.T) {
		late := fresh(t)
		applyA(t, late, "review-fail", 1, 2)
		runA, digestA := late.run, late.digest
		credit := late.acceptSuccessor(3, 3)
		applyFailedReview(t, late, "review-b", 5, 6)
		require.NoError(t, late.check(packet(late, runA, digestA), credit), "B applied after the accepted review is outside the replay window")
	})
}

// TC-001 (UAT3 B2 sweep): the version 1 loader shares the defect class. A later
// applied review at code_review, even a successful one, supersedes the credited
// review, and the loader's "uninterrupted" test used to see only failures.
func TestTC001V1StalePredecessorRefusedAfterLaterAppliedReview(t *testing.T) {
	f := newCreditFixture(t, nil)
	require.NoError(t, f.check(f.packet(nil), f.credit(0)))
	later := "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "pass", "review-later", strings.Repeat("c", 64))
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 5, FromStatus: &later, ToStatus: "qa", Notes: &reason})
	require.ErrorContains(t, f.check(f.packet(nil), f.credit(0)), "later review")
	require.NoError(t, f.check(f.packet(nil), f.acceptSuccessor(3, 3)), "an entry after the accepted review is outside the replay window")
}
