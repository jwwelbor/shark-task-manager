package commands

// feature_helpers.go contains presentation/rendering helpers for feature commands.
// These are display-only functions that live in the command layer (not the service layer).

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"text/template"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/spf13/cobra"
)

// getFileFlagValue returns the value from --file, --filename, or --path flags (in that priority order).
func getFileFlagValue(cmd *cobra.Command) string {
	path, _ := cmd.Flags().GetString("path")
	if path != "" {
		return path
	}
	filename, _ := cmd.Flags().GetString("filename")
	if filename != "" {
		return filename
	}
	file, _ := cmd.Flags().GetString("file")
	return file
}

// resolveCustomFeatureFilePath resolves and validates a custom file path for a feature.
func resolveCustomFeatureFilePath(cmd *cobra.Command, projectRoot string, force bool) (string, string, error) {
	customFile := getFileFlagValue(cmd)
	if customFile == "" {
		return "", "", fmt.Errorf("no custom file path provided")
	}
	absPath, relPath, err := taskcreation.ValidateCustomFilename(customFile, projectRoot)
	if err != nil {
		return "", "", fmt.Errorf("invalid filename: %w", err)
	}
	dirPath := filepath.Dir(absPath)
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		return "", "", fmt.Errorf("failed to create directory structure: %w", err)
	}
	return absPath, relPath, nil
}

// renderFeatureTemplate reads and renders the feature markdown template.
func renderFeatureTemplate(epicKey, featureKey, featureSlug, title, description, filePath string) ([]byte, error) {
	templateContent, err := templates.ReadFileTemplate("feature.md")
	if err != nil {
		return nil, fmt.Errorf("failed to read feature template: %w (run 'shark admin install-shark-data' to customize file templates)", err)
	}

	data := FeatureTemplateData{
		EpicKey:     epicKey,
		FeatureKey:  featureKey,
		FeatureSlug: featureSlug,
		Title:       title,
		Description: description,
		FilePath:    filePath,
		Date:        time.Now().Format("2006-01-02"),
	}

	tmpl, err := template.New("feature").Parse(string(templateContent))
	if err != nil {
		return nil, fmt.Errorf("failed to parse feature template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("failed to render feature template: %w", err)
	}
	return buf.Bytes(), nil
}

// writeFeatureFile writes a feature file to disk and returns whether it was linked and any error.
func writeFeatureFile(content []byte, featureFilePath, projectRoot string) (bool, error) {
	writer := fileops.NewEntityFileWriter()
	writeResult, err := writer.WriteEntityFile(fileops.WriteOptions{
		Content:        content,
		ProjectRoot:    projectRoot,
		FilePath:       featureFilePath,
		Verbose:        cli.GlobalConfig.Verbose && !cli.GlobalConfig.JSON,
		EntityType:     "feature",
		UseAtomicWrite: false,
		Logger:         func(message string) { cli.Info(message) },
	})
	if err != nil {
		return false, err
	}
	return writeResult.Linked, nil
}

// resolveFeaturePath resolves the relative path to a feature file.
func resolveFeaturePath(ctx context.Context, feature *models.Feature) string {
	projectRoot, err := cli.FindProjectRoot()
	if err != nil || projectRoot == "" {
		return ""
	}
	featureSvc := cli.GetFeatureService()
	return featureSvc.ResolveFeaturePath(ctx, feature.Key, projectRoot)
}

// resolveFeatureFilePath returns the absolute file path for a new feature.
func resolveFeatureFilePath(feature *models.Feature, epicKey, projectRoot string) string {
	if feature.FilePath != nil {
		return filepath.Join(projectRoot, *feature.FilePath)
	}
	return filepath.Join(projectRoot, fmt.Sprintf("docs/plan/%s/%s/feature.md", epicKey, feature.Key))
}

// performFeatureDelete handles the core delete logic for a feature.
func performFeatureDelete(ctx context.Context, featureKey string, force bool) error {
	featureSvc := getFeatureCommandService()

	feature, err := featureSvc.GetFeature(ctx, featureKey)
	if err != nil {
		return classifyCommandError(err, "feature", featureKey)
	}

	tasks, err := featureSvc.ListTasksForFeature(ctx, feature.ID)
	if err != nil {
		return silentCLIError(2, fmt.Sprintf("Error: Failed to check for tasks: %v", err), err)
	}

	if len(tasks) > 0 && !force {
		cli.Error(fmt.Sprintf("Error: Feature %s has %d task(s)", featureKey, len(tasks)))
		if !cli.GlobalConfig.JSON {
			cli.Warning("This will CASCADE DELETE all tasks and their history")
			cli.Info(fmt.Sprintf("Use --force to confirm deletion: shark feature delete %s --force", featureKey))
		}
		return cli.NewSilentExitError(1, fmt.Errorf("feature %s has %d task(s)", featureKey, len(tasks)))
	}

	if err := backupFeatureBeforeDelete(len(tasks)); err != nil {
		return err
	}

	if err := featureSvc.DeleteFeature(ctx, featureKey); err != nil {
		return err
	}

	cli.Success(fmt.Sprintf("Feature %s deleted successfully", featureKey))
	if len(tasks) > 0 {
		cli.Warning(fmt.Sprintf("Cascade deleted %d task(s) and their history", len(tasks)))
	}
	return nil
}

// performFeatureUpdate handles the core update logic for a feature.
func performFeatureUpdate(ctx context.Context, featureKey string, cmd *cobra.Command) error {
	featureSvc := getFeatureCommandService()
	changed := false
	updates := services.FeatureUpdates{}

	if title, _ := cmd.Flags().GetString("title"); title != "" {
		updates.Title = &title
		changed = true
	}
	if description, _ := cmd.Flags().GetString("description"); description != "" {
		updates.Description = &description
		changed = true
	}

	flagChanged, err := applyFeatureUpdateFlags(cmd, &updates)
	if err != nil {
		return err
	}
	changed = changed || flagChanged

	if changed {
		if _, err := featureSvc.UpdateFeature(ctx, featureKey, updates); err != nil {
			return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeFeature, featureKey)
		}
	}

	identityChanged, err := updateFeatureIdentity(ctx, featureKey, cmd)
	if err != nil {
		return err
	}
	changed = changed || identityChanged

	if !changed {
		cli.Warning("No changes specified. Use --help to see available flags.")
		return nil
	}

	cli.Success(fmt.Sprintf("Feature %s updated successfully", featureKey))
	return nil
}

