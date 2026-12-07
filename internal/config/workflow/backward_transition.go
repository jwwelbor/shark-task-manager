package workflow

import (
	"fmt"
	"strings"
)

// getPhaseOrder returns the ordering of phases for backward transition detection
// Lower numbers represent earlier phases in the workflow
// Returns -1 for unknown/any phases (which don't participate in backward detection)
func getPhaseOrder(phase string) int {
	phaseOrder := map[string]int{
		"planning":    0,
		"development": 1,
		"review":      2,
		"qa":          3,
		"approval":    4,
		"done":        5,
		"any":         -1, // Special phase that doesn't participate in order
		"blocked":     -1, // Special phase that doesn't participate in order
	}

	if order, found := phaseOrder[phase]; found {
		return order
	}

	// Unknown phases are treated as non-participating (-1)
	return -1
}

// IsBackwardTransition determines if a transition from one status to another is backward
// using phase ordering.
//
// Returns:
//   - (false, nil) for forward transitions or same phase
//   - (true, nil) for backward transitions
//   - (false, error) if either status is not found in metadata
//
// Special cases:
//   - Transitions to/from "any" phase are not considered backward
//   - Transitions to/from "blocked" phase are not considered backward
//   - If either status lacks phase metadata, returns (false, nil) - not backward
func (w *WorkflowConfig) IsBackwardTransition(fromStatus, toStatus string) (bool, error) {
	// Get metadata for both statuses
	fromMeta, fromFound := w.GetStatusMetadata(fromStatus)
	toMeta, toFound := w.GetStatusMetadata(toStatus)

	// If either status is not found in metadata, return error
	if !fromFound || !toFound {
		return false, fmt.Errorf("status not found in metadata: from=%s (found=%v), to=%s (found=%v)",
			fromStatus, fromFound, toStatus, toFound)
	}

	// If either status lacks phase information, treat as not backward
	if fromMeta.Phase == "" || toMeta.Phase == "" {
		return false, nil
	}

	// Get phase orders
	fromOrder := getPhaseOrder(fromMeta.Phase)
	toOrder := getPhaseOrder(toMeta.Phase)

	// If either phase is "any" or "blocked" (order = -1), not backward
	if fromOrder == -1 || toOrder == -1 {
		return false, nil
	}

	// Backward if new phase order is less than current phase order
	return toOrder < fromOrder, nil
}

// IsBugBackwardTransition also recognizes a distinct bug route whose only
// configured role is rework, even when phase ordering cannot classify it.
func (w *WorkflowConfig) IsBugBackwardTransition(fromStatus, toStatus string) (bool, error) {
	backward, err := w.IsBackwardTransition(fromStatus, toStatus)
	if err != nil || backward {
		return backward, err
	}
	from, _ := w.GetStatusMetadata(fromStatus)
	to, _ := w.GetStatusMetadata(toStatus)
	if from.Phase == "" || to.Phase == "" {
		return false, nil
	}
	return w.isUnambiguousReworkRoute(fromStatus, toStatus), nil
}

// isUnambiguousReworkRoute uses configured semantics without guessing when
// both success and rework outcomes lead to the same target.
func (w *WorkflowConfig) isUnambiguousReworkRoute(fromStatus, toStatus string) bool {
	if strings.EqualFold(fromStatus, toStatus) {
		return false
	}
	step, ok := w.GetStep(fromStatus)
	if !ok || step == nil {
		return false
	}
	rework := false
	for outcome, target := range step.Outcomes {
		if !strings.EqualFold(target, toStatus) {
			continue
		}
		if step.OutcomeRoles[outcome] != "route_rework" {
			return false
		}
		rework = true
	}
	return rework
}
