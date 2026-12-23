package services

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ResolveEpicAction looks up the orchestrator action for an epic's current status.
// Returns nil if no action is defined for the status.
// Uses EpicPlaceholdersWithRelated to include related documents.
// This is a public method for use by CLI commands.
func (s *DisplayService) ResolveEpicAction(ctx context.Context, epic *models.Epic) *config.PopulatedAction {
	if s.epicWorkflow == nil || s.epicWorkflow.StatusMetadata == nil {
		return nil
	}

	status := string(epic.Status)
	meta, exists := s.epicWorkflow.StatusMetadata[status]
	if !exists || meta.OrchestratorAction == nil {
		return nil
	}

	// Fetch enrichment data (optional, graceful degradation)
	var enrichment *config.TemplateEnrichmentData
	if s.deps.TemplateEnrichmentRepo != nil {
		data, err := s.deps.TemplateEnrichmentRepo.GetEpicEnrichment(ctx, epic.ID)
		if err != nil {
			slog.Warn("Failed to fetch enrichment data for epic", "epic", epic.Key, "error", err)
		} else {
			enrichment = data
		}
	}

	// Use EpicPlaceholdersWithRelated to populate placeholders with related docs
	// Note: We don't have an epic relationship repository yet, so pass nil
	placeholders := config.EpicPlaceholdersWithRelated(epic, s.deps.DocumentRepo, nil, ctx, enrichment)
	if s.deps.HistoryRepo != nil {
		dir := s.deps.ProjectRoot
		if dir == "" {
			dir = "."
		}
		var epicWf *workflow.Service
		if s.workflowSvc != nil {
			epicWf = s.workflowSvc.ForLevel(workflow.LevelEpic)
		}
		(&epicBaseCommit{history: s.deps.HistoryRepo, git: execGit, dir: dir, epicWf: epicWf}).applyPlaceholder(ctx, epic, placeholders)
	}

	// Display context (shark get): entity is already in this status, so show RESUME CONTEXT preamble.
	placeholders["is_resume"] = "true"

	return meta.OrchestratorAction.ToPopulatedAction(placeholders)
}

// populateEpicAggregationInfo fills in aggregation-mode fields for an epic.
// This delegates to existing repository methods to maintain backward compatibility.
func (s *DisplayService) populateEpicAggregationInfo(ctx context.Context, info *EpicDisplayInfo) error {
	epicID := info.Epic.ID

	info.StatusSource = "calculated"
	info.Progress = s.calculateEpicAggregationProgress(ctx, epicID)

	featureItems, err := s.buildEpicFeatureItems(ctx, epicID)
	if err != nil {
		return err
	}
	info.Features = featureItems
	info.FeatureRollup = s.safeRollup(s.deps.EpicRepo.GetFeatureStatusRollup, ctx, epicID)
	info.TaskRollup = s.safeRollup(s.deps.EpicRepo.GetTaskStatusRollup, ctx, epicID)
	info.BlockedTasks = s.fetchEpicBlockedTasks(ctx, info.Epic.Key, info.TaskRollup)
	info.ApprovalBacklog = s.countEpicApprovalBacklog(info.TaskRollup)
	info.RelatedDocs = s.fetchEpicRelatedDocs(ctx, epicID)
	return nil
}

func (s *DisplayService) calculateEpicAggregationProgress(ctx context.Context, epicID int64) float64 {
	progressData, err := s.deps.EpicRepo.GetFeatureProgressDataByEpic(ctx, epicID)
	if err != nil || len(progressData) == 0 {
		return 0.0
	}
	var totalProgress float64
	featureWorkflow := s.workflowSvc.ForLevel(workflow.LevelFeature)
	for _, d := range progressData {
		if featureWorkflow.IsTerminalStatus(d.Status) {
			totalProgress += 100.0
		} else {
			totalProgress += d.ProgressPct
		}
	}
	return totalProgress / float64(len(progressData))
}

func (s *DisplayService) safeRollup(fn func(context.Context, int64) (map[string]int, error), ctx context.Context, epicID int64) map[string]int {
	if rollup, err := fn(ctx, epicID); err == nil && rollup != nil {
		return rollup
	}
	return make(map[string]int)
}

func (s *DisplayService) fetchEpicBlockedTasks(ctx context.Context, epicKey string, taskRollup map[string]int) []*models.Task {
	blockedStatuses := s.workflowSvc.ForLevel(workflow.LevelTask).GetStatusesByPhase("blocked")
	blockCount := 0
	for _, blockedStatus := range blockedStatuses {
		blockCount += taskRollup[blockedStatus]
	}
	if blockCount > 0 {
		if blockedTasks, err := s.deps.TaskRepo.ListBlockedTasksByEpic(ctx, epicKey, blockedStatuses); err == nil && blockedTasks != nil {
			return blockedTasks
		}
	}
	return make([]*models.Task, 0)
}

func (s *DisplayService) countEpicApprovalBacklog(taskRollup map[string]int) int {
	taskWorkflow := s.workflowSvc.ForLevel(workflow.LevelTask)
	backlog := 0
	for status, count := range taskRollup {
		meta := taskWorkflow.GetStatusMetadata(status)
		if meta.Phase == "review" || meta.Phase == "approval" {
			backlog += count
		}
	}
	return backlog
}

