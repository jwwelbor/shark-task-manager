package runner

import (
	"bytes"
	"context"
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

type comparisonFoldState struct {
	last     int64
	seen     map[int64]bool
	latest   *reviewPredecessorSeed
	latestAt int64
}

// latestComparisonSeed locates the latest applied code review predecessor
// with verified coverage or capture evidence for successor-only scoping,
// independent of carry eligibility (such as unlinked findings, plan changes on
// the same baseline, or rework resume markers). Forced transitions still void
// any predecessor they postdate.
func (c *bugCredit) latestComparisonSeed(ctx context.Context, req gatepersist.Request, baseline string) (*reviewPredecessorSeed, error) {
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return nil, err
	}
	lower, err := c.activeReviewResumeBoundary(req, index.notes, index.history)
	if err != nil {
		return nil, err
	}
	if _, err := activeResumeNoteBoundary(req, index.notes, index, lower); err != nil {
		return nil, err
	}
	return c.foldComparisonHistory(ctx, activeHistoryContext{req: req, notes: index.notes, entries: index.history, index: index}, baseline)
}

func (c *bugCredit) foldComparisonHistory(ctx context.Context, b activeHistoryContext, baseline string) (*reviewPredecessorSeed, error) {
	notes := append([]*models.EntityNote(nil), b.notes...)
	sort.SliceStable(notes, func(i, j int) bool { return noteID(notes[i]) < noteID(notes[j]) })
	acc := &comparisonFoldState{seen: map[int64]bool{}}
	for _, note := range notes {
		if err := c.stepComparisonNote(ctx, b, note, acc); err != nil {
			return nil, err
		}
	}
	forced, err := c.activeHistoryCompleteness(b, acc.seen)
	if err != nil {
		return nil, err
	}
	if forced > acc.latestAt {
		return nil, errReviewForcedHistory
	}
	if acc.latest == nil {
		return nil, fmt.Errorf("no uniquely validated comparison predecessor")
	}
	if acc.latest.Baseline != baseline {
		return nil, errReviewPredecessorBaseline
	}
	return acc.latest, nil
}

func (c *bugCredit) stepComparisonNote(ctx context.Context, b activeHistoryContext, note *models.EntityNote, acc *comparisonFoldState) error {
	if note == nil || note.Metadata == nil {
		return nil
	}
	summary, isSummary, err := parseActiveHistorySummary(note)
	if err != nil || !isSummary {
		return err
	}
	state, err := activeHistoryState(b.req, summary)
	if err != nil {
		return err
	}
	applied, err := activeHistoryApplied(state)
	if err != nil || !applied {
		return err
	}
	reason := gatepersist.BoundTransitionReason(summary.Gate, summary.Outcome, summary.RunID, summary.Digest)
	match, err := activeHistoryTransition(b.index.byReason[reason], summary)
	if err != nil {
		return err
	}
	return c.applyComparisonSummary(ctx, b, note, summary, match, state, reason, acc)
}

func (c *bugCredit) applyComparisonSummary(ctx context.Context, b activeHistoryContext, note *models.EntityNote, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState, reason string, acc *comparisonFoldState) error {
	var event activeReviewEvent
	var err error
	if match != nil {
		if c.endID != 0 && match.ID >= c.endID {
			return nil
		}
		acc.last, err = updateActiveHistoryOrder(match, acc.last, acc.seen)
		if err != nil {
			return err
		}
		event, err = c.activeReviewBoundEvent(ctx, b.req, match, b.notes)
	} else {
		if c.appliedAfterAccepted(reason) {
			return nil
		}
		event, err = c.activeReviewNoTransition(ctx, b.req, summary, note, state)
	}
	if err != nil {
		return err
	}
	if summary.Gate == "code_review" {
		seed := event.seed
		if seed == nil {
			seed = c.trustedComparisonSeed(ctx, b.req, summary, match, state)
		}
		acc.latest, acc.latestAt = seed, acc.last
	}
	return nil
}

func (c *bugCredit) trustedComparisonSeed(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState) *reviewPredecessorSeed {
	var source string
	if match != nil {
		var err error
		source, err = activeHistorySource(req, summary)
		if err != nil {
			return nil
		}
	} else {
		source = state.SourceStatus
	}
	dir, data, err := intervalEventArtifacts(req, summary, source)
	if err != nil {
		return nil
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return nil
	}
	prior := req
	prior.Session = gatepersist.Session{}
	prior.RunDir, prior.EnvelopeJSON, prior.EvidenceRoot = dir, data, identity.EvidenceRoot
	prior.RunID, prior.Gate, prior.SourceStatus = summary.RunID, summary.Gate, identity.SourceStatus
	prior.OutcomeKey, prior.Role = summary.Outcome, gateresult.OutcomeRole(summary.Role)
	prior.PlanRoot, prior.PlanCommit, prior.PlanBlob = identity.PlanRoot, identity.PlanCommit, identity.PlanBlob
	if verifyBugEvidenceRoot(ctx, prior) != nil {
		return nil
	}
	_, hasCoverage, err := gaterun.ReadReviewCoverage(prior.RunDir)
	if err != nil {
		return nil
	}
	if hasCoverage {
		if verifyCoverageReceipt(ctx, prior, prior.Role == gateresult.RoleSuccess) != nil {
			return nil
		}
		return capturePredecessorSeed(prior, summary)
	}
	return trustedCaptureComparisonSeed(prior, summary)
}

func trustedCaptureComparisonSeed(prior gatepersist.Request, summary bugIntervalSummary) *reviewPredecessorSeed {
	receipt, scope, ok := loadVerifiedCaptureScope(prior)
	if !ok {
		return nil
	}
	source := receipt.CandidateCommit
	if scope.Source != nil {
		source = scope.Source.SourceCommit
	}
	return &reviewPredecessorSeed{
		RunID:           summary.RunID,
		OperationDigest: summary.Digest,
		Commit:          receipt.CandidateCommit,
		Tree:            receipt.CandidateTree,
		SourceCommit:    source,
		PlanDigest:      receipt.PlanDigest,
		Baseline:        receipt.Baseline,
		Snapshot:        scope.Source != nil,
	}
}

func loadVerifiedCaptureScope(prior gatepersist.Request) (*gaterun.CaptureReceipt, bugCandidateScope, bool) {
	var scope bugCandidateScope
	receipt, exists, err := gaterun.ReadCaptureReceipt(prior.RunDir)
	if err != nil || !exists || !captureIdentityMatches(receipt, prior) {
		return nil, scope, false
	}
	scopeData, exists, err := gaterun.ReadCaptureScope(prior.RunDir)
	if err != nil || !exists {
		return nil, scope, false
	}
	if decodeReviewJSON(scopeData, &scope) != nil || !captureScopeMatches(receipt, scope, scopeData) {
		return nil, scope, false
	}
	return receipt, scope, verifyCaptureEvidenceScope(prior, receipt, scope, scopeData)
}

func verifyCaptureEvidenceScope(prior gatepersist.Request, receipt *gaterun.CaptureReceipt, scope bugCandidateScope, scopeData []byte) bool {
	if verifyCapturePaths(prior, scope, receipt) != nil {
		return false
	}
	if _, evData, err := readBugEvidence(prior, "bug_review_scope"); err == nil && !bytes.Equal(evData, scopeData) {
		return false
	}
	return true
}
