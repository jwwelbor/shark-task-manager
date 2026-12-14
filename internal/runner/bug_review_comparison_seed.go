package runner

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

var errReviewComparisonUnverified = errors.New("required predecessor comparison could not be verified")

type comparisonAnchor struct {
	required   bool
	seed       *reviewPredecessorSeed
	additional []*reviewPredecessorSeed
}

type comparisonFoldState struct {
	last           int64
	firstHistoryID int64
	seen           map[int64]bool
	required       bool
	anchors        []*reviewPredecessorSeed
	err            error
}

func (s *comparisonFoldState) recordHistoryEntry(entry *models.EntityHistory) {
	if entry == nil {
		return
	}
	s.last = entry.ID
	if s.firstHistoryID == 0 || entry.ID < s.firstHistoryID {
		s.firstHistoryID = entry.ID
	}
}

func (s *comparisonFoldState) fail(err error) {
	s.required = true
	s.anchors = nil
	s.err = err
}

func (s *comparisonFoldState) anchorsForBaseline(baseline string) []*reviewPredecessorSeed {
	var matching []*reviewPredecessorSeed
	for _, anchor := range s.anchors {
		if anchor != nil && anchor.Baseline == baseline {
			matching = append(matching, anchor)
		}
	}
	return matching
}

func (s *comparisonFoldState) replaceBaselineAnchors(baseline string, next []*reviewPredecessorSeed) {
	kept := make([]*reviewPredecessorSeed, 0, len(s.anchors)+len(next))
	for _, anchor := range s.anchors {
		if anchor != nil && anchor.Baseline != baseline {
			kept = append(kept, anchor)
		}
	}
	kept = append(kept, next...)
	s.anchors = kept
	s.required = len(s.anchors) > 0
	s.err = nil
}

func (s *comparisonFoldState) appendBaselineAnchor(seed *reviewPredecessorSeed) {
	for _, existing := range s.anchors {
		if existing != nil && existing.Baseline == seed.Baseline && existing.Commit == seed.Commit && existing.Tree == seed.Tree {
			return
		}
	}
	s.anchors = append(s.anchors, seed)
	s.required = true
}

// latestComparisonAnchor returns the verified comparison predecessor anchor(s) from
// the single active-history fold. Force transitions void carry eligibility in
// latestReviewSeed, never comparison obligations.
func (c *bugCredit) latestComparisonAnchor(ctx context.Context, req gatepersist.Request, baseline string) (comparisonAnchor, error) {
	if !c.activeHistoryLoaded {
		_, _ = c.activeFindingHistory(ctx, req)
	}
	if c.comparisonErr != nil {
		return comparisonAnchor{}, c.comparisonErr
	}
	comp := c.comparisonState
	if comp == nil {
		return comparisonAnchor{}, errReviewComparisonUnverified
	}
	if comp.err != nil {
		return comparisonAnchor{required: true}, comp.err
	}
	matching := comp.anchorsForBaseline(baseline)
	if !comp.required || len(matching) == 0 {
		return comparisonAnchor{}, nil
	}
	return comparisonAnchor{required: true, seed: matching[0], additional: matching[1:]}, nil
}

func (c *bugCredit) comparisonHistoryCompleteness(b activeHistoryContext, seen map[int64]bool, comp *comparisonFoldState) error {
	for _, entry := range b.entries {
		if entry == nil || comp.seen[entry.ID] || !missingActiveHistorySummary(entry, seen) {
			continue
		}
		if comp.firstHistoryID != 0 && entry.ID > comp.firstHistoryID {
			return fmt.Errorf("review transition has no ordered summary")
		}
		if !isPreV2UncapturedTransition(b.req, entry) {
			return fmt.Errorf("review transition has no ordered summary")
		}
	}
	return nil
}