// populateFeaturePlanningInfo fills in planning-mode fields for a feature.
// It also fetches tasks so they are visible even in planning mode.
func (s *DisplayService) populateFeaturePlanningInfo(ctx context.Context, info *FeatureDisplayInfo) error {
	status := string(info.Feature.Status)
	meta, found := s.featureWorkflow.GetStatusMetadata(status)

	info.StatusSource = "workflow"

	if found {
		info.Phase = meta.Phase
		info.PhaseDescription = meta.Description
	}

	info.WorkflowPosition = s.BuildWorkflowPosition(status, s.featureWorkflow)

	// Always fetch tasks so they're visible even in planning mode
	tasks, err := s.deps.TaskRepo.ListByFeature(ctx, info.Feature.ID)
	if err != nil {
		return fmt.Errorf("failed to list tasks: %w", err)
	}
	info.Tasks = tasks
	info.Notes = s.fetchEntityNotes(ctx, models.EntityTypeFeature, info.Feature.ID)
	info.ContextData = parseOptionalContextData(info.Feature.ContextData)
	info.RelatedDocs = s.fetchFeatureRelatedDocs(ctx, info.Feature.ID)

	return nil
}

func (s *DisplayService) fetchFeatureRelatedDocs(ctx context.Context, featureID int64) []*models.Document {
	if docs, err := s.deps.DocumentRepo.ListForFeature(ctx, featureID); err == nil && docs != nil {
		return docs
	}
	return make([]*models.Document, 0)
}

// ResolveFeatureAction looks up the orchestrator action for a feature's current status.
// Returns nil if no action is defined for the status.
// Uses FeaturePlaceholdersWithRelated to include related documents.
// This is a public method for use by CLI commands.
func (s *DisplayService) ResolveFeatureAction(ctx context.Context, feature *models.Feature) *config.PopulatedAction {
	if s.featureWorkflow == nil || s.featureWorkflow.StatusMetadata == nil {
		return nil
	}

	status := string(feature.Status)
	meta, exists := s.featureWorkflow.StatusMetadata[status]
	if !exists || meta.OrchestratorAction == nil {
		return nil
	}

	// Fetch enrichment data (optional, graceful degradation)
	var enrichment *config.TemplateEnrichmentData
	if s.deps.TemplateEnrichmentRepo != nil {
		data, err := s.deps.TemplateEnrichmentRepo.GetFeatureEnrichment(ctx, feature.ID)
		if err != nil {
			slog.Warn("Failed to fetch enrichment data for feature", "feature", feature.Key, "error", err)
		} else {
			enrichment = data
		}
	}

	// Use FeaturePlaceholdersWithRelated to populate placeholders with related docs
	// Note: We don't have a feature relationship repository yet, so pass nil
	placeholders := config.FeaturePlaceholdersWithRelated(ctx, feature, s.deps.DocumentRepo, nil, enrichment)

	// Display context (shark get): entity is already in this status, so show RESUME CONTEXT preamble.
	placeholders["is_resume"] = "true"

	return meta.OrchestratorAction.ToPopulatedAction(placeholders)
}

// ResolveTaskAction looks up the orchestrator action for a task's current status.
// Returns nil if no action is defined for the status.
// Uses TaskPlaceholdersWithRelated to include related documents and tasks.
// This is a public method for use by CLI commands.
func (s *DisplayService) ResolveTaskAction(ctx context.Context, task *models.Task) *config.PopulatedAction {
	taskWorkflow := s.workflowSvc.ForLevel(workflow.LevelTask).GetWorkflow()
	if taskWorkflow == nil || taskWorkflow.StatusMetadata == nil {
		return nil
	}

	status := string(task.Status)
	meta, exists := taskWorkflow.StatusMetadata[status]
	if !exists || meta.OrchestratorAction == nil {
		return nil
	}

	// Fetch enrichment data (optional, graceful degradation)
	var taskEnrichment *config.TemplateEnrichmentData
	if s.deps.TemplateEnrichmentRepo != nil {
		data, err := s.deps.TemplateEnrichmentRepo.GetTaskEnrichment(ctx, task.ID)
		if err != nil {
			slog.Warn("Failed to fetch enrichment data for task", "task", task.Key, "error", err)
		} else {
			taskEnrichment = data
		}
	}

	// Use TaskPlaceholdersWithRelated to populate placeholders with related docs and tasks
	placeholders := config.TaskPlaceholdersWithRelated(ctx, task, s.deps.DocumentRepo, s.deps.TaskRelRepo, taskEnrichment)

	// Display context (shark get): entity is already in this status, so show RESUME CONTEXT preamble.
	placeholders["is_resume"] = "true"

	return meta.OrchestratorAction.ToPopulatedAction(placeholders)
}

// populateFeatureAggregationInfo fills in aggregation-mode fields for a feature.
func (s *DisplayService) populateFeatureAggregationInfo(ctx context.Context, info *FeatureDisplayInfo) error {
	featureID := info.Feature.ID

	info.StatusSource = "calculated"

	// Get tasks
	tasks, err := s.deps.TaskRepo.ListByFeature(ctx, featureID)
	if err != nil {
		return fmt.Errorf("failed to list tasks: %w", err)
	}
	info.Tasks = tasks

	// Status breakdown
	statusCounts, err := s.deps.FeatureRepo.GetTaskStatusBreakdown(ctx, featureID)
	if err == nil {
		info.StatusBreakdown = make([]StatusCountItem, 0)
		for status, count := range statusCounts {
			if count > 0 {
				info.StatusBreakdown = append(info.StatusBreakdown, StatusCountItem{
					Status: string(status),
					Count:  count,
				})
			}
		}
	}

	// Related documents
	relatedDocs, err := s.deps.DocumentRepo.ListForFeature(ctx, featureID)
	if err == nil {
		info.RelatedDocs = relatedDocs
	}
	if info.RelatedDocs == nil {
		info.RelatedDocs = make([]*models.Document, 0)
	}

	return nil
}
