package commands

import (
	"context"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// Replaceable dependencies of `status advance` and `task next-status`. Each
// default is the production call; command tests substitute fakes.
var (
	advanceNextStatus      = dispatchNextStatus
	advanceTransition      = dispatchTransition
	advanceQuestionBlocker = func() questionBlockChecker { return cli.GetQuestionBlocker() }
	advanceConfig          = cli.GetConfig
	advanceRejectionNote   = checkRejectionNote

	newTaskNextStatusService = func() taskNextStatusService { return cli.GetTaskServiceWithDocs() }
)

// taskNextStatusService is the task behavior `task next-status` depends on.
type taskNextStatusService interface {
	GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error)
	GetNextStatusIgnoringUnmetDependencies(ctx context.Context, key string) (*services.NextStatusInfo, error)
	TransitionStatus(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)
}
