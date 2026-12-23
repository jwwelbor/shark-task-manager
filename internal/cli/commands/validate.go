package commands

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/spf13/cobra"
)

// validateCmd represents the validate command
var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate database integrity",

	Long: `Validate database integrity by checking file paths and relationships.

This command checks:
- Task file paths exist on filesystem
- Features reference existing epics (relationship integrity)
- Tasks reference existing features (relationship integrity)
- Detects orphaned records (records with missing parents)

Examples:
  shark validate              Validate database integrity
  shark validate --json       Output results as JSON
  shark validate --verbose    Show detailed validation information`,
	RunE: runValidate,
}

var validateVerbose bool

func init() {
	// Register validate command with root
	adminCmd.AddCommand(validateCmd)

	// Add flags (--json is inherited from the global persistent flag)
	validateCmd.Flags().BoolVar(&validateVerbose, "verbose", false, "Show detailed validation information")
}

func runValidate(cmd *cobra.Command, args []string) error {
	// Step 1: Initialize DB before starting timeout
	if err := initCommandDB(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if validateVerbose && !cli.GlobalConfig.JSON {
		cli.Info("Starting validation...")
	}

	// Step 2: Call service (all repository wiring in accessor)
	validator := cli.GetValidationRunner()
	result, err := validator.Validate(ctx)
	if err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		if err := result.FormatJSON(os.Stdout); err != nil {
			return fmt.Errorf("failed to format JSON output: %w", err)
		}
	} else {
		if err := result.FormatHuman(os.Stdout); err != nil {
			return fmt.Errorf("failed to format output: %w", err)
		}
	}

	// Exit with appropriate code (silent: report was already written above)
	if !result.IsSuccess() {
		return cli.NewSilentExitError(1, fmt.Errorf("validation found %d issue(s)", result.Summary.TotalIssues))
	}

	return nil
}