// parseFeatureListFlags parses and validates the feature list command flags/args.
// Returns epicFilter, statusFilter, sortBy, showAll, tagFilter, or error.
func parseFeatureListFlags(cmd *cobra.Command, args []string) (epicFilter, statusFilter, sortBy string, showAll bool, tagFilter []string, err error) {
	positionalEpic, parseErr := ParseFeatureListArgs(args)
	if parseErr != nil {
		return "", "", "", false, nil, parseErr
	}
	epicFilter, _ = cmd.Flags().GetString("epic")
	statusFilter, _ = cmd.Flags().GetString("status")
	sortBy, _ = cmd.Flags().GetString("sort-by")
	showAll, _ = cmd.Flags().GetBool("show-all")
	allFlag, _ := cmd.Flags().GetBool("all")
	showAll = showAll || allFlag
	// E28-F05 REQ-F-010: read the repeatable --tag flag; nil when absent (AC-T2).
	if rawTags, tagErr := cmd.Flags().GetStringSlice("tag"); tagErr == nil && len(rawTags) > 0 {
		tagFilter = rawTags
	}
	if positionalEpic != nil {
		epicFilter = *positionalEpic
	}
	statusFilter, err = validateFeatureListStatus(statusFilter)
	if err != nil {
		return "", "", "", false, nil, err
	}
	if err = validateFeatureListSort(sortBy); err != nil {
		return "", "", "", false, nil, err
	}

	return epicFilter, statusFilter, sortBy, showAll, tagFilter, nil
}

