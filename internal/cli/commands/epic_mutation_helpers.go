package commands

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"text/template"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/spf13/cobra"
)

func silentCLIError(code int, msg string, err error) error {
	cli.Error(msg)
	return cli.NewSilentExitError(code, err)
}

func pickCustomFileFlag(cmd *cobra.Command) string {
	file, _ := cmd.Flags().GetString("file")
	filename, _ := cmd.Flags().GetString("filename")
	path, _ := cmd.Flags().GetString("path")
	if path != "" {
		return path
	}
	if filename != "" {
		return filename
	}
	return file
}

func parseCreateEpicInput(cmd *cobra.Command, epicTitle, projectRoot string) (services.CreateEpicInput, string, error) {
	priorityStr, _ := cmd.Flags().GetString("priority")
	if priorityStr == "" {
		priorityStr = "medium"
	}
	priorityStr, err := ParseEpicPriority(priorityStr)
	if err != nil {
		return services.CreateEpicInput{}, "", silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}
	bvPtr, err := parseOptionalBusinessValue(cmd)
	if err != nil {
		return services.CreateEpicInput{}, "", err
	}
	statusStr, err := parseCreateEpicStatus(cmd)
	if err != nil {
		return services.CreateEpicInput{}, "", err
	}
	if epicCreateKey != "" {
		if err := ValidateNoSpaces(epicCreateKey, "epic"); err != nil {
			return services.CreateEpicInput{}, "", silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
		}
	}
	customFilePath, actualFilePath, err := resolveCustomEpicFile(cmd, projectRoot)
	if err != nil {
		return services.CreateEpicInput{}, "", err
	}
	sizePtr, err := parseOptionalCreateSize(cmd)
	if err != nil {
		return services.CreateEpicInput{}, "", err
	}
	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return services.CreateEpicInput{}, "", err
	}
	force, _ := cmd.Flags().GetBool("force")
	tags, _ := cmd.Flags().GetStringSlice("tag")
	input := services.CreateEpicInput{
		Title: epicTitle, Description: &epicCreateDescription, Status: statusStr,
		Priority: priorityStr, BusinessValue: bvPtr, CustomKey: epicCreateKey,
		Force: force, Tags: tags, Size: sizePtr, Body: body, FilePath: customFilePath,
	}
	return input, actualFilePath, nil
}

func parseOptionalBusinessValue(cmd *cobra.Command) (*string, error) {
	bvStr, _ := cmd.Flags().GetString("business-value")
	if bvStr == "" {
		return nil, nil
	}
	validated, err := ParseEpicPriority(bvStr)
	if err != nil {
		return nil, silentCLIError(1, fmt.Sprintf("Error: Invalid business-value: %v", err), err)
	}
	return &validated, nil
}

func parseCreateEpicStatus(cmd *cobra.Command) (string, error) {
	statusStr, _ := cmd.Flags().GetString("status")
	if statusStr == "" {
		statusStr = "draft"
	}
	validated, err := ParseEpicStatus(statusStr)
	if err != nil {
		return "", silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}
	return validated, nil
}

func resolveCustomEpicFile(cmd *cobra.Command, projectRoot string) (*string, string, error) {
	customFile := pickCustomFileFlag(cmd)
	if customFile == "" {
		return nil, "", nil
	}
	absPath, relPath, err := taskcreation.ValidateCustomFilename(customFile, projectRoot)
	if err != nil {
		return nil, "", silentCLIError(1, fmt.Sprintf("Error: Invalid filename: %v", err), err)
	}
	return &relPath, absPath, nil
}

