package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// validateCreateEpicInput checks the title and the configured size/tag
// requirements before a new epic is created.
func (s *EpicService) validateCreateEpicInput(ctx context.Context, input CreateEpicInput) error {
	if strings.TrimSpace(input.Title) == "" {
		return fmt.Errorf("epic title cannot be empty")
	}
	if err := enforceSizeRequired(s.sizeCfg, models.EntityTypeEpic, input.Size); err != nil {
		return err
	}
	return enforceTagsRequired(ctx, s.tagSvc, models.EntityTypeEpic, input.Tags)
}

// resolveNewEpicKey returns the caller-supplied key (validated as unused) or
// the next auto-generated epic key.
func (s *EpicService) resolveNewEpicKey(ctx context.Context, customKey string) (string, error) {
	epicKey := resolveEpicCustomKey(customKey)
	if customKey != "" && epicKey == "" {
		return "", fmt.Errorf("%w: %q", ErrInvalidEpicCustomKey, customKey)
	}
	if epicKey == "" {
		// Auto-generate next epic key
		generated, err := s.nextEpicKey(ctx)
		if err != nil {
			return "", fmt.Errorf("failed to generate epic key: %w", err)
		}
		return generated, nil
	}
	// Validate key doesn't already exist
	existing, err := s.repo.GetByKey(ctx, epicKey)
	if err == nil && existing != nil {
		return "", keys.DuplicateKeyError("epic", epicKey, s.suggestNextEpicKey(ctx))
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("failed to check existing epic key %s: %w", epicKey, err)
	}
	return epicKey, nil
}

// resolveNewEpicFilePath returns the custom file path (checked for collisions)
// or the default docs/plan/{key}-{slug}/epic.md.
func (s *EpicService) resolveNewEpicFilePath(ctx context.Context, input CreateEpicInput, epicKey string) (*string, error) {
	if input.FilePath != nil {
		// Handle custom file path - check for collision
		if err := s.resolveEpicFilePath(ctx, input.FilePath, nil, input.Force); err != nil {
			return nil, err
		}
		return input.FilePath, nil
	}
	slug := utils.GenerateSlug(input.Title)
	defaultPath := fmt.Sprintf("docs/plan/%s-%s/epic.md", epicKey, slug)
	return &defaultPath, nil
}

// buildNewEpic assembles the epic to persist, applying the default status
// from the epic workflow and default priority (medium).
func buildNewEpic(input CreateEpicInput, epicKey string, filePath *string, wfSvc *workflow.Service) *models.Epic {
	statusStr := input.Status
	if statusStr == "" {
		statusStr = wfSvc.ForLevel(workflow.LevelEpic).GetInitialStatusString()
	}
	priorityStr := input.Priority
	if priorityStr == "" {
		priorityStr = "medium"
	}

	var businessValue *models.Priority
	if input.BusinessValue != nil {
		bv := models.Priority(*input.BusinessValue)
		businessValue = &bv
	}

	return &models.Epic{
		BaseEntity: models.BaseEntity{
			Key:         epicKey,
			Title:       strings.TrimSpace(input.Title),
			Description: input.Description,
			FilePath:    filePath,
			Size:        input.Size,
		},
		Status:        models.EpicStatus(statusStr),
		Priority:      models.Priority(priorityStr),
		BusinessValue: businessValue,
	}
}

// applyEpicUpdates applies the non-nil fields of updates to epic.
func applyEpicUpdates(epic *models.Epic, updates EpicUpdates) error {
	if updates.Title != nil {
		if strings.TrimSpace(*updates.Title) == "" {
			return fmt.Errorf("epic title cannot be empty")
		}
		epic.Title = strings.TrimSpace(*updates.Title)
	}
	if updates.Description != nil {
		epic.Description = updates.Description
	}
	if updates.Status != nil {
		epic.Status = *updates.Status
	}
	if updates.Priority != nil {
		epic.Priority = *updates.Priority
	}
	if updates.BusinessValue != nil {
		epic.BusinessValue = updates.BusinessValue
	}

	// Three-branch Size update logic (E07-F42 AC-T1).
	if updates.ClearSize {
		epic.Size = nil
	} else if updates.Size != nil {
		epic.Size = updates.Size
	}
	// else: leave epic.Size unchanged (no-op)
	return nil
}

// epicTaskStats aggregates the tasks of an epic's features for CompleteEpic.
type epicTaskStats struct {
	allTasks         []*models.Task
	totalBreakdown   map[models.TaskStatus]int
	featureBreakdown map[string]map[models.TaskStatus]int
	featureCounts    map[string]int
}

func (s *EpicService) collectEpicTaskStats(ctx context.Context, features []*models.Feature) (*epicTaskStats, error) {
	stats := &epicTaskStats{
		totalBreakdown:   make(map[models.TaskStatus]int),
		featureBreakdown: make(map[string]map[models.TaskStatus]int),
		featureCounts:    make(map[string]int),
	}
	for _, feature := range features {
		tasks, err := s.taskRepo.ListByFeature(ctx, feature.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to list tasks for feature %s: %w", feature.Key, err)
		}
		stats.allTasks = append(stats.allTasks, tasks...)
		stats.featureCounts[feature.Key] = len(tasks)

		statusBreakdown, err := s.featureRepo.GetTaskStatusBreakdown(ctx, feature.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get task status breakdown for feature %s: %w", feature.Key, err)
		}
		stats.featureBreakdown[feature.Key] = statusBreakdown
		for st, count := range statusBreakdown {
			stats.totalBreakdown[st] += count
		}
	}
	return stats, nil
}

