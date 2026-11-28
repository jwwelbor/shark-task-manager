package commands

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runTdUpdate handles the `shark td update` command.
func runTdUpdate(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]

	updates, err := buildTdUpdates(cmd)
	if err != nil {
		return err
	}
	if !hasTdUpdate(updates) {
		return fmt.Errorf("at least one update flag is required (--title, --category, --severity, --effort-estimate, --description, --file, --size, or --tag)")
	}

	// Step 2: Call service
	svc := getTechDebtService()
	td, err := svc.UpdateTechDebt(cmd.Context(), key, updates)
	if err != nil {
		return mapRepositoryError("tech-debt", key, err)
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(td)
	}
	cli.Success(fmt.Sprintf("Updated tech-debt %s", td.Key))
	return nil
}

// buildTdUpdates reads the update flags into the service input.
func buildTdUpdates(cmd *cobra.Command) (services.TechDebtUpdates, error) {
	updates := services.TechDebtUpdates{}
	applyTdTextFlags(cmd, &updates)

	// Three-way dispatch for --size on update.
	//   empty → no-op; "clear" → ClearSize=true; valid → Size=ptr(n).
	if cmd.Flags().Changed("size") {
		sizePtr, clearSize, sizeErr := parseSizeUpdateFlag(cmd)
		if sizeErr != nil {
			return services.TechDebtUpdates{}, sizeErr
		}
		updates.Size = sizePtr
		updates.ClearSize = clearSize
	}

	// `--tag` on update is additive only. Guard with Changed so only
	// explicit --tag usage sets Tags (nil otherwise; empty = no change).
	if cmd.Flags().Changed("tag") {
		tags, _ := cmd.Flags().GetStringSlice("tag")
		updates.Tags = tags
	}
	return updates, nil
}

// applyTdTextFlags sets the string-valued fields from the supplied flags.
func applyTdTextFlags(cmd *cobra.Command, updates *services.TechDebtUpdates) {
	updates.Title = changedStringFlag(cmd, "title")
	updates.Category = (*models.TechDebtCategory)(changedStringFlag(cmd, "category"))
	updates.Severity = (*models.TechDebtSeverity)(changedStringFlag(cmd, "severity"))
	updates.EffortEstimate = changedStringFlag(cmd, "effort-estimate")
	updates.Description = changedStringFlag(cmd, "description")
	if v := getFileFlagValue(cmd); v != "" {
		updates.FilePath = &v
	}
}

// changedStringFlag returns the flag's value, or nil when it was not supplied.
func changedStringFlag(cmd *cobra.Command, name string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	value, _ := cmd.Flags().GetString(name)
	return &value
}

// hasTdUpdate reports whether any update was requested.
func hasTdUpdate(updates services.TechDebtUpdates) bool {
	return updates.Title != nil || updates.Category != nil || updates.Severity != nil ||
		updates.EffortEstimate != nil || updates.Description != nil || updates.FilePath != nil ||
		updates.Size != nil || updates.ClearSize || len(updates.Tags) > 0
}
