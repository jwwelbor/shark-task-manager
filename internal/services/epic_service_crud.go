package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// GetRelatedDocuments returns the documents associated with an epic.
// Degrades gracefully if docRepo is nil (returns empty slice).
func (s *EpicService) GetRelatedDocuments(ctx context.Context, epicID int64) ([]*models.Document, error) {
	if s.docRepo == nil {
		return []*models.Document{}, nil
	}
	docs, err := s.docRepo.ListForEpic(ctx, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to get related documents for epic ID %d: %w", epicID, err)
	}
	if docs == nil {
		return []*models.Document{}, nil
	}
	return docs, nil
}

// ListRelatedDocumentsByKey returns the documents associated with an epic identified by key.
// Delegates to the shared EntityDocumentService if available, otherwise falls back to
// GetRelatedDocuments. Degrades gracefully if no document repository is configured.
func (s *EpicService) ListRelatedDocumentsByKey(ctx context.Context, epicKey string) ([]*models.Document, error) {
	if s.docSvc != nil {
		return s.docSvc.ListDocumentsByKey(ctx, epicKey)
	}
	// Fallback for when only read-only docRepo is set (no writable doc repo)
	epic, err := s.repo.GetByKey(ctx, epicKey)
	if err != nil {
		return nil, fmt.Errorf("epic not found: %w", err)
	}
	return s.GetRelatedDocuments(ctx, epic.ID)
}

// CreateEpic creates a new epic.
//
// The epic key is auto-generated unless input.CustomKey is provided.
// Status defaults to "draft" and priority defaults to "medium" if not specified.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - input: create parameters
//
// Returns the created epic.
func (s *EpicService) CreateEpic(ctx context.Context, input CreateEpicInput) (*models.Epic, error) {
	if err := s.validateCreateEpicInput(ctx, input); err != nil {
		return nil, err
	}

	epicKey, err := s.resolveNewEpicKey(ctx, input.CustomKey)
	if err != nil {
		return nil, err
	}

	filePath, err := s.resolveNewEpicFilePath(ctx, input, epicKey)
	if err != nil {
		return nil, err
	}

	epic := buildNewEpic(input, epicKey, filePath, s.entitySvc.GetWorkflowService())
	if err := epic.Validate(); err != nil {
		return nil, fmt.Errorf("epic validation failed: %w", err)
	}

	if err := s.repo.Create(ctx, epic); err != nil {
		return nil, fmt.Errorf("failed to create epic %s: %w", epicKey, err)
	}

	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeEpic, epic.ID, input.Tags); err != nil {
		return nil, err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeEpic, epic.ID); err != nil {
		return nil, err
	}

	return epic, nil
}

// resolveEpicCustomKey normalizes a caller-supplied epic key before it is
// checked for collisions or persisted.
func resolveEpicCustomKey(customKey string) string {
	return strings.ToUpper(strings.TrimSpace(customKey))
}

// UpdateEpic updates fields on an existing epic.
// Only non-nil fields in updates are applied.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: epic key (e.g., "E07")
//   - updates: fields to update
//
// Returns the updated epic.
func (s *EpicService) UpdateEpic(ctx context.Context, key string, updates EpicUpdates) (*models.Epic, error) {
	epic, err := s.repo.GetByKey(ctx, strings.ToUpper(key))
	if err != nil {
		return nil, fmt.Errorf("failed to get epic %s: %w", key, err)
	}
	if epic == nil {
		return nil, fmt.Errorf("epic not found: %s", key)
	}

	if err := applyEpicUpdates(epic, updates); err != nil {
		return nil, err
	}

	if err := epic.Validate(); err != nil {
		return nil, fmt.Errorf("epic validation failed: %w", err)
	}

	// file_path is included in the Update query — single atomic operation
	if updates.FilePath != nil {
		epic.FilePath = updates.FilePath
	}

	if err := s.repo.Update(ctx, epic); err != nil {
		return nil, fmt.Errorf("failed to update epic %s: %w", key, err)
	}

	// `--tag` on update is additive only; detach goes through `shark epic tag rm`.
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeEpic, epic.ID, updates.Tags); err != nil {
		return nil, err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeEpic, epic.ID); err != nil {
		return nil, err
	}

	return epic, nil
}

