package commands

// feature_helpers.go contains presentation/rendering helpers for feature commands.
// These are display-only functions that live in the command layer (not the service layer).

import (
	"context"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	workflowconfig "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// featureCompletionCall defaults to nil so runFeatureComplete can skip
// initCommandDB when unit tests inject a fake completion call.
var featureCompletionCall func(ctx context.Context, key string, force bool) (*services.FeatureCompleteResult, error)

func invokeFeatureCompletion(ctx context.Context, key string, force bool) (*services.FeatureCompleteResult, error) {
	if featureCompletionCall != nil {
		return featureCompletionCall(ctx, key, force)
	}
	return cli.GetFeatureService().CompleteFeature(ctx, key, force)
}

// performFeatureComplete handles the core logic for the feature complete command.
func performFeatureComplete(ctx context.Context, featureKey string, force bool) error {

	if force {
		if err := prepareFeatureCompletionBackup(ctx, featureKey); err != nil {
			return err
		}
	}

	result, err := invokeFeatureCompletion(ctx, featureKey, force)
	if err != nil {
		return featureCompletionError(featureKey, err)
	}

	// Feature has no tasks — simple completion.
	if result.TotalCount == 0 {
		if cli.GlobalConfig.JSON {
			return cli.OutputJSON(result)
		}
		cli.Success(fmt.Sprintf("Feature %s completed (no tasks)", featureKey))
		return nil
	}

	if result.RequiresForce {
		return renderIncompleteFeatureCompletion(result)
	}

	// Success — tasks were completed.
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	hasIncomplete := len(result.AffectedTasks) > 0
	if hasIncomplete && force {
		cli.Success(fmt.Sprintf("Feature %s completed: Force-completed %d tasks (%d todo, %d in_progress, %d blocked, %d ready_for_review)",
			featureKey, len(result.AffectedTasks),
			result.StatusBreakdown["todo"], result.StatusBreakdown["in_progress"],
			result.StatusBreakdown["blocked"], result.StatusBreakdown["ready_for_review"]))
	} else {
		cli.Success(fmt.Sprintf("Feature %s completed: %d/%d tasks completed", featureKey, result.TotalCount, result.TotalCount))
	}
	return nil
}

func prepareFeatureCompletionBackup(ctx context.Context, featureKey string) error {
	// First check if force-completion requires a database backup.
	// We do a preliminary check by calling the service without force to see if there
	// are incomplete tasks. If force is set and there are incomplete tasks, back up first.
	// Do a dry-run check: call without force to detect incomplete tasks.
	dryResult, err := invokeFeatureCompletion(ctx, featureKey, false)
	var rejected *services.TransitionRejectedError
	if errors.As(err, &rejected) {
		return nil // the forced call overrides the workflow route; no tasks change
	}
	if err != nil {
		return featureCompletionError(featureKey, err)
	}
	if dryResult.RequiresForce {
		// There are incomplete tasks — back up database before force-completing.
		dbPath, canBackup, err := cli.GetDatabasePathForBackup()
		if err != nil {
			return silentCLIError(2, fmt.Sprintf("Error: failed to get database path for backup: %v", err), err)
		}
		if canBackup {
			backupPath, backupErr := CreateBackupIfForce(true, dbPath, "force complete feature")
			if backupErr != nil {
				return silentCLIError(2, fmt.Sprintf("Error: %v", backupErr), backupErr)
			}
			if backupPath != "" && !cli.GlobalConfig.JSON {
				cli.Info(fmt.Sprintf("Database backup created: %s", backupPath))
			}
		}
	}

	return nil
}

func renderIncompleteFeatureCompletion(result *services.FeatureCompleteResult) error {
	if !result.RequiresForce {
		return nil
	}
	if cli.GlobalConfig.JSON {
		if err := cli.OutputJSON(result); err != nil {
			return err
		}
		return cli.NewSilentExitError(3, fmt.Errorf("cannot complete feature with incomplete tasks"))
	}
	incompleteTasks := result.AffectedTasks
	cli.Warning("Cannot complete feature with incomplete tasks")
	fmt.Printf("  Status breakdown: %d todo, %d in_progress, %d blocked, %d ready_for_review\n",
		result.StatusBreakdown["todo"], result.StatusBreakdown["in_progress"],
		result.StatusBreakdown["blocked"], result.StatusBreakdown["ready_for_review"])
	fmt.Println("\nAffected tasks:")
	maxTasks := 10
	if len(incompleteTasks) < maxTasks {
		maxTasks = len(incompleteTasks)
	}
	for i := 0; i < maxTasks; i++ {
		fmt.Printf("  - %s\n", incompleteTasks[i])
	}
	if len(incompleteTasks) > 10 {
		fmt.Printf("  ... and %d more\n", len(incompleteTasks)-10)
	}
	cli.Info("Use --force to complete all tasks regardless of status")
	return cli.NewSilentExitError(3, fmt.Errorf("cannot complete feature with incomplete tasks"))
}

func featureCompletionError(featureKey string, err error) error {
	var hold *models.DependencyHoldSelectionError
	if errors.As(err, &hold) {
		return hold
	}
	var rejected *services.TransitionRejectedError
	if errors.As(err, &rejected) {
		return err
	}
	// B115 R10 §F23 divergence (E44-F01 spec REQ-F-003): never leak internal
	// workflow candidate names or primary: true text, while exiting 2 with no
	// "does not exist" misreport or --json cli.Info hint.
	var ambiguous *workflowconfig.AmbiguousSelectionError
	if errors.As(err, &ambiguous) {
		return silentCLIError(2, fmt.Sprintf("Error: failed to complete feature %s: internal workflow configuration error", featureKey), err)
	}
	return classifyCommandError(err, "feature", featureKey)
}
