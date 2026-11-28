package commands

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runTdCreate handles the `shark td create` command.
func runTdCreate(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	input, err := buildTdCreateInput(cmd, args[0])
	if err != nil {
		return err
	}

	// Step 2: Call service
	svc := getTechDebtService()
	td, fileWasLinked, err := svc.CreateTechDebt(cmd.Context(), input)
	if err != nil {
		return err
	}

	// Step 3: Format output
	projectRoot, _ := cli.FindProjectRoot()
	tdFilePath := td.GetFilePath()
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("tech-debt", td.Key, td.Title, tdFilePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("tech-debt", td.Key, td.Title, tdFilePath, projectRoot, fileWasLinked))
	return nil
}

// buildTdCreateInput reads the create flags into the service input. An invalid
// --size is rejected before the body is resolved.
func buildTdCreateInput(cmd *cobra.Command, title string) (services.CreateTechDebtInput, error) {
	category, _ := cmd.Flags().GetString("category")
	severity, _ := cmd.Flags().GetString("severity")
	effortEstimate, _ := cmd.Flags().GetString("effort-estimate")
	description, _ := cmd.Flags().GetString("description")
	filePath := getFileFlagValue(cmd)
	force, _ := cmd.Flags().GetBool("force")
	tags, _ := cmd.Flags().GetStringSlice("tag")

	// Apply defaults for category and severity if not provided
	if category == "" {
		category = string(models.TechDebtCategoryCodeQuality)
	}
	if severity == "" {
		severity = string(models.TechDebtSeverityMedium)
	}

	// Parse --size before calling the service so invalid values are rejected early.
	sizePtr, err := parseTdCreateSize(cmd)
	if err != nil {
		return services.CreateTechDebtInput{}, err
	}

	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return services.CreateTechDebtInput{}, err
	}

	input := services.CreateTechDebtInput{
		Title:          title,
		Category:       models.TechDebtCategory(category),
		Severity:       models.TechDebtSeverity(severity),
		EffortEstimate: effortEstimate,
		Description:    description,
		Force:          force,
		Size:           sizePtr,
		Tags:           tags,
		Body:           body,
	}

	if filePath != "" {
		input.FilePath = &filePath
	}
	return input, nil
}

// parseTdCreateSize returns the --size value, or nil when it is empty.
func parseTdCreateSize(cmd *cobra.Command) (*int, error) {
	sizeStr, _ := cmd.Flags().GetString("size")
	if sizeStr == "" {
		return nil, nil
	}
	n, err := models.ParseSize(sizeStr)
	if err != nil {
		return nil, fmt.Errorf("invalid --size value: %w", err)
	}
	return &n, nil
}
