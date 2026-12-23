package commands

// feature_helpers.go contains presentation/rendering helpers for feature commands.
// These are display-only functions that live in the command layer (not the service layer).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/status"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
)

// renderFeatureActionItems renders the action items section.
func renderFeatureActionItems(actionItems *status.ActionItems) {
	if actionItems == nil {
		return
	}
	hasActionItems := len(actionItems.AwaitingApproval) > 0 || len(actionItems.Blocked) > 0 || len(actionItems.InProgress) > 0
	if !hasActionItems {
		return
	}

	pterm.DefaultSection.Println("Action Items")

	// Awaiting approval
	if len(actionItems.AwaitingApproval) > 0 {
		fmt.Println()
		pterm.DefaultBox.WithTitle("\u231B Awaiting Approval").Println(fmt.Sprintf("%d tasks", len(actionItems.AwaitingApproval)))
		for _, item := range actionItems.AwaitingApproval {
			ageStr := ""
			if item.AgeDays != nil {
				ageStr = fmt.Sprintf(" (%d days)", *item.AgeDays)
			}
			fmt.Printf("  - %s: %s%s\n", item.TaskKey, item.Title, ageStr)
		}
	}

	renderFeatureBlockedActionItems(actionItems)

	// In progress (summary only)
	if len(actionItems.InProgress) > 0 {
		fmt.Println()
		pterm.DefaultBox.WithTitle("In Progress").Println(fmt.Sprintf("%d tasks", len(actionItems.InProgress)))
	}
}

// outputFeatureListJSON renders the feature list as enhanced JSON with health and progress info.
func outputFeatureListJSON(featuresWithTaskCount []FeatureWithTaskCount, statusBreakdownBatch map[int64]map[models.TaskStatus]int, cfg *config.WorkflowConfig) error {
	if statusBreakdownBatch == nil {
		statusBreakdownBatch = make(map[int64]map[models.TaskStatus]int)
	}

	enhancedResults := make([]FeatureListItemJSON, 0, len(featuresWithTaskCount))
	for _, feature := range featuresWithTaskCount {
		statusBreakdown := statusBreakdownBatch[feature.ID]
		if statusBreakdown == nil {
			statusBreakdown = make(map[models.TaskStatus]int)
		}
		statusCounts := featureStatusCounts(statusBreakdown)

		health := calculateHealthIndicator(statusCounts, cfg)

		var progressInfo interface{}
		if cfg != nil {
			progress := status.CalculateProgress(statusCounts, cfg)
			progressInfo = map[string]interface{}{
				"weighted_pct": progress.WeightedPct, "completion_pct": progress.CompletionPct,
				"weighted_ratio": progress.WeightedRatio, "completion_ratio": progress.CompletionRatio,
				"total_tasks": progress.TotalTasks,
			}
		} else {
			progressInfo = map[string]interface{}{"pct": feature.ProgressPct}
		}

		notes := generateNotesColumn(statusCounts, cfg)

		enhancedResults = append(enhancedResults, FeatureListItemJSON{
			Key: feature.Key, Title: feature.Title, EpicID: feature.EpicID,
			Status: string(feature.Status), StatusOverride: feature.StatusOverride,
			Health: health, Progress: progressInfo, Notes: notes,
			TaskCount: feature.TaskCount,
		})
	}

	return cli.OutputJSON(map[string]interface{}{
		"results": enhancedResults,
		"count":   len(enhancedResults),
	})
}

// FeatureGetData bundles all enriched data needed to render a feature get response.
type FeatureGetData struct {
	Tasks           []*models.Task
	StatusBreakdown []workflow.StatusCount
	DirPath         string
	Filename        string
	RelatedDocs     []*models.Document
	WorkflowService *workflow.Service
	WorkflowCfg     *config.WorkflowConfig
	ProgressInfo    *status.ProgressInfo
	WorkSummary     *status.WorkSummary
	ActionItems     *status.ActionItems
	Notes           []*models.EntityNote
	ContextData     *models.ContextData
}