func isPreV2UncapturedTransition(req gatepersist.Request, entry *models.EntityHistory) bool {
	if entry == nil || entry.Notes == nil {
		return false
	}
	match := bugBoundGateEvent.FindStringSubmatch(*entry.Notes)
	if match == nil {
		return false
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(root, match[3])
	if err != nil {
		return false
	}
	if !isPreV2AppliedState(dir, req, match) {
		return false
	}
	return runHasNoCaptureOrCoverage(dir)
}

func isPreV2AppliedState(dir string, req gatepersist.Request, match []string) bool {
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists {
		return false
	}
	if state.PersistenceState != gaterun.PersistenceStateTransitioned || state.AdmissionVersion != gatepersist.BoundAdmissionVersion {
		return false
	}
	return state.RunID == match[3] && state.EntityKey == req.EntityKey && state.EntityType == string(req.EntityType) && state.Gate == match[1] && state.OperationDigest == match[4]
}

func runHasNoCaptureOrCoverage(dir string) bool {
	_, hasCap, capErr := gaterun.ReadCaptureReceipt(dir)
	if capErr != nil || hasCap {
		return false
	}
	_, hasCov, covErr := gaterun.ReadReviewCoverage(dir)
	return covErr == nil && !hasCov
}

func (c *bugCredit) requireExpectedComparison(ctx context.Context, req gatepersist.Request, scope bugCandidateScope) error {
	if c == nil || !c.hasParentReaders() || c.route == nil {
		return nil
	}
	anchor, err := c.latestComparisonAnchor(ctx, req, scope.BaseCommit)
	if err != nil {
		return err
	}
	if !anchor.required || anchor.seed == nil {
		return nil
	}
	anchors := append([]*reviewPredecessorSeed{anchor.seed}, anchor.additional...)
	return matchExpectedComparisonAnchors(anchors, scope)
}

func matchExpectedComparisonAnchors(anchors []*reviewPredecessorSeed, scope bugCandidateScope) error {
	if len(anchors) == 0 {
		return nil
	}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil || delta == nil {
		return fmt.Errorf("missing required predecessor comparison against %s", anchors[0].RunID)
	}
	if delta.PredecessorCommit != anchors[0].Commit || delta.PredecessorTree != anchors[0].Tree {
		return fmt.Errorf("predecessor comparison does not match latest applied review %s", anchors[0].RunID)
	}
	if len(delta.AdditionalPredecessors) != len(anchors)-1 {
		return fmt.Errorf("missing required intermediate predecessor comparison")
	}
	for i, extra := range anchors[1:] {
		got := delta.AdditionalPredecessors[i]
		if got.PredecessorCommit != extra.Commit || got.PredecessorTree != extra.Tree {
			return fmt.Errorf("intermediate predecessor comparison does not match applied review %s", extra.RunID)
		}
	}
	return nil
}

func (c *bugCredit) stepPreResumeComparisonNote(ctx context.Context, b activeHistoryContext, note *models.EntityNote, summary bugIntervalSummary, comp *comparisonFoldState) error {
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
	return c.applyPreResumeComparisonSummary(ctx, b, note, summary, match, state, reason, comp)
}

func (c *bugCredit) applyPreResumeComparisonSummary(ctx context.Context, b activeHistoryContext, note *models.EntityNote, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState, reason string, comp *comparisonFoldState) error {
	var event activeReviewEvent
	var err error
	if match != nil {
		if c.endID != 0 && match.ID >= c.endID {
			return nil
		}
		comp.last, err = updateActiveHistoryOrder(match, comp.last, comp.seen)
		if err != nil {
			return err
		}
		comp.recordHistoryEntry(match)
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
		compErr := checkPreEventComparison(&event, comp)
		if match != nil {
			c.historicalComparisonErr[match.ID] = compErr
		}
		c.recordComparisonFromAppliedReview(ctx, b.req, summary, match, state, event, comp)
	}
	return nil
}

func checkPreEventComparison(event *activeReviewEvent, comp *comparisonFoldState) error {
	if !event.review {
		return nil
	}
	if comp.err != nil {
		return degradeUnverifiedEvent(event, comp.err)
	}
	scope, err := readEventReviewScope(*event)
	if err != nil {
		return degradeUnverifiedEvent(event, err)
	}
	anchors := comp.anchorsForBaseline(scope.BaseCommit)
	if len(anchors) == 0 {
		return nil
	}
	if err := matchExpectedComparisonAnchors(anchors, scope); err != nil {
		return degradeUnverifiedEvent(event, err)
	}
	return nil
}

func degradeUnverifiedEvent(event *activeReviewEvent, cause error) error {
	if !event.unknown && event.complete {
		*event = degradedHistoricalComparisonEvent(*event, cause)
	}
	return cause
}

func degradedHistoricalComparisonEvent(event activeReviewEvent, cause error) activeReviewEvent {
	return activeReviewEvent{
		review:       true,
		unknown:      true,
		unknownCause: fmt.Errorf("%w: %w", errReviewUnverifiedEvidence, cause),
		prior:        event.prior,
		rootVerified: event.rootVerified,
	}
}

func eventReviewScope(event activeReviewEvent) (bugCandidateScope, bool) {
	scope, err := readEventReviewScope(event)
	return scope, err == nil
}

func readEventReviewScope(event activeReviewEvent) (bugCandidateScope, error) {
	if event.scope != nil {
		return *event.scope, nil
	}
	if event.prior == nil {
		return bugCandidateScope{}, fmt.Errorf("missing historical review scope")
	}
	_, data, err := readBugEvidence(*event.prior, "bug_review_scope")
	if err != nil {
		if strings.Contains(err.Error(), "evidence is required") {
			return bugCandidateScope{}, fmt.Errorf("missing historical review scope")
		}
		return bugCandidateScope{}, fmt.Errorf("read historical review scope: %w", err)
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil {
		return bugCandidateScope{}, fmt.Errorf("decode historical review scope: %w", err)
	}
	return scope, nil
}

func wrapComparisonUnverified(runID string, cause error) error {
	if cause == nil {
		return fmt.Errorf("%w: run %s", errReviewComparisonUnverified, runID)
	}
	return fmt.Errorf("%w: run %s: %w", errReviewComparisonUnverified, runID, cause)
}

type comparisonCandidate struct {
	seed  *reviewPredecessorSeed
	scope bugCandidateScope
	paid  bool
}

func (c *bugCredit) recordComparisonFromAppliedReview(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState, event activeReviewEvent, comp *comparisonFoldState) {
	prior, err := resolveComparisonPrior(req, summary, match, state, event)
	if err != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, err))
		return
	}
	cand, err := verifyAppliedComparisonCandidate(ctx, prior, summary, event, comp.required)
	if err != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, err))
		return
	}
	if cand.seed == nil {
		return
	}
	advanceComparisonFloor(comp, cand)
}

