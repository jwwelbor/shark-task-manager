package runner

import (
	"fmt"
	"strings"
)

type activeFindingKey struct{ path, rule string }

type activeReviewEvent struct {
	review        bool
	seed          *reviewPredecessorSeed
	complete      bool
	unknown       bool
	unknownReason string
	fullFresh     bool
	bounded       map[string]bool
	fresh         map[string]bool
	findings      []bugReviewDecision
	angleFindings map[activeFindingKey]bool
}

type activeReviewFindings struct {
	impacts       map[activeFindingKey]reviewGitPaths
	unknown       bool
	unknownReason string
	bounded       map[string]bool
	latest        *reviewPredecessorSeed
}

func newActiveReviewFindings() *activeReviewFindings {
	return &activeReviewFindings{impacts: make(map[activeFindingKey]reviewGitPaths)}
}

// observe accepts only events whose complete packet and provenance have already
// been verified by the parent. Incomplete events cannot clear earlier findings.
func (s *activeReviewFindings) observe(event activeReviewEvent) error {
	present, additions, err := activeFindingAdditions(event.findings)
	if err != nil {
		return err
	}
	s.clearResolved(event, present)
	for key, paths := range additions {
		s.impacts[key] = append(s.impacts[key], paths...)
	}
	return nil
}

func (s *activeReviewFindings) requireUnaffected(unit bugCarriedUnit) error {
	if s.unknown {
		return fmt.Errorf("review history contains unknown finding scope: %s", s.unknownReason)
	}
	targets := pathSet(append([]string{string(unit.Path)}, unit.Inputs...))
	if s.bounded != nil {
		for path := range targets {
			if !s.bounded[path] {
				return fmt.Errorf("review path %q is outside the bounded fresh scope", path)
			}
		}
	}
	for _, impact := range s.impacts {
		for _, path := range impact {
			if targets[path] {
				return fmt.Errorf("review finding affects %q", path)
			}
		}
	}
	return nil
}

func freshReviewPrimary(pred *bugPredecessor, path string) bool {
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		if pred.inspectedDirectly(name, bugCarriedUnit{Path: reviewGitPath(path)}) != nil {
			return false
		}
	}
	return true
}

func activeFindingAdditions(findings []bugReviewDecision) (map[activeFindingKey]bool, map[activeFindingKey]reviewGitPaths, error) {
	present := make(map[activeFindingKey]bool)
	additions := make(map[activeFindingKey]reviewGitPaths)
	for _, finding := range findings {
		key := activeFindingKey{string(finding.File), finding.Rule}
		if !validReviewGitPath(key.path) || strings.TrimSpace(key.rule) == "" {
			return nil, nil, fmt.Errorf("review finding identity is unknown")
		}
		related, err := findingRelatedPaths(finding.RelatedFiles)
		if err != nil {
			return nil, nil, err
		}
		present[key] = true
		if finding.Disposition != "refuted" {
			additions[key] = append(additions[key], append(reviewGitPaths{key.path}, related...)...)
		}
	}
	return present, additions, nil
}

func (s *activeReviewFindings) clearResolved(event activeReviewEvent, present map[activeFindingKey]bool) {
	s.updateUnknownBoundary(event)
	if event.complete && !event.unknown {
		for key := range s.impacts {
			if event.fresh[key.path] && !present[key] && !event.angleFindings[key] {
				delete(s.impacts, key)
			}
		}
	}
}

func (s *activeReviewFindings) updateUnknownBoundary(event activeReviewEvent) {
	if event.unknown {
		s.unknown = true
		s.unknownReason = event.unknownReason
	} else if event.complete && event.fullFresh {
		if s.unknown || s.bounded != nil {
			s.bounded = event.bounded
		}
		s.unknown = false
	}
}
