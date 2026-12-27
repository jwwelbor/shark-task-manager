package commands

import (
	"context"
	"fmt"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// parkingExitTarget decides what an automatic hop from a parking step does
// (B100). Live keyed `next` refuses: no live adapter certifies history against
// competing writers. Keyed `plan` previews the resume: the origin is the step
// the preview itself left (a synthetic parking arrival never reads persisted
// history) or, for a real parked start, the history-derived default target.
// refused is non-nil when the hop must stop; target is the origin otherwise.
func parkingExitTarget(
	ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy,
	entityType, key string, resp NextResponse, transitioner runner.EntityTransitioner,
) (target string, refused *NextResponse) {
	if !nextIsParkingStatus(entityType, resp.Status) {
		return "", nil
	}
	if strategy.mode != planResolutionMode || cache.planOverlay == nil {
		_, r := refuseParkingAutoExit(strategy, entityType, resp)
		return "", &r
	}
	origin, err := cache.planOverlay.parkingOrigin(ctx, entityType, key, resp.Status, transitioner)
	if err != nil {
		resp.Action = "error"
		resp.Error = err.Error()
		return "", &resp
	}
	return origin, nil
}

// parkingOrigin returns the step a preview resumes to from parking status.
func (o *planOverlay) parkingOrigin(
	ctx context.Context, entityType, key, parking string, transitioner runner.EntityTransitioner,
) (string, error) {
	ek := overlayEntityKey(entityType, key)
	chain := o.chain[ek]
	if origin, ok := o.chainOrigin(entityType, chain); ok {
		return origin, nil
	}
	if len(chain) > 1 {
		return "", fmt.Errorf("plan preview of %s %s reached parking step %q without a virtual origin", entityType, key, parking)
	}
	info, err := transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return "", err
	}
	origin, err := resolveDefaultAdvanceTarget(ctx, entityType, info)
	if err != nil {
		return "", err
	}
	o.realOrigin[ek] = origin
	return origin, nil
}

// parkingExitAllowed reports whether a virtual hop from parking source to
// target is the resume to the preview's origin.
func (o *planOverlay) parkingExitAllowed(entityType, key, target string) bool {
	ek := overlayEntityKey(entityType, key)
	if origin, ok := o.chainOrigin(entityType, o.chain[ek]); ok {
		return origin == target
	}
	return o.realOrigin[ek] == target
}

// chainOrigin is the latest nonparking status in the preview's own hop chain.
func (o *planOverlay) chainOrigin(entityType string, chain []string) (string, bool) {
	for i := len(chain) - 1; i >= 0; i-- {
		if !nextIsParkingStatus(entityType, chain[i]) {
			return chain[i], true
		}
	}
	return "", false
}

var nextIsParkingStatus = func(entityType, status string) bool {
	return status != "" && cli.GetWorkflowService().ForLevel(entityType).IsParkingStatus(status)
}

var planFilterSelectableChildren = func(parentType string, children []services.PlanHierarchyChild) []services.PlanHierarchyChild {
	return services.FilterSelectablePlanChildren(cli.GetWorkflowService(), parentType, children)
}

// refuseParkingAutoExit stops a live keyed-next automatic hop that would leave a
// parking step (B100). A parking step's return target is the step the entity
// was parked from, which only its history names; the sorted transition list
// never does, and no live adapter certifies the history against competing
// writers. The result is an "error" response, not "pause": a parent cascade
// drops a paused child and tries its siblings, which would hide the refusal,
// while an error child propagates to the harness. Keyed `shark plan` stops the
// same way: its read-only preview takes no hypothetical exit from a parking step.
func refuseParkingAutoExit(_ entityResolutionStrategy, entityType string, resp NextResponse) (bool, NextResponse) {
	if !nextIsParkingStatus(entityType, resp.Status) {
		return false, resp
	}
	resp.Action = "error"
	resp.Error = runner.ParkingAutoExitMessage(resp.Status)
	return true, resp
}
