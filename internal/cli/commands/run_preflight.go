package commands

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// cascadeAvailability is one subtree's preflight verdict: live when some
// descendant can dispatch, else the first Question block that parked it.
type cascadeAvailability struct {
	live  bool
	block *services.QuestionBlock
}

// cascadeWalker walks only the configured workflow hierarchy.
type cascadeWalker struct {
	ctx                    context.Context
	actionSvcRoot          config.ActionService
	childrenSvc            runner.CascadeChildrenService
	blocker                questionBlockChecker
	buildChildTransitioner func(context.Context, string) (runner.EntityTransitioner, error)
	rootStatus             string
}

// preflightCascadeQuestionBlock walks only the configured workflow hierarchy
// before the parent run acquires a lease. A blocked child is parked, matching
// keyed-next semantics: an eligible sibling keeps the cascade live, while an
// all-parked subtree returns its first compact handoff without a parent lease.
// It is intentionally separate from QuestionBlocker: hierarchy traversal
// belongs to the runner, while the gate remains a direct candidate lookup.
func preflightCascadeQuestionBlock(
	ctx context.Context,
	rootTransitioner runner.EntityTransitioner,
	actionSvcRoot config.ActionService,
	childrenSvc runner.CascadeChildrenService,
	blocker questionBlockChecker,
	buildChildTransitioner func(context.Context, string) (runner.EntityTransitioner, error),
	entityType, entityKey string,
) (*services.QuestionBlock, string, error) {
	if blocker == nil {
		return nil, "", nil
	}
	w := &cascadeWalker{ctx: ctx, actionSvcRoot: actionSvcRoot, childrenSvc: childrenSvc, blocker: blocker, buildChildTransitioner: buildChildTransitioner}
	state, err := w.walk(rootTransitioner, entityType, entityKey)
	return state.block, w.rootStatus, err
}

func (w *cascadeWalker) walk(transitioner runner.EntityTransitioner, candidateType, candidateKey string) (cascadeAvailability, error) {
	info, err := transitioner.GetNextStatus(w.ctx, candidateKey)
	if err != nil {
		return cascadeAvailability{}, fmt.Errorf("get status for %s: %w", candidateKey, err)
	}
	if w.rootStatus == "" {
		w.rootStatus = info.CurrentStatus
	}
	if info.IsTerminal {
		return cascadeAvailability{}, nil
	}
	block, err := w.blocker.Check(w.ctx, models.EntityType(candidateType), candidateKey)
	if err != nil {
		return cascadeAvailability{}, fmt.Errorf("check Question block for %s: %w", candidateKey, err)
	}
	if block != nil {
		return cascadeAvailability{block: block}, nil
	}
	workflowAction, err := narrowActionServiceForEntity(w.actionSvcRoot, candidateType).GetStatusAction(w.ctx, info.CurrentStatus)
	if err != nil {
		return cascadeAvailability{}, fmt.Errorf("get action for %s: %w", candidateKey, err)
	}
	if workflowAction == nil || runActionDoesNotDispatch(workflowAction.Action) {
		return cascadeAvailability{}, nil
	}
	if workflowAction.Action != config.ActionCascade {
		return cascadeAvailability{live: true}, nil
	}
	return w.walkChildren(candidateType, candidateKey)
}

func (w *cascadeWalker) walkChildren(candidateType, candidateKey string) (cascadeAvailability, error) {
	if w.childrenSvc == nil {
		return cascadeAvailability{}, fmt.Errorf("cascade action for %s has no children service", candidateKey)
	}
	children, err := w.childrenSvc.DescribeDispatchableChildren(w.ctx, candidateType, candidateKey)
	if err != nil {
		return cascadeAvailability{}, fmt.Errorf("list cascade children for %s: %w", candidateKey, err)
	}
	var firstBlock *services.QuestionBlock
	for _, child := range children.Children {
		childTransitioner, err := w.buildChildTransitioner(w.ctx, string(child.EntityType))
		if err != nil {
			return cascadeAvailability{}, fmt.Errorf("build transitioner for cascade child %s %s: %w", child.EntityType, child.Key, err)
		}
		childState, err := w.walk(childTransitioner, string(child.EntityType), child.Key)
		if err != nil {
			return cascadeAvailability{}, err
		}
		if childState.live {
			return cascadeAvailability{live: true}, nil
		}
		if firstBlock == nil && childState.block != nil {
			firstBlock = childState.block
		}
	}
	return cascadeAvailability{block: firstBlock}, nil
}