func parseOptionalCreateSize(cmd *cobra.Command) (*int, error) {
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

func performEpicCreate(ctx context.Context, epicTitle string, cmd *cobra.Command) error {
	projectRoot, err := cli.FindProjectRoot()
	if err != nil {
		return silentCLIError(1, fmt.Sprintf("Failed to find project root: %s", err.Error()), err)
	}
	input, actualFilePath, err := parseCreateEpicInput(cmd, epicTitle, projectRoot)
	if err != nil {
		return err
	}
	epic, err := getEpicMutationService().CreateEpic(ctx, input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeEpic, epicTitle)
	}
	if actualFilePath == "" {
		epicDir := fmt.Sprintf("docs/plan/%s-%s", epic.Key, utils.GenerateSlug(epicTitle))
		if err := os.MkdirAll(epicDir, 0755); err != nil {
			return silentCLIError(1, fmt.Sprintf("Error: Failed to create epic directory: %v", err), err)
		}
		actualFilePath = fmt.Sprintf("%s/epic.md", epicDir)
	}
	fileWasLinked, err := writeEpicMarkdownFile(epic.Key, epicTitle, actualFilePath, projectRoot, input.Body)
	if err != nil {
		return err
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("epic", epic.Key, epicTitle, actualFilePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("epic", epic.Key, epicTitle, actualFilePath, projectRoot, fileWasLinked))
	return nil
}

func writeEpicMarkdownFile(epicKey, epicTitle, actualFilePath, projectRoot, body string) (bool, error) {
	templateContent, err := templates.ReadFileTemplate("epic.md")
	if err != nil {
		cli.Error(fmt.Sprintf("Error: Failed to read epic template: %v", err))
		if !cli.GlobalConfig.JSON {
			cli.Info("Run 'shark admin install-shark-data' to customize file templates")
		}
		return false, cli.NewSilentExitError(1, err)
	}
	tmpl, err := template.New("epic").Parse(string(templateContent))
	if err != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: Failed to parse epic template: %v", err), err)
	}
	var buf bytes.Buffer
	data := EpicTemplateData{
		EpicKey: epicKey, EpicSlug: epicKey, Title: epicTitle,
		Description: epicCreateDescription, FilePath: actualFilePath, Date: time.Now().Format("2006-01-02"),
	}
	if err := tmpl.Execute(&buf, data); err != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: Failed to render epic template: %v", err), err)
	}
	rendered := buf.Bytes()
	if body != "" {
		rendered = []byte(fileops.ReplaceBodyAfterFrontmatter(string(rendered), body))
	}
	result, err := fileops.NewEntityFileWriter().WriteEntityFile(fileops.WriteOptions{
		Content: rendered, ProjectRoot: projectRoot, FilePath: actualFilePath,
		Verbose: cli.GlobalConfig.Verbose, EntityType: "epic", UseAtomicWrite: false,
		Logger: func(message string) { cli.Info(message) },
	})
	if err != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}
	return result.Linked, nil
}

func performEpicComplete(ctx context.Context, epicKey string, force bool) error {
	result, err := getEpicMutationService().CompleteEpic(ctx, epicKey, force, getAgentIdentifier(""))
	if err != nil {
		return silentCLIError(2, fmt.Sprintf("Error: %v", err), err)
	}
	if result.FeatureCount == 0 {
		cli.Info(fmt.Sprintf("Epic %s has no features to complete", epicKey))
		return nil
	}
	if result.TotalCount == 0 {
		cli.Info(fmt.Sprintf("Epic %s has no tasks to complete", epicKey))
		return nil
	}
	if result.RequiresForce {
		return renderIncompleteEpicCompletion(result)
	}
	if result.ForceCompleted {
		if err := backupBeforeForceCompleteEpic(force); err != nil {
			return err
		}
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}
	if result.ForceCompleted {
		b := result.StatusBreakdown
		cli.Success(fmt.Sprintf("Epic %s completed: Force-completed %d tasks (%d todo, %d in_progress, %d blocked, %d ready_for_review)",
			epicKey, len(result.AffectedTasks), b["todo"], b["in_progress"], b["blocked"], b["ready_for_review"]))
		return nil
	}
	cli.Success(fmt.Sprintf("Epic %s completed: %d/%d tasks completed across %d feature(s)", epicKey, result.TotalCount, result.TotalCount, result.FeatureCount))
	return nil
}

func renderIncompleteEpicCompletion(result *services.EpicCompleteResult) error {
	if cli.GlobalConfig.JSON {
		_ = cli.OutputJSON(result)
		return cli.NewSilentExitError(3, fmt.Errorf("cannot complete epic with incomplete tasks"))
	}
	cli.Warning("Cannot complete epic with incomplete tasks")
	fmt.Printf("\nTotal tasks: %d\nStatus breakdown: ", result.TotalCount)
	parts := []string{}
	for _, st := range []string{"todo", "in_progress", "blocked", "ready_for_review"} {
		if count, ok := result.StatusBreakdown[st]; ok && count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count, st))
		}
	}
	fmt.Println(strings.Join(parts, ", "))
	fmt.Println("\nFeature breakdown:")
	for featureKey, d := range result.IncompleteDetails {
		if d.IncompleteCount == 0 {
			fmt.Printf("  %s: %d tasks (all ready_for_review or completed)\n", featureKey, d.TotalTasks)
			continue
		}
		fmt.Printf("  %s: %d tasks (%d incomplete)\n", featureKey, d.TotalTasks, d.IncompleteCount)
	}
	cli.Info("\nUse --force to complete all tasks regardless of status")
	return cli.NewSilentExitError(3, fmt.Errorf("cannot complete epic with incomplete tasks"))
}

