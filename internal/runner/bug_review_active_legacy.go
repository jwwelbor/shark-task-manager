package runner

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// verifyCleanLegacyReview revalidates only an applied, fully fresh, clean pass.
// Its caller must already have proven the operation and transition identity.
func verifyCleanLegacyReview(ctx context.Context, req gatepersist.Request) error {
	if req.Role != gateresult.RoleSuccess || req.OutcomeKey != "pass" {
		return fmt.Errorf("legacy review is not a pass")
	}
	_, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	if err != nil || exists {
		return fmt.Errorf("legacy review receipt is not absent")
	}
	if err := requireNoGateFindings(req); err != nil {
		return err
	}
	if err := verifyBugReviewEvidence(ctx, req, nil); err != nil {
		return err
	}
	return requireCleanLegacyPackets(req)
}

func requireCleanLegacyPackets(req gatepersist.Request) error {
	_, data, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return err
	}
	var decisions bugReviewDecisions
	if err := decodeReviewJSON(data, &decisions); err != nil || len(decisions.Findings) != 0 {
		return fmt.Errorf("legacy finding scope is unknown")
	}
	_, data, err = readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return err
	}
	var angles map[string]bugAngle
	if err := decodeReviewJSON(data, &angles); err != nil || len(angles) != len(reviewAngleNames) {
		return fmt.Errorf("legacy angle coverage unavailable")
	}
	for _, angle := range angles {
		if len(angle.Findings) != 0 || len(angle.CarriedUnits) != 0 {
			return fmt.Errorf("legacy review is not fully fresh and clean")
		}
	}
	return nil
}
