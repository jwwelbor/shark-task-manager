package runner

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
)

type previewProposals map[string]map[string]bugCarriedUnit

func parsePreviewProposals(data []byte) (previewProposals, error) {
	out := previewProposals{}
	if len(data) == 0 {
		return out, nil
	}
	var raw map[string][]bugCarriedUnit
	if err := decodeStrict(data, &raw); err != nil || raw == nil {
		return nil, fmt.Errorf("invalid parent review unit manifest")
	}
	for angle, units := range raw {
		if !isReviewAngle(angle) || units == nil {
			return nil, fmt.Errorf("invalid review angle proposal")
		}
		out[angle] = map[string]bugCarriedUnit{}
		for _, unit := range units {
			path := string(unit.Path)
			if !validReviewGitPath(path) || out[angle][path].Path != "" {
				return nil, fmt.Errorf("invalid or duplicate review unit")
			}
			out[angle][path] = unit
		}
	}
	return out, nil
}

func evaluatePreview(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, credit *bugCredit, seed *reviewPredecessorSeed, units previewProposals, result *ReviewPreview, capture previewCapture, unavailableReason string) {
	delta, _ := decodeBugSuccessorDelta(scope)
	var proposed []bugCarriedUnit
	for _, angle := range units {
		for _, unit := range angle {
			proposed = append(proposed, unit)
		}
	}
	verify := credit.verifier(ctx, req, scope, proposed, capture)
	effectiveChanged := successorChangedPaths(ctx, req, scope, delta)
	manifest := pathSet(scope.ChangedFiles)
	changed := pathSet(effectiveChanged)
	reopened := make(map[string]bool)
	for _, angle := range reviewAngleNames {
		for _, path := range scope.ChangedFiles {
			unit, proposed := units[angle][path]
			reason := previewUnitReason(angle, unit, proposed, seed, delta, manifest, changed, verify, unavailableReason)
			item := ReviewPreviewUnit{Path: path, Angle: angle, Disposition: "fresh", Reason: reason}
			if reason == "" {
				item.Disposition = "carried"
				result.CarryUnits[angle] = append(result.CarryUnits[angle], unit)
			} else if proposed {
				reopened[path] = true
			}
			result.Units = append(result.Units, item)
		}
		// Every angle still performs the fresh cross-file obligation.
		result.Reviewers = append(result.Reviewers, angle)
	}
	countPreviewPaths(result, scope.ChangedFiles)
	result.ReopenedCount = len(reopened)
	result.SuccessorOnlyPaths = successorOnlyPathsFromChanged(scope.ChangedFiles, effectiveChanged)
	result.SuccessorOnlyCount = len(result.SuccessorOnlyPaths)
}

func countPreviewPaths(result *ReviewPreview, paths []string) {
	fresh := make(map[string]bool, len(paths))
	for _, unit := range result.Units {
		if unit.Disposition == "fresh" {
			fresh[unit.Path] = true
		}
	}
	for _, path := range paths {
		if fresh[path] {
			result.FreshCount++
		} else {
			result.CarriedCount++
		}
	}
}

func previewUnitReason(angle string, unit bugCarriedUnit, proposed bool, seed *reviewPredecessorSeed, delta *bugSuccessorDelta, manifest, changed map[string]bool, verify bugUnitVerifier, unavailableReason string) string {
	if !proposed {
		return "no declared closed inputs"
	}
	if seed == nil {
		return unavailableReason
	}
	if delta == nil || verify == nil {
		return "successor comparison unavailable"
	}
	if unit.Version != 2 || unit.PredecessorRun != seed.RunID || unit.PredecessorOperation != seed.OperationDigest {
		return "predecessor identity differs"
	}
	if err := checkCarriedShape(unit, delta, manifest, changed); err != nil {
		return err.Error()
	}
	if err := verify(angle, unit); err != nil {
		return err.Error()
	}
	return ""
}
