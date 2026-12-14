package runner

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

var errReviewComparisonUnverified = errors.New("required predecessor comparison could not be verified")

type comparisonAnchor struct {
	required bool
	seed     *reviewPredecessorSeed
}

type comparisonFoldState struct {
	last           int64
	firstHistoryID int64
	seen           map[int64]bool
	required       bool
	seed           *reviewPredecessorSeed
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

func (s *comparisonFoldState) setSeed(seed *reviewPredecessorSeed) {
	s.required = true
	s.seed = seed
	s.err = nil
}

func (s *comparisonFoldState) fail(err error) {
	s.required = true
	s.seed = nil
	s.err = err
}

// latestComparisonAnchor returns the verified comparison predecessor anchor from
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
	if !comp.required || comp.seed == nil || comp.seed.Baseline != baseline {
		return comparisonAnchor{}, nil
	}
	return comparisonAnchor{required: true, seed: comp.seed}, nil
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
	return matchExpectedComparisonDelta(anchor.seed, scope)
}

func matchExpectedComparisonDelta(seed *reviewPredecessorSeed, scope bugCandidateScope) error {
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil || delta == nil {
		return fmt.Errorf("missing required predecessor comparison against %s", seed.RunID)
	}
	if delta.PredecessorCommit != seed.Commit || delta.PredecessorTree != seed.Tree {
		return fmt.Errorf("predecessor comparison does not match latest applied review %s", seed.RunID)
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
		c.recordComparisonFromAppliedReview(ctx, b.req, summary, match, state, event, comp)
	}
	return nil
}

func enforcePreEventComparisonOnCarry(event *activeReviewEvent, comp *comparisonFoldState) {
	if !event.review || event.unknown || !event.complete {
		return
	}
	if comp.err != nil {
		*event = degradedHistoricalComparisonEvent(*event, comp.err)
		return
	}
	if !comp.required || comp.seed == nil {
		return
	}
	scope, ok := eventReviewScope(*event)
	if !ok {
		*event = degradedHistoricalComparisonEvent(*event, fmt.Errorf("missing historical review scope"))
		return
	}
	if scope.BaseCommit == comp.seed.Baseline {
		if err := matchExpectedComparisonDelta(comp.seed, scope); err != nil {
			*event = degradedHistoricalComparisonEvent(*event, err)
		}
	}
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
	if event.scope != nil {
		return *event.scope, true
	}
	if event.prior == nil {
		return bugCandidateScope{}, false
	}
	_, data, err := readBugEvidence(*event.prior, "bug_review_scope")
	if err != nil {
		return bugCandidateScope{}, false
	}
	var scope bugCandidateScope
	if decodeReviewJSON(data, &scope) != nil {
		return bugCandidateScope{}, false
	}
	return scope, true
}

func wrapComparisonUnverified(runID string, cause error) error {
	if cause == nil {
		return fmt.Errorf("%w: run %s", errReviewComparisonUnverified, runID)
	}
	return fmt.Errorf("%w: run %s: %w", errReviewComparisonUnverified, runID, cause)
}

func (c *bugCredit) recordComparisonFromAppliedReview(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState, event activeReviewEvent, comp *comparisonFoldState) {
	prior, err := resolveComparisonPrior(req, summary, match, state, event)
	if err != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, err))
		return
	}
	receipt, hasCapture, capErr := gaterun.ReadCaptureReceipt(prior.RunDir)
	if capErr != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, capErr))
		return
	}
	if hasCapture {
		seed, err := verifyParentCaptureSeed(prior, summary, receipt)
		if err != nil {
			comp.fail(wrapComparisonUnverified(summary.RunID, err))
			return
		}
		comp.setSeed(seed)
		return
	}
	recordCoverageOrUncapturedSeed(ctx, prior, summary, event, comp)
}

func resolveComparisonPrior(req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState, event activeReviewEvent) (gatepersist.Request, error) {
	if event.prior != nil {
		return *event.prior, nil
	}
	return comparisonPriorRequest(req, summary, match, state)
}

func recordCoverageOrUncapturedSeed(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, event activeReviewEvent, comp *comparisonFoldState) {
	if event.seed != nil {
		comp.setSeed(event.seed)
		return
	}
	_, hasCoverage, covErr := gaterun.ReadReviewCoverage(prior.RunDir)
	if covErr != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, covErr))
		return
	}
	if hasCoverage {
		seed, err := verifyCoverageComparisonSeed(ctx, prior, summary, event.rootVerified)
		if err != nil {
			comp.fail(wrapComparisonUnverified(summary.RunID, err))
			return
		}
		comp.setSeed(seed)
		return
	}
	recordUncapturedComparisonSeed(ctx, prior, summary, event.rootVerified, comp)
}

