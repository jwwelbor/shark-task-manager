package runner

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
)

func supportedBugReviewVersion(version int) bool { return version == 0 || version == 2 || version == 3 }

// findingRelatedPaths preserves legacy extension interpretation while requiring
// an explicit, unique set of canonical paths for packet v3.
func findingRelatedPaths(raw json.RawMessage) (reviewGitPaths, error) {
	if raw == nil {
		return nil, fmt.Errorf("related_files is required")
	}
	var paths reviewGitPaths
	if err := decodeReviewJSON(raw, &paths); err != nil {
		return nil, fmt.Errorf("invalid related_files: %w", err)
	}
	seen := map[string]bool{}
	for _, path := range paths {
		if seen[path] {
			return nil, fmt.Errorf("duplicate related_files path")
		}
		seen[path] = true
	}
	return paths, nil
}

func equalFindingRelatedPaths(a, b json.RawMessage) bool {
	left, err := findingRelatedPaths(a)
	if err != nil {
		return false
	}
	right, err := findingRelatedPaths(b)
	if err != nil || len(left) != len(right) {
		return false
	}
	set := pathSet(left)
	for _, path := range right {
		if !set[path] {
			return false
		}
	}
	return true
}

// predecessorFindingImpacts extracts parent-validated finding scope. A
// result-level finding without a valid packet v3 link invalidates the whole
// predecessor.
func predecessorFindingImpacts(ctx context.Context, req gatepersist.Request) ([]reviewGitPaths, error) {
	_, data, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return nil, err
	}
	var packet bugReviewDecisions
	if err := decodeReviewJSON(data, &packet); err != nil {
		return nil, err
	}
	if packet.ReviewContractVersion == 2 {
		return nil, requireNoV2FindingScope(req)
	}
	if packet.ReviewContractVersion != 3 {
		return nil, fmt.Errorf("unknown review finding scope")
	}
	if err := requireScopedV3GateFindings(req, packet.Findings); err != nil {
		return nil, err
	}
	if err := resolvePredecessorFindingPaths(ctx, req, packet.Findings); err != nil {
		return nil, err
	}
	return collectV3FindingImpacts(packet.Findings)
}

// requireScopedV3GateFindings accepts result-level findings on a packet v3 code
// review only when each one names unrefuted packet decisions, and no decision
// is named twice. Those decisions already carry the file impact, so a valid
// link adds none.
func requireScopedV3GateFindings(req gatepersist.Request, decisions []bugReviewDecision) error {
	if req.Gate != "code_review" {
		return requireNoGateFindings(req)
	}
	findings, err := reviewGateFindings(req)
	if err != nil {
		return err
	}
	linkable := make(map[string]bool, len(decisions))
	for _, decision := range decisions {
		if decision.FindingID != "" && decision.Disposition != "refuted" {
			linkable[decision.FindingID] = true
		}
	}
	for _, finding := range findings {
		if len(finding.ReviewFindingIDs) == 0 {
			return fmt.Errorf("failed review finding scope is unknown, finding is unlinked: %w", errReviewUnknownScope)
		}
		for _, id := range finding.ReviewFindingIDs {
			if !linkable[id] {
				return fmt.Errorf("failed review finding scope is unknown, link %q is invalid: %w", id, errReviewUnknownScope)
			}
			delete(linkable, id)
		}
	}
	return nil
}

func collectV3FindingImpacts(findings []bugReviewDecision) ([]reviewGitPaths, error) {
	var impacts []reviewGitPaths
	for _, finding := range findings {
		related, err := findingRelatedPaths(finding.RelatedFiles)
		if err != nil {
			return nil, err
		}
		if !validReviewGitPath(string(finding.File)) {
			return nil, fmt.Errorf("invalid finding primary path")
		}
		if finding.Disposition == "refuted" {
			continue
		}
		impacts = append(impacts, append(reviewGitPaths{string(finding.File)}, related...))
	}
	return impacts, nil
}

func (p *bugPredecessor) requireUnaffectedUnit(unit bugCarriedUnit) error {
	if p.activeFindings != nil {
		return p.activeFindings.requireUnaffected(unit)
	}
	targets := pathSet(append([]string{string(unit.Path)}, unit.Inputs...))
	for _, impact := range p.findingImpacts {
		for _, path := range impact {
			if targets[path] {
				return fmt.Errorf("review finding affects %q", path)
			}
		}
	}
	return nil
}
