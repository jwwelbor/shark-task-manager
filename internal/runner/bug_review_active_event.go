package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// activeReviewBoundEvent verifies a real applied transition before reading its
// receipt; unavailable or unscoped review evidence becomes an unknown barrier.
func (c *bugCredit) activeReviewBoundEvent(ctx context.Context, req gatepersist.Request, entry *models.EntityHistory, notes []*models.EntityNote) (activeReviewEvent, error) {
	if !activeHistoryEntryUsable(entry) {
		return activeReviewEvent{}, fmt.Errorf("review history transition is unbound")
	}
	match, err := intervalBoundaryMatch(entry)
	if err != nil {
		return activeReviewEvent{}, err
	}
	summary, err := c.indexedSummary(notes, match, false)
	if err != nil {
		return activeReviewEvent{}, err
	}
	if c.normalize(*entry.FromStatus) != summary.Gate {
		return activeReviewEvent{}, fmt.Errorf("review history source mismatch")
	}
	if !c.reviewDestinationBound(entry, summary) {
		return activeReviewEvent{}, fmt.Errorf("review history destination mismatch")
	}
	source, err := activeHistorySource(req, summary)
	if err != nil || c.normalize(source) != summary.Gate {
		return activeReviewEvent{}, fmt.Errorf("review history identity source mismatch")
	}
	dir, data, err := intervalEventArtifacts(req, summary, source)
	if err != nil {
		return activeReviewEvent{}, fmt.Errorf("%s/%s: %w", summary.Gate, summary.RunID, err)
	}
	if err := activeBoundSummaryProvenance(dir, data, summary, c.notesForSummary(notes, summary)); err != nil {
		return activeReviewEvent{}, err
	}
	return c.activeReviewAppliedResult(ctx, req, summary, dir, data)
}

func (c *bugCredit) activeReviewAppliedResult(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, dir string, data []byte) (activeReviewEvent, error) {
	isReview := summary.Gate == "code_review"
	unknown, err := activeResultScopeUnknown(req, summary, data)
	if err != nil {
		return activeReviewEvent{}, err
	}
	if !isReview {
		if unknown {
			return activeReviewEvent{unknown: true, unknownCause: errReviewUnknownScope}, nil
		}
		return activeReviewEvent{}, nil
	}
	prior, err := reviewPriorRequest(req, summary, dir, data)
	if err != nil {
		return activeReviewEvent{}, err
	}
	if unknown {
		return activeReviewEvent{unknown: true, review: true, unknownCause: errReviewUnknownScope, prior: &prior}, nil
	}
	if err := verifyBugEvidenceRoot(ctx, prior); err != nil {
		return activeReviewEvent{unknown: true, review: true, unknownCause: errReviewUnverifiedEvidence, prior: &prior}, nil
	}
	return readReviewAppliedReceipt(ctx, prior, summary)
}

func reviewPriorRequest(req gatepersist.Request, summary bugIntervalSummary, dir string, data []byte) (gatepersist.Request, error) {
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return gatepersist.Request{}, fmt.Errorf("review history identity unavailable")
	}
	prior := req
	prior.Session = gatepersist.Session{}
	prior.RunDir, prior.EnvelopeJSON, prior.EvidenceRoot = dir, data, identity.EvidenceRoot
	prior.RunID, prior.Gate, prior.SourceStatus = summary.RunID, summary.Gate, identity.SourceStatus
	prior.OutcomeKey, prior.Role = summary.Outcome, gateresult.OutcomeRole(summary.Role)
	prior.PlanRoot, prior.PlanCommit, prior.PlanBlob = identity.PlanRoot, identity.PlanCommit, identity.PlanBlob
	return prior, nil
}

func readReviewAppliedReceipt(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary) (activeReviewEvent, error) {
	event, err := activeReviewEventFromReceipt(ctx, prior)
	if err != nil {
		if verifyCleanLegacyReview(ctx, prior) == nil {
			return activeReviewEvent{review: true, prior: &prior, rootVerified: true}, nil
		}
		return activeReviewEvent{unknown: true, review: true, unknownCause: reviewBarrierCause(err), prior: &prior, rootVerified: true}, nil
	}
	event.review, event.prior, event.rootVerified = true, &prior, true
	event.seed = capturePredecessorSeed(prior, summary)
	return event, nil
}

func reviewBarrierCause(err error) error {
	if errors.Is(err, errReviewUnknownScope) {
		return err
	}
	return fmt.Errorf("%w: %w", errReviewUnverifiedEvidence, err)
}

func (c *bugCredit) activeReviewNoTransition(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, note *models.EntityNote, state *gaterun.OperationState) (activeReviewEvent, error) {
	if c.route == nil || state.AdmissionVersion != gatepersist.CurrentAdmissionVersion || !c.matchesNoTransitionRoute(summary, state) {
		return activeReviewEvent{}, fmt.Errorf("same-status review event is unverified")
	}
	dir, data, err := intervalEventArtifacts(req, summary, state.SourceStatus)
	if err != nil {
		return activeReviewEvent{}, err
	}
	envelope, err := workercontrol.Decode(data)
	if err != nil {
		return activeReviewEvent{}, err
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return activeReviewEvent{}, err
	}
	if err := gatepersist.VerifySummaryProvenance(note, state, summary.Gate, summary.Digest, result.Summary); err != nil {
		return activeReviewEvent{}, err
	}
	return c.activeReviewAppliedResult(ctx, req, summary, dir, data)
}

func activeResultScopeUnknown(req gatepersist.Request, summary bugIntervalSummary, data []byte) (bool, error) {
	envelope, err := workercontrol.Decode(data)
	if err != nil || envelope.RecommendedOutcome != summary.Outcome {
		return false, fmt.Errorf("review history result invalid")
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return false, fmt.Errorf("review history result invalid")
	}
	role := gateresult.OutcomeRole(summary.Role)
	if err := gateresult.ValidateRole(role, result, req.EntityKey); err != nil {
		return false, err
	}
	if len(result.Findings) == 0 {
		return false, nil
	}
	// Linked code-review findings are checked against their packet by the
	// receipt reader.
	return summary.Gate != "code_review" || slices.ContainsFunc(result.Findings, unlinkedFinding), nil
}

func unlinkedFinding(finding gateresult.Finding) bool { return len(finding.ReviewFindingIDs) == 0 }

func activeBoundSummaryProvenance(dir string, data []byte, summary bugIntervalSummary, notes []*models.EntityNote) error {
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists {
		return fmt.Errorf("review summary state unavailable")
	}
	envelope, err := workercontrol.Decode(data)
	if err != nil {
		return err
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return err
	}
	for _, note := range notes {
		if note == nil || note.Metadata == nil {
			continue
		}
		var candidate bugIntervalSummary
		if json.Unmarshal([]byte(*note.Metadata), &candidate) != nil || !candidate.matchesRun([]string{"", summary.Gate, summary.Outcome, summary.RunID, summary.Digest}) {
			continue
		}
		return gatepersist.VerifySummaryProvenance(note, state, summary.Gate, summary.Digest, result.Summary)
	}
	return fmt.Errorf("review summary unavailable")
}

func activeHistorySource(req gatepersist.Request, summary bugIntervalSummary) (string, error) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(root, summary.RunID)
	if err != nil {
		return "", err
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return "", fmt.Errorf("review history identity unavailable")
	}
	return identity.SourceStatus, nil
}

func activeHistoryEntryUsable(entry *models.EntityHistory) bool {
	return entry != nil && !entry.Forced && entry.FromStatus != nil
}
