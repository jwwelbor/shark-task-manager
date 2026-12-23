package services

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	planhierarchyrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// CascadeChild is a (key, entityType) pair handed back to the `shark run`
// controller for recursive dispatch.
type CascadeChild struct {
	Key        string
	EntityType models.EntityType
}

// CascadeChildrenState describes the children under a cascade parent at the
// moment dispatch is evaluated.
//
// Children contains the ordered subset that is currently dispatchable:
// non-terminal children whose hard dependencies are satisfied. Unlike
// DescribeChildren, active claims are NOT filtered out so `shark run` retains
// its non-claim-filtering dispatch and Question-block semantics.
type CascadeChildrenState struct {
	Children            []CascadeChild
	TotalChildren       int
	NonTerminalChildren int
}

// DescribeDispatchableChildren returns the ordered list of currently
// dispatchable direct children for (parentType, parentKey) using a single
// set-oriented snapshot query.
//
// Leaf entity types (anything other than "epic" or "feature") short-circuit
// before calling snapshotReader.ReadDirectChildren and return the zero state.
// A missing epic/feature returns an error.
func (s *PlanHierarchyService) DescribeDispatchableChildren(
	ctx context.Context,
	parentType, parentKey string,
) (CascadeChildrenState, error) {
	if parentType != string(models.EntityTypeEpic) && parentType != string(models.EntityTypeFeature) {
		return CascadeChildrenState{}, nil
	}

	claimTTL := time.Duration(0)
	if s.claimPolicy != nil {
		claimTTL = s.claimPolicy.TTL()
	}
	snapshot, err := s.snapshotReader.ReadDirectChildren(
		ctx,
		parentType,
		parentKey,
		claimTTL,
		time.Now().UTC(),
	)
	if err != nil {
		return CascadeChildrenState{}, fmt.Errorf("describe dispatchable children for %s %s: %w", parentType, parentKey, err)
	}
	if !snapshot.ParentFound {
		return CascadeChildrenState{}, fmt.Errorf("%s %s not found", parentType, parentKey)
	}

	childWorkflow := s.workflowSvc.ForLevel(planHierarchyChildWorkflowLevel(parentType))
	isFeatureParent := parentType == string(models.EntityTypeFeature)
	var taskTerminal []string
	if isFeatureParent {
		taskTerminal = taskTerminalStatuses(childWorkflow)
	}
	return filterDispatchableCascadeChildren(s, snapshot.Children, childWorkflow, isFeatureParent, taskTerminal), nil
}

func filterDispatchableCascadeChildren(
	s *PlanHierarchyService,
	rawChildren []planhierarchyrepo.Child,
	childWorkflow *workflow.Service,
	isFeatureParent bool,
	taskTerminal []string,
) CascadeChildrenState {
	children := make([]CascadeChild, 0, len(rawChildren))
	nonTerminal := 0
	for _, child := range rawChildren {
		if s.isTerminalStatus(childWorkflow, child.Status) {
			continue
		}
		nonTerminal++
		if !planHierarchyDependenciesSatisfied(childWorkflow, child.Dependencies, isFeatureParent, taskTerminal) {
			continue
		}
		children = append(children, CascadeChild{
			Key:        child.Key,
			EntityType: child.EntityType,
		})
	}
	return CascadeChildrenState{
		Children:            children,
		TotalChildren:       len(rawChildren),
		NonTerminalChildren: nonTerminal,
	}
}
