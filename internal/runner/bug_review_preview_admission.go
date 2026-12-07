package runner

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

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