func verifyCoverageComparisonSeed(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, rootVerified bool) (*reviewPredecessorSeed, error) {
	if !rootVerified {
		if err := verifyBugEvidenceRoot(ctx, prior); err != nil {
			return nil, err
		}
	}
	if err := verifyCoverageReceipt(ctx, prior, prior.Role == gateresult.RoleSuccess); err != nil {
		return nil, err
	}
	seed := capturePredecessorSeed(prior, summary)
	if seed == nil {
		return nil, fmt.Errorf("retained coverage scope unavailable")
	}
	return seed, nil
}

func recordUncapturedComparisonSeed(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, rootVerified bool, comp *comparisonFoldState) {
	envelope, err := workercontrol.Decode(prior.EnvelopeJSON)
	if err != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, err))
		return
	}
	if !hasBugEvidence(envelope.Evidence, "bug_review_scope") {
		if prior.Role == gateresult.RoleSuccess {
			comp.fail(wrapComparisonUnverified(summary.RunID, fmt.Errorf("bug_review_scope evidence is required")))
		}
		return
	}
	seed, err := verifyUncapturedScopeSeed(ctx, prior, summary, envelope.Evidence, rootVerified)
	if err != nil {
		comp.fail(wrapComparisonUnverified(summary.RunID, err))
		return
	}
	comp.setSeed(seed)
}

func verifyUncapturedScopeSeed(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, refs []workercontrol.EvidenceRef, rootVerified bool) (*reviewPredecessorSeed, error) {
	if !rootVerified {
		if err := verifyBugEvidenceRoot(ctx, prior); err != nil {
			return nil, err
		}
	}
	_, scopeData, err := readBugEvidence(prior, "bug_review_scope")
	if err != nil {
		return nil, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return nil, err
	}
	if scope.Source != nil {
		return nil, fmt.Errorf("uncaptured review cannot claim isolated snapshot")
	}
	if err := verifyUncapturedScopePlan(prior, refs, scope); err != nil {
		return nil, err
	}
	if err := verifyUncapturedScopeGit(ctx, prior, scope); err != nil {
		return nil, err
	}
	return &reviewPredecessorSeed{
		RunID:           summary.RunID,
		OperationDigest: summary.Digest,
		Commit:          scope.CandidateCommit,
		Tree:            scope.CandidateTree,
		SourceCommit:    scope.CandidateCommit,
		PlanDigest:      scope.RepairPlanSHA256,
		Baseline:        scope.BaseCommit,
	}, nil
}

func verifyUncapturedScopePlan(prior gatepersist.Request, refs []workercontrol.EvidenceRef, scope bugCandidateScope) error {
	if !hasBugEvidence(refs, "bug_repair_plan") {
		return nil
	}
	baseline, err := readBugBaseline(prior)
	if err != nil {
		return err
	}
	if scope.BaseCommit != baseline {
		return fmt.Errorf("review scope baseline differs from approved baseline")
	}
	planRef, err := findBugEvidence(prior, "bug_repair_plan")
	if err != nil {
		return err
	}
	if !strings.EqualFold("sha256:"+scope.RepairPlanSHA256, planRef.Summary) {
		return fmt.Errorf("review scope plan revision differs from approved plan")
	}
	return nil
}

func verifyUncapturedScopeGit(ctx context.Context, prior gatepersist.Request, scope bugCandidateScope) error {
	repo, _, err := candidateRepository(ctx, bugEvidenceProject(prior))
	if err != nil {
		return err
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", repo}, args...)...).Output()
	}
	return validateBugGitIdentity(scope, run)
}

func comparisonPriorRequest(req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState) (gatepersist.Request, error) {
	var source string
	if match != nil {
		var err error
		source, err = activeHistorySource(req, summary)
		if err != nil {
			return gatepersist.Request{}, err
		}
	} else {
		source = state.SourceStatus
	}
	dir, data, err := intervalEventArtifacts(req, summary, source)
	if err != nil {
		return gatepersist.Request{}, err
	}
	return reviewPriorRequest(req, summary, dir, data)
}

func verifyParentCaptureSeed(prior gatepersist.Request, summary bugIntervalSummary, receipt *gaterun.CaptureReceipt) (*reviewPredecessorSeed, error) {
	if receipt == nil || !captureIdentityMatches(receipt, prior) {
		return nil, fmt.Errorf("capture receipt identity mismatch")
	}
	scopeData, exists, err := gaterun.ReadCaptureScope(prior.RunDir)
	if err != nil || !exists {
		return nil, fmt.Errorf("capture scope unavailable")
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return nil, err
	}
	if !captureScopeMatches(receipt, scope, scopeData) {
		return nil, fmt.Errorf("capture receipt scope digest mismatch")
	}
	if err := verifyCapturePaths(prior, scope, receipt); err != nil {
		return nil, err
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
	}, nil
}