// buildFeatureGetData gathers all enriched data needed to display a feature.
// Uses a single SQL view query for all data (tasks, breakdown, docs, notes, context)
// instead of multiple round-trips, critical for Turso cloud latency.
func buildFeatureGetData(ctx context.Context, feature *models.Feature) (*FeatureGetData, error) {
	projectRoot, _ := cli.FindProjectRoot()

	featureSvc := cli.GetFeatureService()

	// Single query via feature_display_data SQL view
	displayData, err := featureSvc.GetFeatureDisplayData(ctx, feature, projectRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature display data: %w", err)
	}

	tasks := displayData.Tasks
	relatedDocs := displayData.RelatedDocs
	if relatedDocs == nil {
		relatedDocs = []*models.Document{}
	}

	// Load workflow config for status calculations
	configPath, _ := cli.GetConfigPath()
	var workflowCfg *config.WorkflowConfig
	if configPath != "" {
		workflowCfg, _ = config.LoadWorkflowConfig(configPath)
	}

	// Convert breakdown map to []workflow.StatusCount (enriched with color/phase)
	workflowService := workflow.NewService(projectRoot)
	taskWorkflowSvc := workflowService.ForLevel(workflow.LevelTask)
	statusBreakdown := workflow.NewStatusBreakdown(displayData.StatusBreakdown, taskWorkflowSvc).Counts

	progressInfo, workSummary, actionItems := featureProgressDetails(tasks, displayData.StatusBreakdown, workflowCfg, feature.ProgressPct)

	return &FeatureGetData{
		Tasks:           tasks,
		StatusBreakdown: statusBreakdown,
		DirPath:         displayData.DirPath,
		Filename:        displayData.Filename,
		RelatedDocs:     relatedDocs,
		WorkflowService: workflowService,
		WorkflowCfg:     workflowCfg,
		ProgressInfo:    progressInfo,
		WorkSummary:     workSummary,
		ActionItems:     actionItems,
		Notes:           displayData.Notes,
		ContextData:     displayData.ContextData,
	}, nil
}

type featureCommandServicer interface {
	ListFeatures(ctx context.Context, filters services.FeatureFilters) ([]*models.Feature, error)
	ListFeaturesByEpicKey(ctx context.Context, filters services.FeatureFilters) ([]*models.Feature, error)
	GetFeature(ctx context.Context, key string) (*models.Feature, error)
	GetFeatureWithTags(ctx context.Context, key string) (*models.Feature, []string, error)
	CreateFeature(ctx context.Context, input services.CreateFeatureInput) (*models.Feature, error)
	ListTasksForFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
	DeleteFeature(ctx context.Context, key string) error
	GetStatusBreakdownBatch(ctx context.Context, featureIDs []int64) (map[int64]map[models.TaskStatus]int, error)
	GetFeatureDisplayData(ctx context.Context, feature *models.Feature, projectRoot string) (*services.FeatureDisplayData, error)
	UpdateFeature(ctx context.Context, key string, updates services.FeatureUpdates) (*models.Feature, error)
	UpdateFeatureKey(ctx context.Context, oldKey, newKey string) error
	UpdateFeatureFilePath(ctx context.Context, key string, filePath *string) error
	ResolveFeaturePath(ctx context.Context, key, projectRoot string) string
}

var featureSvcOverride featureCommandServicer

func getFeatureCommandService() featureCommandServicer {
	if featureSvcOverride != nil {
		return featureSvcOverride
	}
	return cli.GetFeatureService()
}

func isTypedTagError(err error) bool {
	var unreg *services.UnregisteredTagError
	var req *services.TagRequiredError
	var unavail *services.TagFilterUnavailableError
	return errors.As(err, &unreg) || errors.As(err, &req) || errors.As(err, &unavail)
}

