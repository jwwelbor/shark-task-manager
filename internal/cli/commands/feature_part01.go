package commands

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/spf13/cobra"
)

// runFeatureCreate creates a new feature and its markdown file.
func runFeatureCreate(cmd *cobra.Command, args []string) error {
	if featureSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	input, featureTitle, projectRoot, err := parseCreateFeatureInput(cmd, args)
	if err != nil {
		return silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}

	featureSvc := getFeatureCommandService()
	feature, err := featureSvc.CreateFeature(ctx, input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeFeature, input.EpicKey)
	}

	featureFilePath := resolveFeatureFilePath(feature, input.EpicKey, projectRoot)
	featureSlug := fmt.Sprintf("%s-%s", feature.Key, utils.GenerateSlug(featureTitle))
	content, err := renderFeatureTemplate(input.EpicKey, feature.Key, featureSlug, featureTitle, featureCreateDescription, featureFilePath)
	if err != nil {
		return silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}
	if input.Body != "" {
		content = []byte(fileops.ReplaceBodyAfterFrontmatter(string(content), input.Body))
	}
	fileWasLinked, err := writeFeatureFile(content, featureFilePath, projectRoot)
	if err != nil {
		return silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("feature", feature.Key, featureTitle, featureFilePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("feature", feature.Key, featureTitle, featureFilePath, projectRoot, fileWasLinked))
	return nil
}

// runFeatureComplete completes all tasks in a feature.
func runFeatureComplete(cmd *cobra.Command, args []string) error {
	if featureCompletionCall == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	featureKey := args[0]
	force, _ := cmd.Flags().GetBool("force")

	if err := performFeatureComplete(ctx, featureKey, force); err != nil {
		var hold *models.DependencyHoldSelectionError
		if errors.As(err, &hold) {
			return hold
		}
		return handleServiceError(err, "feature", featureKey)
	}
	return nil
}

// runFeatureDelete deletes a feature and all its tasks.
func runFeatureDelete(cmd *cobra.Command, args []string) error {
	if featureSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	featureKey := args[0]
	force, _ := cmd.Flags().GetBool("force")

	if err := performFeatureDelete(ctx, featureKey, force); err != nil {
		return handleServiceError(err, "feature", featureKey)
	}
	return nil
}

// featureUpdateImpl defaults to nil so runFeatureUpdate can skip initCommandDB
// when tests inject a fake update implementation.
var featureUpdateImpl func(ctx context.Context, featureKey string, cmd *cobra.Command) error

// runFeatureUpdate updates a feature's properties.
func runFeatureUpdate(cmd *cobra.Command, args []string) error {
	if featureUpdateImpl == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	featureKey := args[0]
	if featureUpdateImpl != nil {
		return featureUpdateImpl(ctx, featureKey, cmd)
	}
	return performFeatureUpdate(ctx, featureKey, cmd)
}
