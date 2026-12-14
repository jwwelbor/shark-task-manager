package runner

import (
	"fmt"
	"strings"
)

type activeFindingKey struct{ path, rule string }

type activeReviewEvent struct {
	review        bool
	position      int64 // history ID that orders this event against a force
	seed          *reviewPredecessorSeed
	complete      bool
	unknown       bool
	unknownCause  error
	fullFresh     bool
	bounded       map[string]bool
	fresh         map[string]bool
	findings      []bugReviewDecision
	angleFindings map[activeFindingKey]bool
}

type activeReviewFindings struct {
	impacts            map[activeFindingKey]reviewGitPaths
	impactPaths        map[string]bool
	unknown            bool
	unknownCause       error
	bounded            map[string]bool
	latest             *reviewPredecessorSeed
	latestRun          string // run and operation of the latest applied review event
	latestOp           string
	latestAt           int64
	forced             int64
	comparisonRequired bool
	comparisonSeed     *reviewPredecessorSeed
	comparisonErr      error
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
	s.impactPaths = nil
	s.clearResolved(event, present)
	for key, paths := range additions {
		s.impacts[key] = append(s.impacts[key], paths...)
	}
	return nil
}

// requireImmediate refuses a credit whose run and operation are not the latest
// review applied within the window the fold saw (admission, or QA's cutoff at
// the accepted review). An older review's inspections are not the immediate
// predecessor's, whatever its frozen receipt says.
func (s *activeReviewFindings) requireImmediate(unit bugCarriedUnit) error {
	if s.latestRun != unit.PredecessorRun || s.latestOp != unit.PredecessorOperation {
		return fmt.Errorf("credited review %s is not the latest applied review", unit.PredecessorRun)
	}
	return nil
}

func (s *activeReviewFindings) requireUnaffected(unit bugCarriedUnit) error {
	if s.unknown {
		return s.unknownCause
	}
	targets := uniqueOrderedPaths(append([]string{string(unit.Path)}, unit.Inputs...))
	if s.bounded != nil {
		for _, path := range targets {
			if !s.bounded[path] {
				return fmt.Errorf("review path %q is outside the bounded fresh scope", path)
			}
		}
	}
	if s.impactPaths == nil {
		s.impactPaths = make(map[string]bool)
		for _, impact := range s.impacts {
			for _, path := range impact {
				s.impactPaths[path] = true
			}
		}
	}
	for _, path := range targets {
		if s.impactPaths[path] {
			return fmt.Errorf("review finding affects %q", path)
		}
	}
	return nil
}

func uniqueOrderedPaths(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	ordered := make([]string, 0, len(paths))
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		ordered = append(ordered, path)
	}
	return ordered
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
		s.raiseUnknown(event.unknownCause)
	} else if event.complete && event.fullFresh {
		if s.unknown || s.bounded != nil {
			s.bounded = event.bounded
		}
		s.unknown, s.unknownCause = false, nil
	}
}

// raiseUnknown keeps the first cause of a standing barrier.
func (s *activeReviewFindings) raiseUnknown(cause error) {
	if s.unknown {
		return
	}
	if cause == nil {
		cause = errReviewUnknownScope
	}
	s.unknown, s.unknownCause = true, cause
}