func emptyEpicCompleteResult(epicKey string, featureCount int) *EpicCompleteResult {
	return &EpicCompleteResult{
		EpicKey:         epicKey,
		FeatureCount:    featureCount,
		TotalCount:      0,
		CompletedCount:  0,
		AffectedTasks:   []string{},
		StatusBreakdown: map[string]int{},
	}
}

func taskBreakdownToStrings(breakdown map[models.TaskStatus]int) map[string]int {
	out := make(map[string]int, len(breakdown)+1)
	for st, count := range breakdown {
		out[string(st)] = count
	}
	return out
}

func countEpicTaskCompletion(breakdown map[models.TaskStatus]int, targets completionTargets) (completedCount, allDoneCount int) {
	for status, count := range breakdown {
		if targets.isTaskCompleted(status) {
			completedCount += count
			allDoneCount += count
		} else if targets.isTaskReviewReady(status) {
			allDoneCount += count
		}
	}
	return completedCount, allDoneCount
}

func buildFeatureIncompleteDetails(breakdown map[models.TaskStatus]int, total int, targets completionTargets) (FeatureIncompleteDetails, bool) {
	_, satisfied := countEpicTaskCompletion(breakdown, targets)
	incomplete := total - satisfied
	if incomplete <= 0 {
		return FeatureIncompleteDetails{}, false
	}
	breakdownStr := make(map[string]int)
	for st, count := range breakdown {
		if !targets.isTaskSatisfiedForComplete(st) {
			breakdownStr[string(st)] = count
		}
	}
	return FeatureIncompleteDetails{
		TotalTasks:      total,
		CompletedTasks:  satisfied,
		IncompleteCount: incomplete,
		StatusBreakdown: breakdownStr,
	}, true
}

// incompleteEpicCompleteResult builds the RequiresForce result listing the
// incomplete tasks per feature.
func incompleteEpicCompleteResult(epic *models.Epic, features []*models.Feature, stats *epicTaskStats, completedCount int, targets completionTargets) *EpicCompleteResult {
	incompleteDetails := make(map[string]FeatureIncompleteDetails)
	for _, feature := range features {
		if detail, ok := buildFeatureIncompleteDetails(stats.featureBreakdown[feature.Key], stats.featureCounts[feature.Key], targets); ok {
			incompleteDetails[feature.Key] = detail
		}
	}

	return &EpicCompleteResult{
		EpicKey:           epic.Key,
		FeatureCount:      len(features),
		TotalCount:        len(stats.allTasks),
		CompletedCount:    completedCount,
		AffectedTasks:     []string{},
		StatusBreakdown:   taskBreakdownToStrings(stats.totalBreakdown),
		RequiresForce:     true,
		IncompleteDetails: incompleteDetails,
	}
}

type epicFeaturesAndTasksCompleter interface {
	CompleteFeaturesAndTasks(ctx context.Context, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus, skipTaskStatuses []models.TaskStatus) error
}

type epicFeaturesAndTasksCompleterTx interface {
	CompleteFeaturesAndTasksWithTx(ctx context.Context, tx *sql.Tx, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus, skipTaskStatuses []models.TaskStatus) error
}

// affectedEpicTasks returns the keys of tasks that are not yet completed and
// the completed count after they are force-completed.
func affectedEpicTasks(tasks []*models.Task, completedCount int, targets completionTargets) ([]string, int) {
	affected := []string{}
	newCompleted := completedCount
	for _, task := range tasks {
		if targets.isTaskCompleted(task.Status) {
			continue
		}
		newCompleted++
		affected = append(affected, task.Key)
	}
	return affected, newCompleted
}

// persistEpicCompletion completes the epic's child features/tasks and the epic
// itself, atomically when aggregate coordination is wired.
func (s *EpicService) persistEpicCompletion(ctx context.Context, epic *models.Epic, features []*models.Feature, epicKey string, hasAffectedTasks bool, targets completionTargets) error {
	if s.aggregateCoordinator != nil {
		return s.completeEpicWithAggregateTx(ctx, epic, features, targets)
	}
	if hasAffectedTasks || len(features) > 0 {
		var err error
		if completer, ok := s.repo.(epicFeaturesAndTasksCompleter); ok {
			err = completer.CompleteFeaturesAndTasks(ctx, epic.ID, targets.featureStatus, targets.taskStatus, targets.completedTaskStatuses)
		} else {
			err = s.repo.CascadeStatusToFeaturesAndTasks(ctx, epic.ID, targets.featureStatus, targets.taskStatus)
		}
		if err != nil {
			return fmt.Errorf("failed to complete child features and tasks for epic %s: %w", epicKey, err)
		}
	}

	// Mark epic as completed
	epic.Status = targets.epicStatus
	if err := s.repo.Update(ctx, epic); err != nil {
		return fmt.Errorf("failed to complete epic %s: %w", epicKey, err)
	}
	return nil
}

// loadEpicWithFeatures loads an epic by key together with its features.
func (s *EpicService) loadEpicWithFeatures(ctx context.Context, epicKey string) (*models.Epic, []*models.Feature, error) {
	epic, err := s.repo.GetByKey(ctx, strings.ToUpper(epicKey))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get epic %s: %w", epicKey, err)
	}
	if epic == nil {
		return nil, nil, fmt.Errorf("epic not found: %s", epicKey)
	}
	features, err := s.featureRepo.ListByEpic(ctx, epic.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list features for epic %s: %w", epicKey, err)
	}
	return epic, features, nil
}
