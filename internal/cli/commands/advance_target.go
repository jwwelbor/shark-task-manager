package commands

import (
	"context"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// advanceTargetResolver chooses the default target from a parking step.
type advanceTargetResolver interface {
	DefaultAdvanceTarget(ctx context.Context, info *services.NextStatusInfo) (string, error)
}

// Replaceable dependencies of resolveDefaultAdvanceTarget.
var (
	isParkingStatus = func(entityType, status string) bool {
		return cli.GetWorkflowService().ForLevel(entityType).IsParkingStatus(status)
	}
	newAdvanceTargetResolver = func() advanceTargetResolver { return cli.GetParkingResumeService() }
)

// resolveDefaultAdvanceTarget is the single command-layer entry point for the
// target of a plain advance. Only a parking step constructs the resolver, so
// other statuses never touch the database.
func resolveDefaultAdvanceTarget(ctx context.Context, entityType string, info *services.NextStatusInfo) (string, error) {
	if info == nil || !isParkingStatus(entityType, info.CurrentStatus) {
		return services.FirstTransitionTarget(info)
	}
	return newAdvanceTargetResolver().DefaultAdvanceTarget(ctx, info)
}