func backupBeforeForceCompleteEpic(force bool) error {
	dbPath, canBackup, backupErr := cli.GetDatabasePathForBackup()
	if backupErr != nil {
		return silentCLIError(2, fmt.Sprintf("Error: failed to get database path for backup: %v", backupErr), backupErr)
	}
	if !canBackup {
		if cli.GlobalConfig.Verbose {
			cli.Info("Using cloud database - backup handled by provider")
		}
		return nil
	}
	backupPath, err := CreateBackupIfForce(force, dbPath, "force complete epic")
	if err != nil {
		cli.Error(fmt.Sprintf("Error: %v", err))
		if !cli.GlobalConfig.JSON {
			cli.Info("Aborting operation to prevent data loss")
		}
		return cli.NewSilentExitError(2, err)
	}
	if backupPath != "" && !cli.GlobalConfig.JSON {
		cli.Info(fmt.Sprintf("Database backup created: %s", backupPath))
	}
	return nil
}

func performEpicDelete(ctx context.Context, epicKey string, force bool) error {
	epicSvc := getEpicMutationService()
	epic, err := epicSvc.GetEpic(ctx, epicKey)
	if err != nil {
		return classifyCommandError(err, "epic", epicKey)
	}
	features, err := epicSvc.GetFeatures(ctx, epic.Key)
	if err != nil {
		return silentCLIError(2, fmt.Sprintf("Error: Failed to check for features: %v", err), err)
	}
	if len(features) > 0 && !force {
		cli.Error(fmt.Sprintf("Error: Epic %s has %d feature(s)", epicKey, len(features)))
		if !cli.GlobalConfig.JSON {
			cli.Warning("This will CASCADE DELETE all features and their tasks")
			cli.Info(fmt.Sprintf("Use --force to confirm deletion: shark epic delete %s --force", epicKey))
		}
		return cli.NewSilentExitError(1, fmt.Errorf("epic %s has %d feature(s)", epicKey, len(features)))
	}
	if len(features) > 0 {
		if err := backupBeforeEpicDelete(); err != nil {
			return err
		}
	}
	if err := epicSvc.DeleteEpic(ctx, epic.Key); err != nil {
		return silentCLIError(2, fmt.Sprintf("Error: Failed to delete epic: %v", err), err)
	}
	cli.Success(fmt.Sprintf("Epic %s deleted successfully", epicKey))
	if len(features) > 0 {
		cli.Warning(fmt.Sprintf("Cascade deleted %d feature(s) and their tasks", len(features)))
	}
	return nil
}

func backupBeforeEpicDelete() error {
	dbPath, canBackup, err := cli.GetDatabasePathForBackup()
	if err != nil {
		return silentCLIError(2, fmt.Sprintf("Error: failed to get database path for backup: %v", err), err)
	}
	if !canBackup {
		if cli.GlobalConfig.Verbose {
			cli.Info("Using cloud database - backup handled by provider")
		}
		return nil
	}
	backupPath, err := db.BackupDatabase(dbPath)
	if err != nil {
		cli.Error(fmt.Sprintf("Error: Failed to create backup before deletion: %v", err))
		if !cli.GlobalConfig.JSON {
			cli.Info("Aborting deletion to prevent data loss")
		}
		return cli.NewSilentExitError(2, err)
	}
	if !cli.GlobalConfig.JSON {
		cli.Info(fmt.Sprintf("Database backup created: %s", backupPath))
	}
	return nil
}

