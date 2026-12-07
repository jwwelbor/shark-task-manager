package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
)

// The caller must first prove the exact applied operation and its event order.
func activeReviewEventFromReceipt(ctx context.Context, req gatepersist.Request) (activeReviewEvent, error) {
	var event activeReviewEvent
	if err := verifyCoverageReceipt(ctx, req, req.Role == gateresult.RoleSuccess); err != nil {
		return event, err
	}
	if err := requireNoGateFindings(req); err != nil {
		return event, err
	}
	_, data, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return event, err
	}
	var packet bugReviewDecisions
	if err := json.Unmarshal(data, &packet); err != nil {
		return event, err
	}
	if packet.ReviewContractVersion == 2 {
		return event, requireNoV2FindingScope(req)
	}
	if packet.ReviewContractVersion != 3 {
		return event, fmt.Errorf("unknown review finding scope")
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	pred, err := readBugPredecessorEvidence(ctx, req, parent, req.RunID, req.EvidenceRoot, req.EnvelopeJSON)
	if err != nil {
		return event, err
	}
	event.complete, event.findings = true, packet.Findings
	event.fresh, event.angleFindings = map[string]bool{}, map[activeFindingKey]bool{}
	for _, path := range pred.angles["a"].ReviewedFiles {
		event.fresh[path] = freshReviewPrimary(pred, path)
	}
	// Unknown history remains a barrier until the full input manifest is proven.
	if err := collectActiveAngleFindings(&event, pred); err != nil {
		return activeReviewEvent{}, err
	}
	return event, nil
}

func collectActiveAngleFindings(event *activeReviewEvent, pred *bugPredecessor) error {
	for _, angle := range pred.angles {
		for _, finding := range angle.Findings {
			key := activeFindingKey{path: string(finding.File), rule: finding.Rule}
			if !validReviewGitPath(key.path) || key.rule == "" {
				return fmt.Errorf("unknown angle finding identity")
			}
			event.angleFindings[key] = true
		}
	}
	return nil
}