// DeleteEpic deletes an epic by key.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: epic key (e.g., "E07")
//
// Returns an error if the epic is not found or cannot be deleted.
func (s *EpicService) DeleteEpic(ctx context.Context, key string) error {
	epic, err := s.repo.GetByKey(ctx, strings.ToUpper(key))
	if err != nil {
		return fmt.Errorf("failed to get epic %s: %w", key, err)
	}
	if epic == nil {
		return fmt.Errorf("epic not found: %s", key)
	}

	if err := s.repo.Delete(ctx, epic.ID); err != nil {
		return fmt.Errorf("failed to delete epic %s: %w", key, err)
	}
	if err := removeEntityFromIndexIfConfigured(ctx, s.searchIndexer, models.EntityTypeEpic, epic.ID); err != nil {
		return err
	}

	return nil
}

// CompleteEpic completes all tasks and features in an epic.
//
// If force is false and there are incomplete tasks, returns an EpicCompleteResult
// with RequiresForce=true and IncompleteDetails populated so the caller can display
// a warning and prompt the user to retry with --force.
//
// If force is true, forces all non-completed tasks to "completed" status, marks all
// features as completed, and marks the epic as completed.
//
// The agentID parameter is used as the agent identifier for forced task completions.
// Pass an empty string to use the current user/system agent.
//
// When aggregate coordination is wired, child task/feature status changes,
// feature progress caches, and the final epic status commit atomically.
func (s *EpicService) CompleteEpic(ctx context.Context, epicKey string, force bool, agentID string) (*EpicCompleteResult, error) {
	ctx, span := s.getTracer().Start(ctx, "EpicService.CompleteEpic",
		trace.WithAttributes(attribute.String("epic.key", epicKey)),
	)
	defer span.End()

	epic, features, err := s.loadEpicWithFeatures(ctx, epicKey)
	if err != nil {
		return nil, err
	}
	if len(features) == 0 {
		// No features — nothing to do, return early result
		return emptyEpicCompleteResult(epic.Key, 0), nil
	}

	stats, err := s.collectEpicTaskStats(ctx, features)
	if err != nil {
		return nil, err
	}
	if len(stats.allTasks) == 0 {
		// Features exist but no tasks — still return result
		return emptyEpicCompleteResult(epic.Key, len(features)), nil
	}

	targets, err := resolveEpicCompletionTargets(s.entitySvc.GetWorkflowService())
	if err != nil {
		return nil, err
	}
	return s.executeEpicCompletion(ctx, epic, features, stats, epicKey, force, targets)
}

func (s *EpicService) executeEpicCompletion(ctx context.Context, epic *models.Epic, features []*models.Feature, stats *epicTaskStats, epicKey string, force bool, targets completionTargets) (*EpicCompleteResult, error) {
	completedCount, allDoneCount := countEpicTaskCompletion(stats.totalBreakdown, targets)
	hasIncomplete := allDoneCount < len(stats.allTasks)
	if hasIncomplete && !force {
		return incompleteEpicCompleteResult(epic, features, stats, completedCount, targets), nil
	}
	if err := s.requireEpicCompletionRoutes(epic, features, force); err != nil {
		return nil, err
	}
	affectedTaskKeys, newCompletedCount := affectedEpicTasks(stats.allTasks, completedCount, targets)
	if err := s.persistEpicCompletion(ctx, epic, features, epicKey, len(affectedTaskKeys) > 0, targets); err != nil {
		return nil, err
	}
	statusBreakdownMap := taskBreakdownToStrings(stats.totalBreakdown)
	statusBreakdownMap[string(targets.taskStatus)] = stats.totalBreakdown[targets.taskStatus] + len(affectedTaskKeys)
	return &EpicCompleteResult{
		EpicKey:         epic.Key,
		FeatureCount:    len(features),
		TotalCount:      len(stats.allTasks),
		CompletedCount:  newCompletedCount,
		AffectedTasks:   affectedTaskKeys,
		StatusBreakdown: statusBreakdownMap,
		ForceCompleted:  force && hasIncomplete,
	}, nil
}