// fetchFeaturesWithTaskCount fetches features with progress and task count enrichment.
// tagFilter is nil when no --tag flags were supplied; non-nil applies AND-intersection filtering.
//
// The returned status-breakdown batch is fetched once here and reused by callers
// (renderFeatureListTable, outputFeatureListJSON) that would otherwise re-issue the
// same batch query — each remote round trip has fixed latency, so folding the
// task-count derivation into this single breakdown fetch avoids an extra one.
func fetchFeaturesWithTaskCount(ctx context.Context, epicFilter, statusFilter string, showAll bool, tagFilter []string) ([]FeatureWithTaskCount, map[int64]map[models.TaskStatus]int, error) {
	featureSvc := getFeatureCommandService()

	var features []*models.Feature
	var err error
	if epicFilter != "" {
		features, err = featureSvc.ListFeaturesByEpicKey(ctx, services.FeatureFilters{EpicKey: epicFilter, Status: statusFilter, Tags: tagFilter})
		if err != nil {
			if isTypedTagError(err) {
				return nil, nil, err
			}
			return nil, nil, classifyCommandError(err, "epic", epicFilter)
		}
	} else {
		features, err = featureSvc.ListFeatures(ctx, services.FeatureFilters{Status: statusFilter, Tags: tagFilter})
	}
	if err != nil {
		return nil, nil, err
	}

	if len(features) == 0 {
		return nil, nil, nil
	}

	// Batch-fetch task status breakdowns for all features in one query (avoids N+1).
	// Task counts are derived locally by summing per-status counts, so this single
	// query replaces what used to be two separate round trips (GetTaskCounts +
	// GetStatusBreakdownBatch, the latter previously re-fetched by the renderer).
	featureIDs := make([]int64, len(features))
	for i, f := range features {
		featureIDs[i] = f.ID
	}
	statusBreakdownBatch, err := featureSvc.GetStatusBreakdownBatch(ctx, featureIDs)
	if err != nil && cli.GlobalConfig.Verbose {
		slog.Warn("Failed to get status breakdown batch", "error", err)
	}
	if statusBreakdownBatch == nil {
		statusBreakdownBatch = make(map[int64]map[models.TaskStatus]int)
	}

	result := featuresWithTaskCounts(features, statusBreakdownBatch)

	return filterFeaturesByCompletedStatus(result, showAll, statusFilter), statusBreakdownBatch, nil
}

// parseCreateFeatureInput parses command args and flags into a CreateFeatureInput plus returns title and projectRoot.
func parseCreateFeatureInput(cmd *cobra.Command, args []string) (services.CreateFeatureInput, string, string, error) {
	featureTitle, err := parseFeatureCreateTitle(args)
	if err != nil {
		return services.CreateFeatureInput{}, "", "", err
	}

	projectRoot, err := cli.FindProjectRoot()
	if err != nil {
		return services.CreateFeatureInput{}, "", "", fmt.Errorf("failed to find project root: %w", err)
	}

	filePath, err := featureCreatePath(cmd, projectRoot)
	if err != nil {
		return services.CreateFeatureInput{}, "", "", err
	}

	sizePtr, err := parseFeatureCreateSize(cmd)
	if err != nil {
		return services.CreateFeatureInput{}, "", "", err
	}

	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return services.CreateFeatureInput{}, "", "", err
	}

	if err := validateFeatureCreateKey(); err != nil {
		return services.CreateFeatureInput{}, "", "", err
	}

	input := featureCreateInputFromFlags(cmd, featureTitle, filePath, sizePtr, body)
	return input, featureTitle, projectRoot, nil
}

func renderFeatureBlockedActionItems(actionItems *status.ActionItems) {
	// Blocked
	if len(actionItems.Blocked) > 0 {
		fmt.Println()
		pterm.DefaultBox.WithTitle("\U0001F6AB Blocked").Println(fmt.Sprintf("%d tasks", len(actionItems.Blocked)))
		for _, item := range actionItems.Blocked {
			reasonStr := ""
			if item.BlockedReason != nil && *item.BlockedReason != "" {
				reasonStr = fmt.Sprintf(" - %s", *item.BlockedReason)
			}
			fmt.Printf("  - %s: %s%s\n", item.TaskKey, item.Title, reasonStr)
		}
	}

}

func featureProgressDetails(tasks []*models.Task, breakdown map[string]int, workflowCfg *config.WorkflowConfig, progress float64) (*status.ProgressInfo, *status.WorkSummary, *status.ActionItems) {
	var progressInfo *status.ProgressInfo
	var workSummary *status.WorkSummary
	var actionItems *status.ActionItems
	if workflowCfg != nil {
		progressInfo = status.CalculateProgress(breakdown, workflowCfg)
		workSummary = status.CalculateWorkRemaining(breakdown, workflowCfg)
		actionItems = status.GetActionItems(tasks, workflowCfg)
	} else {
		progressInfo = &status.ProgressInfo{
			WeightedPct: progress, CompletionPct: progress,
			TotalTasks: len(tasks),
		}
		workSummary = &status.WorkSummary{TotalTasks: len(tasks), NotStarted: len(tasks)}
		actionItems = &status.ActionItems{
			AwaitingApproval: []*status.TaskActionItem{},
			Blocked:          []*status.TaskActionItem{},
			InProgress:       []*status.TaskActionItem{},
		}
	}

	return progressInfo, workSummary, actionItems
}

