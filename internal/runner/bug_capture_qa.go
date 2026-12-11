package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// verifyCapturedReviewAtQA resolves the accepted review first and uses its
// receipt, never a QA-provided source path, to verify current source freshness.
func verifyCapturedReviewAtQA(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, normalize func(string) string, resolve bugSuccessTarget) (bool, error) {
	spec := bugPriorSpec{"code_review", "bug_review_scope"}
	entry, err := latestRelevantBugHistory(ctx, req, history, spec, normalize)
	if err != nil {
		return false, err
	}
	meta, err := latestBugApproval(ctx, req, notes, spec.gate, entry)
	if err != nil || !matchesBugApprovalHistory(entry, spec, meta, normalize, resolve) {
		return false, fmt.Errorf("accepted review transition unavailable")
	}
	data, root, err := readBugApprovalResult(ctx, req, meta, spec.gate)
	if err != nil {
		return false, err
	}
	dir, err := gaterun.ExistingRunDir(filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir))), meta.RunID)
	if err != nil {
		return false, err
	}
	receipt, captured, err := acceptedCaptureReceipt(dir)
	if err != nil || !captured {
		return captured, err
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return true, fmt.Errorf("accepted review identity unavailable")
	}
	prior := gatepersist.Request{EntityKey: req.EntityKey, EntityType: req.EntityType, Gate: spec.gate, SourceStatus: identity.SourceStatus, RunDir: dir, RunID: meta.RunID, EvidenceRoot: root, EnvelopeJSON: data, OutcomeKey: meta.Outcome, Role: gateresult.RoleSuccess, PlanRoot: identity.PlanRoot, PlanCommit: identity.PlanCommit, PlanBlob: identity.PlanBlob}
	return true, verifyAcceptedCaptureSource(ctx, prior, receipt)
}

func admitCapturedQA(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, normalize func(string) string, resolve bugSuccessTarget, routes ...bugOutcomeTarget) error {
	if err := verifyBugPriorGate(ctx, req, notes, history, bugPriorSpec{"code_review", "bug_review_scope"}, normalize, resolve, routes...); err != nil {
		return err
	}
	captured, err := verifyCapturedReviewAtQA(ctx, req, notes, history, normalize, resolve)
	if err != nil || captured {
		return err
	}
	_, err = readBugReviewScope(ctx, req)
	return err
}

func acceptedCaptureReceipt(dir string) (*gaterun.CaptureReceipt, bool, error) {
	coverage, hasCoverage, err := gaterun.ReadReviewCoverage(dir)
	if err != nil {
		return nil, true, err
	}
	receipt, exists, err := gaterun.ReadCaptureReceipt(dir)
	if err != nil {
		return nil, true, err
	}
	if !exists {
		if hasCoverage && coverage.CaptureDigest != "" {
			return nil, true, fmt.Errorf("accepted capture receipt is missing")
		}
		return nil, false, nil
	}
	return receipt, true, nil
}

func verifyAcceptedCaptureSource(ctx context.Context, prior gatepersist.Request, receipt *gaterun.CaptureReceipt) error {
	if err := verifyQACoverageOrFreshFallback(ctx, prior); err != nil {
		return err
	}
	_, scopeData, err := readBugEvidence(prior, "bug_review_scope")
	if err != nil {
		return err
	}
	var scope bugCandidateScope
	if err := json.Unmarshal(scopeData, &scope); err != nil {
		return err
	}
	digest, err := boundCaptureDigest(prior, scope, scopeData)
	if err != nil || digest == "" {
		return fmt.Errorf("accepted capture binding unavailable")
	}
	sourceProject := filepath.Join(receipt.SourceRoot, scope.RuntimeProject)
	if err := verifyBugCandidate(ctx, sourceProject, scopeData); err != nil {
		return fmt.Errorf("accepted review source changed: %w", err)
	}
	return nil
}

func verifyQACoverageOrFreshFallback(ctx context.Context, prior gatepersist.Request) error {
	_, exists, err := gaterun.ReadReviewCoverage(prior.RunDir)
	if err != nil {
		return err
	}
	if exists {
		return verifyCoverageReceipt(ctx, prior, true)
	}
	envelope, err := workercontrol.Decode(prior.EnvelopeJSON)
	if err != nil {
		return err
	}
	if !hasBugEvidence(envelope.Evidence, "bug_review_angles") {
		return nil
	}
	_, data, err := readBugEvidence(prior, "bug_review_angles")
	if err != nil {
		return err
	}
	var angles map[string]bugAngle
	if err := decodeReviewAngles(data, &angles); err != nil {
		return err
	}
	for _, angle := range angles {
		if len(angle.CarriedUnits) != 0 {
			return fmt.Errorf("carried review requires parent coverage receipt")
		}
	}
	return nil
}
