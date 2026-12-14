package runner

import (
	"fmt"
	"slices"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

func boundCaptureDigest(req gatepersist.Request, scope bugCandidateScope, data []byte) (string, error) {
	receipt, exists, err := gaterun.ReadCaptureReceipt(req.RunDir)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	} // Historical reviews retain their previous rules.
	if !captureIdentityMatches(receipt, req) {
		return "", fmt.Errorf("capture receipt run identity mismatch")
	}
	if !captureScopeMatches(receipt, scope, data) {
		return "", fmt.Errorf("capture receipt scope mismatch")
	}
	if err := validateCapturePredecessor(receipt, scope); err != nil {
		return "", err
	}
	if err := verifyCapturePaths(req, scope, receipt); err != nil {
		return "", err
	}
	digest, exists, err := gaterun.CaptureReceiptDigest(req.RunDir)
	if err != nil || !exists {
		return "", fmt.Errorf("capture receipt digest unavailable")
	}
	return digest, nil
}

func captureIdentityMatches(r *gaterun.CaptureReceipt, req gatepersist.Request) bool {
	return r.RunID == req.RunID && r.EntityKey == req.EntityKey && r.EntityType == string(req.EntityType) && r.Gate == req.Gate && r.SourceStatus == req.SourceStatus && (req.Session.ID == "" || r.SessionID == req.Session.ID)
}
func captureScopeMatches(r *gaterun.CaptureReceipt, scope bugCandidateScope, data []byte) bool {
	return r.ScopeDigest == coverageDigest(data) && r.CandidateRoot == scope.ProjectRoot && r.CandidateCommit == scope.CandidateCommit && r.CandidateTree == scope.CandidateTree && r.Baseline == scope.BaseCommit && r.PlanDigest == scope.RepairPlanSHA256
}
func captureSourceMatches(r *gaterun.CaptureReceipt, scope bugCandidateScope, selected []string) bool {
	if scope.Source == nil {
		return r.SourceRoot == scope.ProjectRoot && r.SourceCommit == scope.CandidateCommit
	}
	s := scope.Source
	return r.SourceRoot == s.SourceRoot && r.SourceCommit == s.SourceCommit && r.IndexDigest == s.SelectedIndexSHA256 && r.InventoryDigest == s.SourceInventorySHA256 && slices.Equal(selected, []string(s.SelectedPaths))
}

func verifyCapturePaths(req gatepersist.Request, scope bugCandidateScope, receipt *gaterun.CaptureReceipt) error {
	paths, exists, err := gaterun.ReadCapturePaths(req.RunDir)
	if err != nil || !exists || coverageDigest(paths) != receipt.PathsDigest {
		return fmt.Errorf("capture path selection unavailable or mismatched")
	}
	prefix, err := reviewRuntimePrefix(scope.RuntimeProject)
	if err != nil {
		return err
	}
	selected, err := parseCandidatePaths(paths, prefix)
	if err != nil {
		return err
	}
	if err := verifyCaptureUnits(req.RunDir, receipt); err != nil {
		return err
	}
	if !captureSourceMatches(receipt, scope, selected) {
		return fmt.Errorf("capture receipt source mismatch")
	}
	return nil
}

func validateCapturePredecessor(receipt *gaterun.CaptureReceipt, scope bugCandidateScope) error {
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil {
		return err
	}
	commit, tree := expectedComparisonObject(receipt)
	if commit == "" {
		if delta != nil {
			return fmt.Errorf("capture successor has no parent predecessor")
		}
		return nil
	}
	if delta == nil || delta.PredecessorCommit != commit || delta.PredecessorTree != tree {
		return fmt.Errorf("capture predecessor does not match successor comparison")
	}
	return validateAdditionalCaptureComparisons(receipt, delta)
}

func validateAdditionalCaptureComparisons(receipt *gaterun.CaptureReceipt, delta *bugSuccessorDelta) error {
	if len(delta.AdditionalPredecessors) != len(receipt.AdditionalComparisons) {
		return fmt.Errorf("capture additional comparisons do not match successor delta")
	}
	for i, ref := range receipt.AdditionalComparisons {
		extra := delta.AdditionalPredecessors[i]
		if extra.PredecessorCommit != ref.Commit || extra.PredecessorTree != ref.Tree {
			return fmt.Errorf("capture intermediate comparison does not match successor delta")
		}
	}
	return nil
}

func expectedComparisonObject(receipt *gaterun.CaptureReceipt) (string, string) {
	if receipt.ComparisonRun != "" {
		return receipt.ComparisonCommit, receipt.ComparisonTree
	}
	if receipt.PredecessorRun != "" {
		return receipt.PredecessorCommit, receipt.PredecessorTree
	}
	return "", ""
}

func verifyCaptureUnits(dir string, receipt *gaterun.CaptureReceipt) error {
	if receipt.UnitsDigest != "" {
		units, exists, err := gaterun.ReadCaptureUnits(dir)
		if err != nil || !exists || coverageDigest(units) != receipt.UnitsDigest {
			return fmt.Errorf("capture unit manifest unavailable or mismatched")
		}
		if _, err := parsePreviewProposals(units); err != nil {
			return err
		}
	}
	return nil
}
