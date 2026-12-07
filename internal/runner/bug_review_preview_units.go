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
	valid := map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true, "f": true}
	for angle, units := range raw {
		if !valid[angle] || units == nil {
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

func evaluatePreview(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, credit *bugCredit, seed *reviewPredecessorSeed, units previewProposals, result *ReviewPreview, capture previewCapture) {
	delta, _ := decodeBugSuccessorDelta(scope)
	var proposed []bugCarriedUnit
	for _, angle := range units {
		for _, unit := range angle {
			proposed = append(proposed, unit)
		}
	}
	verify := credit.verifier(ctx, req, scope, proposed, capture)
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		for _, path := range scope.ChangedFiles {
			unit, proposed := units[angle][path]
			reason := previewUnitReason(angle, path, unit, proposed, seed, delta, scope, verify)
			item := ReviewPreviewUnit{Path: path, Angle: angle, Disposition: "fresh", Reason: reason}
			if reason == "" {
				item.Disposition = "carried"
				result.CarriedCount++
				result.CarryUnits[angle] = append(result.CarryUnits[angle], unit)
			} else {
				result.FreshCount++
			}
			result.Units = append(result.Units, item)
		}
		// Every angle still performs the fresh cross-file obligation.
		result.Reviewers = append(result.Reviewers, angle)
	}
}

func previewUnitReason(angle, path string, unit bugCarriedUnit, proposed bool, seed *reviewPredecessorSeed, delta *bugSuccessorDelta, scope bugCandidateScope, verify bugUnitVerifier) string {
	if !proposed {
		return "no declared closed inputs"
	}
	if seed == nil || delta == nil || verify == nil {
		return "validated predecessor unavailable"
	}
	if unit.Version != 2 || unit.PredecessorRun != seed.RunID || unit.PredecessorOperation != seed.OperationDigest {
		return "predecessor identity differs"
	}
	if err := checkCarriedShape(unit, delta, pathSet(scope.ChangedFiles), pathSet(delta.ChangedFiles)); err != nil {
		return err.Error()
	}
	if err := verify(angle, unit); err != nil {
		return err.Error()
	}
	return ""
}