func featuresWithTaskCounts(features []*models.Feature, statusBreakdownBatch map[int64]map[models.TaskStatus]int) []FeatureWithTaskCount {
	// Build result using stored progress_pct — no per-feature recalculation needed.
	// Progress is kept current via write-through updates on task status changes.
	result := make([]FeatureWithTaskCount, 0, len(features))
	for _, feature := range features {
		statusSource := "calculated"
		if feature.StatusOverride {
			statusSource = "manual"
		}
		taskCount := 0
		for _, count := range statusBreakdownBatch[feature.ID] {
			taskCount += count
		}
		result = append(result, FeatureWithTaskCount{
			Feature:      feature,
			TaskCount:    taskCount,
			StatusSource: statusSource,
		})
	}

	return result
}

func parseFeatureCreateTitle(args []string) (string, error) {
	var featureTitle string
	positionalEpic, positionalTitle, err := ParseFeatureCreateArgs(args)
	if err == nil && positionalEpic != nil && positionalTitle != nil {
		featureTitle = *positionalTitle
		if featureCreateEpic != "" && featureCreateEpic != *positionalEpic {
			cli.Warning(fmt.Sprintf("Epic key provided both positionally (%s) and via flag (%s). Using positional value.", *positionalEpic, featureCreateEpic))
		}
		featureCreateEpic = *positionalEpic
	} else if len(args) == 1 && featureCreateEpic != "" {
		featureTitle = args[0]
	} else {
		fmt.Println("\nValid syntaxes:")
		fmt.Println("  shark feature create E07 \"Feature Title\"           (recommended)")
		fmt.Println("  shark feature create --epic=E07 \"Feature Title\"     (legacy)")
		return "", fmt.Errorf("%v", err)
	}

	if !IsEpicKey(featureCreateEpic) {
		return "", fmt.Errorf("invalid epic key format. Must be E## (e.g., E01, E02)")
	}

	return featureTitle, nil
}

func parseFeatureCreateSize(cmd *cobra.Command) (*int, error) {
	value, _ := cmd.Flags().GetString("size")
	if value == "" {
		return nil, nil
	}
	n, err := models.ParseSize(value)
	if err != nil {
		return nil, fmt.Errorf("invalid --size value: %w", err)
	}
	return &n, nil
}

func validateFeatureCreateKey() error {
	if featureCreateKey == "" {
		return nil
	}
	return ValidateNoSpaces(featureCreateKey, "feature")
}

func featureCreatePath(cmd *cobra.Command, root string) (*string, error) {
	if getFileFlagValue(cmd) == "" {
		return nil, nil
	}
	_, path, err := resolveCustomFeatureFilePath(cmd, root, featureCreateForce)
	if err != nil {
		return nil, err
	}
	return &path, nil
}

func featureCreateInputFromFlags(cmd *cobra.Command, featureTitle string, filePath *string, sizePtr *int, body string) services.CreateFeatureInput {
	statusStr, _ := cmd.Flags().GetString("status")
	if statusStr == "" {
		statusStr = "draft"
	}

	var execOrder *int
	if featureCreateExecutionOrder > 0 {
		execOrder = &featureCreateExecutionOrder
	}

	desc := featureCreateDescription

	// E28-F04 REQ-F-012: read --tag via the flag accessor so repeated test
	// invocations see a fresh value each time.
	tags, _ := cmd.Flags().GetStringSlice("tag")

	input := services.CreateFeatureInput{
		EpicKey:        featureCreateEpic,
		Title:          featureTitle,
		Description:    &desc,
		Status:         statusStr,
		ExecutionOrder: execOrder,
		FilePath:       filePath,
		CustomKey:      featureCreateKey,
		Force:          featureCreateForce,
		Tags:           tags,
		Size:           sizePtr,
		Body:           body,
	}
	return input
}