func (s *EpicService) completeEpicWithAggregateTx(ctx context.Context, epic *models.Epic, features []*models.Feature, targets completionTargets) error {
	statusRepo, ok := s.repo.(epicStatusTxRepository)
	if !ok {
		return fmt.Errorf("epic repository does not support transactional status updates")
	}
	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin epic completion transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	var cascadeErr error
	if completer, ok := s.repo.(epicFeaturesAndTasksCompleterTx); ok {
		cascadeErr = completer.CompleteFeaturesAndTasksWithTx(ctx, tx, epic.ID, targets.featureStatus, targets.taskStatus, targets.completedTaskStatuses)
	} else {
		cascadeErr = s.repo.CascadeStatusToFeaturesAndTasksWithTx(ctx, tx, epic.ID, targets.featureStatus, targets.taskStatus)
	}
	if cascadeErr != nil {
		return fmt.Errorf("failed to complete child features and tasks for epic %s: %w", epic.Key, cascadeErr)
	}
	for _, feature := range features {
		if err := s.aggregateCoordinator.RefreshFeature(ctx, tx, feature.ID, cascadeTrigger{
			triggerKey: epic.Key, triggerKind: "completion", triggerType: models.EntityTypeEpic, startLeg: cascadeLegFeature, featureID: feature.ID, epicID: epic.ID,
		}); err != nil {
			return fmt.Errorf("failed to refresh feature %s after epic completion: %w", feature.Key, err)
		}
	}
	if err := statusRepo.UpdateStatusTx(ctx, tx, epic.ID, string(targets.epicStatus), nil, nil); err != nil {
		return fmt.Errorf("failed to complete epic %s: %w", epic.Key, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit epic completion: %w", err)
	}
	return nil
}

// GetFeatures returns all features belonging to an epic.
// This is used by CLI commands that need feature IDs for further processing
// (e.g., progress recalculation after completing an epic).
func (s *EpicService) GetFeatures(ctx context.Context, epicKey string) ([]*models.Feature, error) {
	epic, err := s.repo.GetByKey(ctx, strings.ToUpper(epicKey))
	if err != nil {
		return nil, fmt.Errorf("failed to get epic %s: %w", epicKey, err)
	}
	if epic == nil {
		return nil, fmt.Errorf("epic not found: %s", epicKey)
	}
	if s.featureRepo == nil {
		return nil, nil
	}
	return s.featureRepo.ListByEpic(ctx, epic.ID)
}

// RecalculateStatus recalculates and persists the derived status for an epic
// based on the statuses of its child features.
//
// Returns the previous and new status values. If the status did not change
// or if the epic is in planning mode, the result reflects that without error.
func (s *EpicService) RecalculateStatus(ctx context.Context, epicID int64) (*EpicRecalcResult, error) {
	epic, err := s.repo.GetByID(ctx, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to get epic for status recalculation: %w", err)
	}
	if epic == nil {
		return nil, fmt.Errorf("epic not found for ID %d", epicID)
	}

	featureCounts, err := s.repo.GetFeatureStatusBreakdown(ctx, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature status breakdown for epic %s: %w", epic.Key, err)
	}

	// Derive new status from feature breakdown and workflow metadata.
	newStatus := deriveEpicStatusFromFeatures(featureCounts, epic.Status, s.entitySvc.GetWorkflowService())
	previousStatus := string(epic.Status)

	result := &EpicRecalcResult{
		EpicKey:        epic.Key,
		PreviousStatus: previousStatus,
		NewStatus:      string(newStatus),
		WasChanged:     string(newStatus) != previousStatus,
	}

	if result.WasChanged {
		if err := s.repo.UpdateStatus(ctx, epicID, newStatus); err != nil {
			return nil, fmt.Errorf("failed to update epic %s status: %w", epic.Key, err)
		}
	}

	return result, nil
}

// CascadeStatusToFeaturesAndTasks cascades a status change from this epic to all
// child features and their tasks. This is used when force-completing an epic via
// the --status=completed --force flags.
func (s *EpicService) CascadeStatusToFeaturesAndTasks(ctx context.Context, epicID int64, featureStatus models.FeatureStatus, taskStatus models.TaskStatus) error {
	if err := s.repo.CascadeStatusToFeaturesAndTasks(ctx, epicID, featureStatus, taskStatus); err != nil {
		return fmt.Errorf("failed to cascade status to features and tasks for epic ID %d: %w", epicID, err)
	}
	return nil
}

// RenameKey updates the key of an existing epic.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - oldKey: current epic key (e.g., "E07")
//   - newKey: desired new epic key (e.g., "E08")
//
// Returns an error if the old key does not exist or if the update fails.
func (s *EpicService) RenameKey(ctx context.Context, oldKey, newKey string) error {
	if err := s.repo.UpdateKey(ctx, oldKey, newKey); err != nil {
		return fmt.Errorf("failed to rename epic key from %s to %s: %w", oldKey, newKey, err)
	}
	return nil
}

// ResolveEpicPath returns the relative file path for an epic's planning document.
// If the epic has an explicit FilePath set, that is returned.
// Otherwise, the default slug-based path is computed:
//
//	docs/plan/{EpicKey}-{slug}/epic.md
//
// The projectRoot parameter is the absolute path to the project root directory.
// It is used to compute the relative path from the absolute path.
func (s *EpicService) ResolveEpicPath(ctx context.Context, epicKey string, projectRoot string) (string, error) {
	epic, err := s.repo.GetByKey(ctx, strings.ToUpper(epicKey))
	if err != nil {
		return "", fmt.Errorf("failed to get epic %s: %w", epicKey, err)
	}
	if epic == nil {
		return "", fmt.Errorf("epic not found: %s", epicKey)
	}

	return resolveEpicPathFromLoaded(epic, projectRoot), nil
}

// nextEpicKey generates the next available epic key (E##) by inspecting existing epics.
func (s *EpicService) nextEpicKey(ctx context.Context) (string, error) {
	epics, err := s.repo.List(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("failed to list epics: %w", err)
	}

	maxNum := 0
	for _, e := range epics {
		var num int
		if _, err := fmt.Sscanf(e.Key, "E%d", &num); err == nil {
			if num > maxNum {
				maxNum = num
			}
		}
	}
	return fmt.Sprintf("E%02d", maxNum+1), nil
}

// suggestNextEpicKey returns the next available epic key for use in duplicate-key
// error messages, or the empty string if it could not be computed. Best-effort: a
// failure here must not mask the original duplicate-key error (B063).
func (s *EpicService) suggestNextEpicKey(ctx context.Context) string {
	next, err := s.nextEpicKey(ctx)
	if err != nil {
		return ""
	}
	return next
}

// resolveEpicFilePath checks for file path collisions and handles force reassignment.
// currentEpicKey is the key of the epic being updated (nil for new epics).
func (s *EpicService) resolveEpicFilePath(ctx context.Context, filePath *string, currentEpicKey *string, force bool) error {
	if filePath == nil {
		return nil
	}

	fp := *filePath

	// Check if another epic claims this file
	existingEpic, err := s.repo.GetByFilePath(ctx, fp)
	if err != nil {
		return fmt.Errorf("failed to check epic file path collision: %w", err)
	}

	if existingEpic != nil {
		// If it's the same epic being updated, no collision
		if currentEpicKey != nil && existingEpic.Key == *currentEpicKey {
			return nil
		}
		if !force {
			return fmt.Errorf("file '%s' is already claimed by epic %s ('%s'). Use force to reassign",
				fp, existingEpic.Key, existingEpic.Title)
		}
		// Force: release the file from the existing epic
		if err := s.repo.UpdateFilePath(ctx, existingEpic.Key, nil); err != nil {
			return fmt.Errorf("failed to release file path from epic %s: %w", existingEpic.Key, err)
		}
	}

	return nil
}
