package workflow

import (
	"errors"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

// CompletionTerminalStatus returns the canonical completion terminal status
// for this workflow level.
//
// For route-based (steps:) workflows, it delegates directly to
// ArchiveTerminalStatus, preserving *config.AmbiguousSelectionError and
// validateTerminalProgressExclusion parity.
//
// For legacy status_flow workflows (which cannot express primary: true or
// action: archive across arbitrary _complete_ lists), it returns the first
// entry in special_statuses._complete_ whose metadata does not set
// ExcludeFromProgress (declaration order breaks ties among non-excluded
// terminals), falling back to ArchiveTerminalStatus when none qualify.
//
// Returns *config.NoCandidateError when s or s.workflow is nil or defines no
// completion terminal candidate.
func (s *Service) CompletionTerminalStatus() (string, error) {
	if s == nil || s.workflow == nil {
		return "", &config.NoCandidateError{Selection: "completion terminal"}
	}
	if s.workflow.HasSteps() {
		return s.ArchiveTerminalStatus()
	}
	for _, status := range s.workflow.SpecialStatuses[config.CompleteStatusKey] {
		if meta, ok := s.workflow.GetStatusMetadata(status); !ok || !meta.ExcludeFromProgress {
			return status, nil //shark:ordered legacy _complete_ declaration order breaks ties
		}
	}
	return s.ArchiveTerminalStatus()
}

// IsCompletionTerminalStatus reports whether status matches the workflow's
// canonical completion terminal status (case-insensitive after normalization).
//
// Empty/whitespace inputs and *config.NoCandidateError return (false, nil).
// *config.AmbiguousSelectionError is propagated to the caller.
func (s *Service) IsCompletionTerminalStatus(status string) (bool, error) {
	trimmed := strings.TrimSpace(status)
	if trimmed == "" {
		return false, nil
	}
	canonical, err := s.CompletionTerminalStatus()
	if err != nil {
		var noCandidate *config.NoCandidateError
		if errors.As(err, &noCandidate) {
			return false, nil
		}
		return false, err
	}
	return strings.EqualFold(s.NormalizeStatus(trimmed), s.NormalizeStatus(canonical)), nil
}
