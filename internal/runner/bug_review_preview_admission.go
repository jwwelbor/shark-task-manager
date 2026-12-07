package runner

import (
	"fmt"
	"reflect"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// New captured reviews can carry only parent-declared per-angle obligations;
// historical applied v2 receipts keep their original interpretation.
func requireParentDeclaredUnit(req gatepersist.Request, angle string, unit bugCarriedUnit) error {
	if unit.Version != 2 {
		return nil
	}
	receipt, captured, err := gaterun.ReadCaptureReceipt(req.RunDir)
	if err != nil {
		return err
	}
	if !captured {
		return requireAppliedLegacyCredit(req)
	}
	if unit.PredecessorRun != receipt.PredecessorRun || unit.PredecessorOperation != receipt.PredecessorOperation || unit.PredecessorCommit != receipt.PredecessorCommit {
		return fmt.Errorf("carried unit predecessor differs from parent capture")
	}
	return requireManifestUnit(req, receipt, angle, unit)
}

func requireManifestUnit(req gatepersist.Request, receipt *gaterun.CaptureReceipt, angle string, unit bugCarriedUnit) error {
	data, exists, err := gaterun.ReadCaptureUnits(req.RunDir)
	if err != nil || !exists || receipt.UnitsDigest == "" || coverageDigest(data) != receipt.UnitsDigest {
		return fmt.Errorf("parent review unit manifest unavailable")
	}
	units, err := parsePreviewProposals(data)
	if err != nil {
		return err
	}
	declared, ok := units[angle][string(unit.Path)]
	if !ok || !reflect.DeepEqual(declared, unit) {
		return fmt.Errorf("carried unit is not parent declared")
	}
	return nil
}

func requireAppliedLegacyCredit(req gatepersist.Request) error {
	coverage, retained, err := gaterun.ReadReviewCoverage(req.RunDir)
	if err != nil || !retained || coverage.CaptureDigest != "" {
		return fmt.Errorf("new carry requires parent capture")
	}
	state, exists, err := gaterun.LoadOperationState(req.RunDir)
	if err != nil || !exists || !legacyCreditStateMatches(state, coverage, req) {
		return fmt.Errorf("legacy carry is not parent applied")
	}
	return nil
}

func legacyCreditStateMatches(state *gaterun.OperationState, coverage *gaterun.ReviewCoverage, req gatepersist.Request) bool {
	return gatepersist.IsBoundAdmission(state.AdmissionVersion) && state.PersistenceState == gaterun.PersistenceStateTransitioned && state.RunID == coverage.RunID && state.OperationDigest == coverage.OperationDigest && state.EntityKey == req.EntityKey && state.EntityType == string(req.EntityType)
}
