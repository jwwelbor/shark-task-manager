package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func buildEpicsWithProgress(ctx context.Context, epics []*models.Epic) []EpicWithProgress {
	epicSvc := cli.GetEpicService()
	result := make([]EpicWithProgress, 0, len(epics))
	for _, epic := range epics {
		progress, err := epicSvc.CalculateProgress(ctx, epic.ID)
		if err != nil {
			if cli.GlobalConfig.Verbose {
				slog.Warn("Failed to calculate progress for epic", "epic", epic.Key, "error", err)
			}
			progress = 0.0
		}
		result = append(result, EpicWithProgress{Epic: epic, ProgressPct: progress})
	}
	return result
}

func buildEpicGetData(ctx context.Context, epic *models.Epic) (*EpicGetData, error) {
	epicSvc := cli.GetEpicService()
	displaySvc := cli.GetDisplayService()
	projectRoot, _ := cli.FindProjectRoot()

	displayData, err := epicSvc.GetEpicDisplayData(ctx, epic, projectRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to get epic display data: %w", err)
	}

	workflowCfg := loadEpicWorkflowConfig()
	epicContext := decodeEpicContextData(epic.ContextData)
	dirPath, filename := splitDisplayRelPath(displayData.RelPath)
	featuresWithDetails := buildFeaturesWithDetails(displaySvc, displayData.Features, displayData.FeatureTaskCounts)

	return &EpicGetData{
		ResolvedPath:         displayData.RelPath,
		DirPath:              dirPath,
		Filename:             filename,
		EpicProgress:         displayData.Progress,
		FeaturesWithDetails:  featuresWithDetails,
		RelatedDocs:          displayData.RelatedDocs,
		FeatureRollup:        displayData.FeatureRollup,
		TaskRollup:           displayData.TaskStatusRollup,
		BlockedTasks:         displayData.BlockedTasks,
		ApprovalBacklogCount: displayData.TaskStatusRollup[string(models.TaskStatus("ready_for_review"))],
		EpicNotes:            displayData.Notes,
		EpicContext:          epicContext,
		WorkflowCfg:          workflowCfg,
	}, nil
}

func loadEpicWorkflowConfig() *config.WorkflowConfig {
	configPath, _ := cli.GetConfigPath()
	if configPath == "" {
		return nil
	}
	cfg, err := config.LoadWorkflowConfig(configPath)
	if err != nil {
		return nil
	}
	return cfg
}

func decodeEpicContextData(raw *string) *models.ContextData {
	if raw == nil || *raw == "" {
		return nil
	}
	epicContext := &models.ContextData{}
	_ = json.Unmarshal([]byte(*raw), epicContext)
	return epicContext
}

func splitDisplayRelPath(relPath string) (string, string) {
	if relPath == "" {
		return "", ""
	}
	return filepath.Dir(relPath) + "/", filepath.Base(relPath)
}

func buildFeaturesWithDetails(displaySvc *services.DisplayService, features []*models.Feature, counts map[int64]int) []FeatureWithDetails {
	result := make([]FeatureWithDetails, 0, len(features))
	for _, feature := range features {
		isPlanning := displaySvc.DetermineFeatureDisplayMode(feature) == services.DisplayModePlanning
		featurePhase := ""
		if isPlanning {
			featurePhase = displaySvc.GetFeaturePhase(string(feature.Status))
		}
		result = append(result, FeatureWithDetails{
			Feature:    feature,
			TaskCount:  counts[feature.ID],
			IsPlanning: isPlanning,
			Phase:      featurePhase,
		})
	}
	return result
}

func buildEpicGetJSON(epic *models.Epic, data *EpicGetData, orchestratorAction interface{}) map[string]interface{} {
	impediments := make([]map[string]interface{}, 0, len(data.BlockedTasks))
	for _, task := range data.BlockedTasks {
		blockReason := ""
		if task.BlockedReason != nil {
			blockReason = *task.BlockedReason
		}
		var blockedSince interface{}
		if task.BlockedAt.Valid {
			blockedSince = task.BlockedAt.Time
		}
		impediments = append(impediments, map[string]interface{}{
			"task_key": task.Key, "title": task.Title,
			"blocked_since": blockedSince, "reason": blockReason,
		})
	}

	epicJSON := map[string]interface{}{
		"id": epic.ID, "key": epic.Key, "title": epic.Title, "description": epic.Description,
		"status": epic.Status, "status_source": "calculated", "priority": epic.Priority,
		"business_value": epic.BusinessValue, "slug": epic.Slug, "progress_pct": data.EpicProgress,
		"path": data.DirPath, "filename": data.Filename, "file_path": epic.FilePath,
		"created_at": epic.CreatedAt, "updated_at": epic.UpdatedAt,
		"features": data.FeaturesWithDetails, "related_documents": data.RelatedDocs,
		"feature_status_rollup": data.FeatureRollup, "task_status_rollup": data.TaskRollup,
		"impediments": impediments, "approval_backlog_count": data.ApprovalBacklogCount,
		"notes": data.EpicNotes, "context_data": data.EpicContext,
		"orchestrator_action": orchestratorAction,
		"valid_transitions":   GetValidTransitions(string(epic.Status), data.WorkflowCfg),
	}
	ensureSizeFieldsAlwaysPresent(epicJSON, epic)
	return epicJSON
}