// buildFeatureGetJSON builds the JSON map for feature get output.
func buildFeatureGetJSON(feature *models.Feature, data *FeatureGetData, orchestratorAction interface{}) map[string]interface{} {
	validTransitions := GetValidTransitions(string(feature.Status), data.WorkflowCfg)
	statusSource := "calculated"
	if feature.StatusOverride {
		statusSource = "manual"
	}
	result := map[string]interface{}{
		"id": feature.ID, "epic_id": feature.EpicID, "key": feature.Key,
		"title": feature.Title, "description": feature.Description,
		"status": feature.Status, "status_source": statusSource,
		"status_override": feature.StatusOverride, "progress_pct": feature.ProgressPct,
		"path": data.DirPath, "filename": data.Filename,
		"created_at": feature.CreatedAt, "updated_at": feature.UpdatedAt,
		"tasks": data.Tasks, "status_breakdown": data.StatusBreakdown,
		"related_documents": data.RelatedDocs, "progress": data.ProgressInfo,
		"work_summary": data.WorkSummary, "action_items": data.ActionItems,
		"notes": data.Notes, "context_data": data.ContextData,
		"orchestrator_action": orchestratorAction,
		"valid_transitions":   validTransitions,
	}

	// Optional scalar fields (matching task builder pattern: include only when non-nil)
	if feature.Slug != nil {
		result["slug"] = *feature.Slug
	}
	if feature.FilePath != nil {
		result["file_path"] = *feature.FilePath
	}
	if feature.ExecutionOrder != nil {
		result["execution_order"] = *feature.ExecutionOrder
	}
	// B032 / E07-F42 REQ-F-006/007: always emit size and size_label keys (null
	// when unset) so `shark get <key> --json` is consistent across entity types.
	ensureSizeFieldsAlwaysPresent(result, feature)

	return result
}

func backupFeatureBeforeDelete(taskCount int) error {
	if taskCount <= 0 {
		return nil
	}
	dbPath, canBackup, err := cli.GetDatabasePathForBackup()
	if err != nil {
		return silentCLIError(2, fmt.Sprintf("Error: failed to get database path for backup: %v", err), err)
	}
	if canBackup {
		backupPath, err := db.BackupDatabase(dbPath)
		if err != nil {
			return silentCLIError(2, fmt.Sprintf("Error: Failed to create backup before deletion: %v", err), err)
		}
		if !cli.GlobalConfig.JSON {
			cli.Info(fmt.Sprintf("Database backup created: %s", backupPath))
		}
	}
	return nil
}

func applyFeatureUpdateFlags(cmd *cobra.Command, updates *services.FeatureUpdates) (bool, error) {
	changed := false
	var execOrder int
	var execOrderSet bool
	if cmd.Flags().Changed("order") {
		execOrder, _ = cmd.Flags().GetInt("order")
		execOrderSet = true
	} else if cmd.Flags().Changed("execution-order") {
		execOrder, _ = cmd.Flags().GetInt("execution-order")
		execOrderSet = true
	}

	if execOrderSet && execOrder != -1 {
		updates.ExecutionOrder = &execOrder
		changed = true
	}

	// E28-F04 REQ-F-012 / REQ-F-010: `--tag` on update is ADDITIVE only.
	// Guard with `Changed` so only explicit --tag usage sets Tags (nil
	// otherwise). The service-layer hook skips when len(Tags)==0.
	if cmd.Flags().Changed("tag") {
		tags, _ := cmd.Flags().GetStringSlice("tag")
		updates.Tags = tags
		changed = true
	}

	// E07-F42 REQ-F-005: three-way dispatch for --size on update.
	//   empty → no-op; "clear" → ClearSize=true; valid → Size=ptr(n).
	if cmd.Flags().Changed("size") {
		sizePtr, clearSize, sizeErr := parseSizeUpdateFlag(cmd)
		if sizeErr != nil {
			return false, sizeErr
		}
		updates.Size = sizePtr
		updates.ClearSize = clearSize
		changed = true
	}

	return changed, nil
}

func validateFeatureListStatus(value string) (string, error) {
	if value == "" {
		return value, nil
	}
	return ParseFeatureStatus(value)
}
func validateFeatureListSort(value string) error {
	if value != "" && value != "key" && value != "progress" && value != "status" {
		return fmt.Errorf("invalid sort-by '%s'. Must be one of: key, progress, status", value)
	}
	return nil
}

func updateFeatureIdentity(ctx context.Context, featureKey string, cmd *cobra.Command) (bool, error) {
	featureSvc := getFeatureCommandService()
	changed := false
	if newKey, _ := cmd.Flags().GetString("key"); newKey != "" {
		if err := ValidateNoSpaces(newKey, "feature"); err != nil {
			return false, silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
		}
		if newKey != featureKey {
			if err := featureSvc.UpdateFeatureKey(ctx, featureKey, newKey); err != nil {
				return false, silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
			}
			changed = true
		}
	}
	if customFile := getFileFlagValue(cmd); customFile != "" {
		if err := featureSvc.UpdateFeatureFilePath(ctx, featureKey, &customFile); err != nil {
			return false, silentCLIError(1, fmt.Sprintf("Error: Failed to update feature file path: %v", err), err)
		}
		changed = true
	}
	return changed, nil
}