func advanceComparisonFloor(comp *comparisonFoldState, cand comparisonCandidate) {
	if comp.err != nil {
		return
	}
	prior := comp.anchorsForBaseline(cand.seed.Baseline)
	if len(prior) == 0 {
		comp.replaceBaselineAnchors(cand.seed.Baseline, []*reviewPredecessorSeed{cand.seed})
		return
	}
	if cand.paid && matchExpectedComparisonAnchors(prior, cand.scope) == nil {
		comp.replaceBaselineAnchors(cand.seed.Baseline, []*reviewPredecessorSeed{cand.seed})
		return
	}
	comp.appendBaselineAnchor(cand.seed)
}

func verifyParentCaptureSeed(prior gatepersist.Request, summary bugIntervalSummary, receipt *gaterun.CaptureReceipt) (*reviewPredecessorSeed, bugCandidateScope, error) {
	var scope bugCandidateScope
	if receipt == nil || !captureIdentityMatches(receipt, prior) {
		return nil, scope, fmt.Errorf("capture receipt identity mismatch")
	}
	scopeData, exists, err := gaterun.ReadCaptureScope(prior.RunDir)
	if err != nil {
		return nil, scope, fmt.Errorf("read capture scope: %w", err)
	}
	if !exists {
		return nil, scope, fmt.Errorf("capture scope is missing")
	}
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return nil, scope, err
	}
	if !captureScopeMatches(receipt, scope, scopeData) {
		return nil, scope, fmt.Errorf("capture receipt scope digest mismatch")
	}
	if err := verifyCapturePaths(prior, scope, receipt); err != nil {
		return nil, scope, err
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
	}, scope, nil
}
