package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func (c *bugCredit) failedCoveragePredecessor(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit, memo map[string]*bugPredecessor) (*bugPredecessor, error) {
	key := "v2/" + unit.PredecessorRun + "/" + unit.PredecessorOperation
	if pred, ok := memo[key]; ok {
		return pred, nil
	}
	meta, entry, err := c.failedCoverageHistory(ctx, req, unit)
	if err != nil {
		return c.successCoveragePredecessor(ctx, req, unit, memo, key)
	}
	prior, err := failedCoverageRequest(ctx, req, meta)
	if err != nil {
		return nil, err
	}
	if err := c.verifyFailedPredecessor(ctx, prior, meta, entry); err != nil {
		return nil, err
	}
	impacts, err := predecessorFindingImpacts(ctx, prior)
	if err != nil {
		return nil, err
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	pred, err := readBugPredecessorEvidence(ctx, req, parent, meta.RunID, prior.EvidenceRoot, prior.EnvelopeJSON)
	if err == nil {
		pred.findingImpacts = impacts
		pred.captureBound = predecessorHasCapture(prior.RunDir)
		err = c.requireUnaffected(ctx, req, entry, pred.scope.RepairPlanSHA256)
		if err == nil {
			err = c.requireHistoricalPredecessorComparison(ctx, req, entry)
		}
		if err == nil {
			pred.activeFindings, err = c.immediateActiveFindings(ctx, req, unit)
		}
	}
	if err == nil {
		memo[key] = pred
	}
	return pred, err
}

func (c *bugCredit) successCoveragePredecessor(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit, memo map[string]*bugPredecessor, key string) (*bugPredecessor, error) {
	meta, entry, err := c.findPredecessorReceipt(ctx, req, unit)
	if err != nil {
		return nil, fmt.Errorf("validated coverage receipt is unavailable: %w", err)
	}
	data, root, err := readBugApprovalResult(ctx, req, meta, "code_review")
	if err != nil {
		return nil, err
	}
	prior, err := failedCoverageRequest(ctx, req, meta)
	if err != nil {
		return nil, err
	}
	prior.Role, prior.OutcomeKey = gateresult.RoleSuccess, meta.Outcome
	if err := verifyCoverageReceipt(ctx, prior, true); err != nil {
		return nil, err
	}
	impacts, err := predecessorFindingImpacts(ctx, prior)
	if err != nil {
		return nil, err
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	pred, err := readBugPredecessorEvidence(ctx, req, parent, meta.RunID, root, data)
	if err == nil {
		pred.findingImpacts = impacts
		pred.captureBound = predecessorHasCapture(prior.RunDir)
		err = c.requireUnaffected(ctx, req, entry, pred.scope.RepairPlanSHA256)
		if err == nil {
			err = c.requireHistoricalPredecessorComparison(ctx, req, entry)
		}
		if err == nil {
			pred.activeFindings, err = c.immediateActiveFindings(ctx, req, unit)
		}
	}
	if err == nil {
		memo[key] = pred
	}
	return pred, err
}

func (c *bugCredit) requireHistoricalPredecessorComparison(ctx context.Context, req gatepersist.Request, entry *models.EntityHistory) error {
	if entry == nil || !c.hasParentReaders() || c.route == nil {
		return nil
	}
	if !c.activeHistoryLoaded {
		if _, err := c.activeFindingHistory(ctx, req); err != nil {
			return err
		}
	} else if c.activeHistoryErr != nil {
		return c.activeHistoryErr
	}
	if err, ok := c.historicalComparisonErr[entry.ID]; ok {
		return err
	}
	return c.comparisonErr
}

// immediateActiveFindings folds the review history and requires the credited
// review to be its latest applied one, as of admission or QA's accepted review.
func (c *bugCredit) immediateActiveFindings(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit) (*activeReviewFindings, error) {
	state, err := c.activeFindingHistory(ctx, req)
	if err != nil {
		return nil, err
	}
	return state, state.requireImmediate(unit)
}

func (c *bugCredit) failedCoverageHistory(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit) (bugApprovalNote, *models.EntityHistory, error) {
	var empty bugApprovalNote
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return empty, nil, err
	}
	for _, note := range index.reviews {
		meta, ok := failedCoverageNote(note, unit)
		if !ok {
			continue
		}
		for _, entry := range index.byReason[gatepersist.BoundTransitionReason(meta.Gate, meta.Outcome, meta.RunID, meta.Digest)] {
			if c.matchesFailedCoverageTransition(entry, meta) {
				return meta, entry, nil
			}
		}
	}
	return empty, nil, fmt.Errorf("validated coverage receipt is unavailable")
}

func failedCoverageNote(note *models.EntityNote, unit bugCarriedUnit) (bugApprovalNote, bool) {
	var meta bugApprovalNote
	if note == nil || note.Metadata == nil || json.Unmarshal([]byte(*note.Metadata), &meta) != nil {
		return meta, false
	}
	return meta, meta.Gate == "code_review" && meta.Role == "route_rework" && meta.Outcome == "fail" && meta.RunID == unit.PredecessorRun && meta.Digest == unit.PredecessorOperation
}

func failedCoverageRequest(ctx context.Context, current gatepersist.Request, meta bugApprovalNote) (gatepersist.Request, error) {
	parent := filepath.Dir(filepath.Dir(filepath.Dir(current.RunDir)))
	dir, err := gaterun.ExistingRunDir(parent, meta.RunID)
	if err != nil {
		return gatepersist.Request{}, err
	}
	root, err := verifyBugApprovalIdentity(ctx, dir, current, meta, "code_review")
	if err != nil {
		return gatepersist.Request{}, err
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return gatepersist.Request{}, fmt.Errorf("failed coverage identity unavailable")
	}
	data, exists, err := gaterun.ReadResult(dir)
	if err != nil || !exists {
		return gatepersist.Request{}, fmt.Errorf("failed coverage result unavailable")
	}
	return gatepersist.Request{EntityType: current.EntityType, EntityKey: current.EntityKey, Gate: "code_review", SourceStatus: "code_review", OutcomeKey: "fail", Role: gateresult.RoleRouteRework, RunID: meta.RunID, RunDir: dir, EvidenceRoot: root, PlanRoot: identity.PlanRoot, PlanCommit: identity.PlanCommit, PlanBlob: identity.PlanBlob, EnvelopeJSON: data}, nil
}

// Packet v2 does not describe cross-file finding scope. Preserve the receipt,
// but do not carry any unit when even one finding has unknown reach.
func requireNoV2FindingScope(req gatepersist.Request) error {
	if err := requireNoGateFindings(req); err != nil {
		return err
	}
	_, data, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return err
	}
	var packet bugReviewDecisions
	if err := decodeReviewJSON(data, &packet); err != nil || packet.ReviewContractVersion != 2 || len(packet.Findings) != 0 {
		return fmt.Errorf("failed review finding scope is unknown: %w", errReviewUnknownScope)
	}
	_, data, err = readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return err
	}
	var angles map[string]bugAngle
	if err := decodeReviewJSON(data, &angles); err != nil {
		return err
	}
	for _, angle := range angles {
		if len(angle.Findings) != 0 {
			return fmt.Errorf("failed review finding scope is unknown: %w", errReviewUnknownScope)
		}
	}
	return nil
}

func requireNoGateFindings(req gatepersist.Request) error {
	findings, err := reviewGateFindings(req)
	if err != nil {
		return err
	}
	if len(findings) != 0 {
		return fmt.Errorf("failed review finding scope is unknown: %w", errReviewUnknownScope)
	}
	return nil
}

func reviewGateFindings(req gatepersist.Request) ([]gateresult.Finding, error) {
	envelope, err := workercontrol.Decode(req.EnvelopeJSON)
	if err != nil {
		return nil, fmt.Errorf("failed review result is unavailable: %w", err)
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return nil, fmt.Errorf("failed review result is invalid: %w", err)
	}
	return result.Findings, nil
}

func predecessorHasCapture(dir string) bool {
	record, exists, err := gaterun.ReadReviewCoverage(dir)
	return err == nil && exists && record.CaptureDigest != ""
}
