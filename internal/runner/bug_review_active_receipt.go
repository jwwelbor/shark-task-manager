package runner

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// The caller must first prove the exact applied operation and its event order.
func activeReviewEventFromReceipt(ctx context.Context, req gatepersist.Request) (activeReviewEvent, error) {
	var event activeReviewEvent
	if err := verifyCoverageReceipt(ctx, req, req.Role == gateresult.RoleSuccess); err != nil {
		return event, err
	}
	_, data, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return event, err
	}
	var packet bugReviewDecisions
	if err := decodeReviewJSON(data, &packet); err != nil {
		return event, err
	}
	if packet.ReviewContractVersion == 2 {
		return event, requireNoV2FindingScope(req)
	}
	if packet.ReviewContractVersion != 3 {
		return event, fmt.Errorf("%w: unsupported packet version", errReviewUnknownScope)
	}
	if err := requireScopedV3GateFindings(req, packet.Findings); err != nil {
		return event, err
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	pred, err := readBugPredecessorEvidence(ctx, req, parent, req.RunID, req.EvidenceRoot, req.EnvelopeJSON)
	if err != nil {
		return event, err
	}
	if err := resolveV3PacketFindingPaths(ctx, req, pred.scope, packet.Findings, pred.angles); err != nil {
		return event, err
	}
	return populateCompleteActiveReviewEvent(ctx, req, pred, packet.Findings)
}

func populateCompleteActiveReviewEvent(ctx context.Context, req gatepersist.Request, pred *bugPredecessor, findings []bugReviewDecision) (activeReviewEvent, error) {
	scope := pred.scope
	event := activeReviewEvent{
		scope:         &scope,
		complete:      true,
		findings:      findings,
		fresh:         map[string]bool{},
		angleFindings: map[activeFindingKey]bool{},
	}
	indexes := make(map[*bugPredecessor]map[string]reviewInspectionIndex)
	for _, path := range pred.angles["a"].ReviewedFiles {
		event.fresh[path] = allAnglesInspected(indexes, pred, path)
	}
	event.bounded = boundedFullFreshCoverage(ctx, req, pred, indexes)
	event.fullFresh = event.bounded != nil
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
			if angle.ReviewContractVersion == 3 {
				if _, err := findingRelatedPaths(finding.RelatedFiles); err != nil {
					return fmt.Errorf("%w: %w", errReviewUnknownScope, err)
				}
			}
			event.angleFindings[key] = true
		}
	}
	return nil
}

func boundedFullFreshCoverage(ctx context.Context, req gatepersist.Request, pred *bugPredecessor, indexes map[*bugPredecessor]map[string]reviewInspectionIndex) map[string]bool {
	selected := boundedCaptureSelection(req, pred)
	if selected == nil {
		return nil
	}
	ob, err := resolveSuccessorObligations(ctx, req, pred.scope)
	if err != nil {
		return nil
	}
	required := append(append([]string{}, ob.required...), selected...)
	if !allAnglesFresh(pred, required, indexes) {
		return nil
	}
	return pathSet(required)
}

func boundedCaptureSelection(req gatepersist.Request, pred *bugPredecessor) []string {
	receipt, exists, err := gaterun.ReadCaptureReceipt(req.RunDir)
	if err != nil || !exists || pred.scope.Source == nil {
		return nil
	}
	paths, exists, err := gaterun.ReadCapturePaths(req.RunDir)
	if err != nil || !exists || coverageDigest(paths) != receipt.PathsDigest {
		return nil
	}
	prefix, err := reviewRuntimePrefix(pred.scope.RuntimeProject)
	if err != nil {
		return nil
	}
	selected, err := parseCandidatePaths(paths, prefix)
	if err != nil {
		return nil
	}
	return selected
}

func allAnglesFresh(pred *bugPredecessor, required []string, indexes map[*bugPredecessor]map[string]reviewInspectionIndex) bool {
	for _, name := range reviewAngleNames {
		angle, found := pred.angles[name]
		if !found || !angle.CrossFileFresh || len(angle.CarriedUnits) != 0 {
			return false
		}
		for _, path := range required {
			if indexedDirectInspection(indexes, pred, name, bugCarriedUnit{Path: reviewGitPath(path)}) != nil {
				return false
			}
		}
	}
	return true
}
