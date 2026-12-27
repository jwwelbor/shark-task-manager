package services

import "github.com/jwwelbor/shark-task-manager/internal/workflow"

// isHaltedWorkflowStatus reports whether status is a workflow parking step
// (e.g. on_hold, blocked) or sits in the blocked phase. Halted entities remain
// non-terminal (work is not finished) yet unselectable until resumed.
func isHaltedWorkflowStatus(wf *workflow.Service, status string) bool {
	return wf != nil && (wf.IsParkingStatus(status) || wf.IsBlockedStatus(status))
}

// FilterSelectablePlanChildren excludes direct children sitting in a halted
// (parking or blocked-phase) status from one-level hierarchy selection while
// preserving child ordering. Callers retain PlanHierarchyChildrenState's
// NonTerminalChildren count separately so halted children never trigger
// cascade auto-advance.
func FilterSelectablePlanChildren(
	workflows PlanHierarchyWorkflowProvider,
	parentType string,
	children []PlanHierarchyChild,
) []PlanHierarchyChild {
	if workflows == nil || len(children) == 0 {
		return children
	}
	childWorkflow := workflows.ForLevel(planHierarchyChildWorkflowLevel(parentType))
	if childWorkflow == nil {
		return children
	}
	selectable := make([]PlanHierarchyChild, 0, len(children))
	for _, child := range children {
		if isHaltedWorkflowStatus(childWorkflow, child.Status) {
			continue
		}
		selectable = append(selectable, child)
	}
	return selectable
}
