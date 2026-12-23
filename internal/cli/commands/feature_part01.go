package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/spf13/cobra"
)

// runFeatureCreate creates a new feature and its markdown file.
func runFeatureCreate(cmd *cobra.Command, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	input, featureTitle, projectRoot, err := parseCreateFeatureInput(cmd, args)
	if err != nil {
		cli.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	featureSvc := cli.GetFeatureService()
	feature, err := featureSvc.CreateFeature(ctx, input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeFeature, input.EpicKey)
	}

	featureFilePath := resolveFeatureFilePath(feature, input.EpicKey, projectRoot)
	featureSlug := fmt.Sprintf("%s-%s", feature.Key, utils.GenerateSlug(featureTitle))
	content, err := renderFeatureTemplate(input.EpicKey, feature.Key, featureSlug, featureTitle, featureCreateDescription, featureFilePath)
	if err != nil {
		cli.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}
	if input.Body != "" {
		content = []byte(fileops.ReplaceBodyAfterFrontmatter(string(content), input.Body))
	}
	fileWasLinked, err := writeFeatureFile(content, featureFilePath, projectRoot)
	if err != nil {
		cli.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("feature", feature.Key, featureTitle, featureFilePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("feature", feature.Key, featureTitle, featureFilePath, projectRoot, fileWasLinked))
	return nil
}

// runFeatureComplete completes all tasks in a feature.
func runFeatureComplete(cmd *cobra.Command, args []string) error {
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	featureKey := args[0]
	force, _ := cmd.Flags().GetBool("force")

	if err := performFeatureDelete(ctx, featureKey, force); err != nil {
		return handleServiceError(err, "feature", featureKey)
	}
	return nil
}

// featureUpdateImpl is the function called by runFeatureUpdate to perform the
// update. It is a package-level variable so tests can override it without
// touching the real database.
var featureUpdateImpl = func(ctx context.Context, featureKey string, cmd *cobra.Command) error {
	return performFeatureUpdate(ctx, featureKey, cmd)
}

// runFeatureUpdate updates a feature's properties.
func runFeatureUpdate(cmd *cobra.Command, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	featureKey := args[0]

	return featureUpdateImpl(ctx, featureKey, cmd)
}
