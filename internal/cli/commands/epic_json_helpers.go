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

	var workflowCfg *config.WorkflowConfig
	if configPath, _ := cli.GetConfigPath(); configPath != "" {
		if cfg, cfgErr := config.LoadWorkflowConfig(configPath); cfgErr == nil {
			workflowCfg = cfg
		}
	}

	var epicContext *models.ContextData
	if epic.ContextData != nil && *epic.ContextData != "" {
		epicContext = &models.ContextData{}
		_ = json.Unmarshal([]byte(*epic.ContextData), epicContext)
	}

	var dirPath, filename string
	if displayData.RelPath != "" {
		dirPath = filepath.Dir(displayData.RelPath) + "/"
		filename = filepath.Base(displayData.RelPath)
	}

	featuresWithDetails := make([]FeatureWithDetails, 0, len(displayData.Features))
	for _, feature := range displayData.Features {
		isPlanning := displaySvc.DetermineFeatureDisplayMode(feature) == services.DisplayModePlanning
		featurePhase := ""
		if isPlanning {
			featurePhase = displaySvc.GetFeaturePhase(string(feature.Status))
		}
		featuresWithDetails = append(featuresWithDetails, FeatureWithDetails{
			Feature:    feature,
			TaskCount:  displayData.FeatureTaskCounts[feature.ID],
			IsPlanning: isPlanning,
			Phase:      featurePhase,
		})
	}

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