func performEpicUpdate(ctx context.Context, epicKey string, cmd *cobra.Command) error {
	epicSvc := getEpicMutationService()
	if _, err := epicSvc.GetEpic(ctx, epicKey); err != nil {
		return classifyCommandError(err, "epic", epicKey)
	}
	changed, err := applyEpicFieldUpdates(ctx, epicSvc, epicKey, cmd)
	if err != nil {
		return err
	}
	renamed, err := applyEpicKeyRename(ctx, epicSvc, epicKey, cmd)
	if err != nil {
		return err
	}
	fileUpdated, err := applyEpicFilePathUpdate(ctx, epicSvc, epicKey, cmd)
	if err != nil {
		return err
	}
	if !changed && !renamed && !fileUpdated {
		cli.Warning("No changes specified. Use --help to see available flags.")
		return nil
	}
	cli.Success(fmt.Sprintf("Epic %s updated successfully", epicKey))
	return nil
}

func applyEpicFieldUpdates(ctx context.Context, epicSvc epicMutationServicer, epicKey string, cmd *cobra.Command) (bool, error) {
	updates, changed, err := buildEpicUpdatesFromFlags(cmd)
	if err != nil {
		return false, err
	}
	if changed && hasEpicFieldUpdates(updates) {
		if _, err := epicSvc.UpdateEpic(ctx, epicKey, updates); err != nil {
			return false, handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeEpic, epicKey)
		}
	}
	return changed, nil
}

func buildEpicUpdatesFromFlags(cmd *cobra.Command) (services.EpicUpdates, bool, error) {
	changed := false
	updates := services.EpicUpdates{}
	if title, _ := cmd.Flags().GetString("title"); title != "" {
		updates.Title, changed = &title, true
	}
	if desc, _ := cmd.Flags().GetString("description"); desc != "" {
		updates.Description, changed = &desc, true
	}
	if priority, _ := cmd.Flags().GetString("priority"); priority != "" {
		validated, err := ParseEpicPriority(priority)
		if err != nil {
			return updates, false, silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
		}
		p := models.Priority(validated)
		updates.Priority, changed = &p, true
	}
	if bvStr, _ := cmd.Flags().GetString("business-value"); bvStr != "" {
		validated, err := ParseEpicPriority(bvStr)
		if err != nil {
			return updates, false, silentCLIError(1, fmt.Sprintf("Error: Invalid business-value: %v", err), err)
		}
		bv := models.Priority(validated)
		updates.BusinessValue, changed = &bv, true
	}
	if cmd.Flags().Changed("tag") {
		tags, _ := cmd.Flags().GetStringSlice("tag")
		updates.Tags, changed = tags, true
	}
	if cmd.Flags().Changed("size") {
		sizePtr, clearSize, sizeErr := parseSizeUpdateFlag(cmd)
		if sizeErr != nil {
			return updates, false, sizeErr
		}
		updates.Size, updates.ClearSize, changed = sizePtr, clearSize, true
	}
	return updates, changed, nil
}

func hasEpicFieldUpdates(u services.EpicUpdates) bool {
	return u.Title != nil || u.Description != nil || u.Status != nil ||
		u.Priority != nil || u.BusinessValue != nil || len(u.Tags) > 0 ||
		u.Size != nil || u.ClearSize
}

func applyEpicKeyRename(ctx context.Context, epicSvc epicMutationServicer, epicKey string, cmd *cobra.Command) (bool, error) {
	newKey, _ := cmd.Flags().GetString("key")
	if newKey == "" {
		return false, nil
	}
	if err := ValidateNoSpaces(newKey, "epic"); err != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: %v", err), err)
	}
	if newKey == epicKey {
		return false, nil
	}
	if existing, _ := epicSvc.GetEpic(ctx, newKey); existing != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: Epic with key '%s' already exists", newKey), fmt.Errorf("epic %s already exists", newKey))
	}
	if err := epicSvc.RenameKey(ctx, epicKey, newKey); err != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: Failed to update epic key: %v", err), err)
	}
	return true, nil
}

func applyEpicFilePathUpdate(ctx context.Context, epicSvc epicMutationServicer, epicKey string, cmd *cobra.Command) (bool, error) {
	customFile := pickCustomFileFlag(cmd)
	if customFile == "" {
		return false, nil
	}
	if _, err := epicSvc.UpdateEpic(ctx, epicKey, services.EpicUpdates{FilePath: &customFile}); err != nil {
		return false, silentCLIError(1, fmt.Sprintf("Error: Failed to update epic file path: %v", err), err)
	}
	return true, nil
}
