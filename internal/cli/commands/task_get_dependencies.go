package commands

import (
	"context"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

var taskGetResolveAction = func(ctx context.Context, task *models.Task) *config.PopulatedAction {
	return cli.GetDisplayService().ResolveTaskAction(ctx, task)
}

var taskGetTransitions = func(status string) []string {
	return GetValidTransitions(status, cli.GetWorkflowService().ForLevel("task").GetWorkflow())
}

var taskGetContext = func(ctx context.Context, key string) (*models.ContextData, error) {
	if svc := cli.GetContextService(); svc != nil {
		return svc.GetContext(ctx, models.EntityTypeTask, key)
	}
	return nil, nil
}
