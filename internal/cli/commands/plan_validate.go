package commands

import (
	"context"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// validatePlanTransition loads the entity and applies its live pre-write rules.
func validatePlanTransition(ctx context.Context, entityType, key, source, target string, opts services.TransitionOptions) error {
	level := normalizeEntityTypeForWorkflow(entityType)
	kind := models.EntityType(level)
	repo, err := cli.GetEntityRegistry().GetRepository(kind)
	if err != nil {
		return err
	}
	features := services.SimpleTransitionFeatures()
	if level == "task" || level == "feature" || level == "epic" {
		features = services.DefaultTransitionFeatures()
	}
	return cli.GetEntityService().ForLevel(level).ValidatePreviewTransition(ctx, repo, kind, key, source, target, opts, features)
}
