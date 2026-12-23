package services

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type featureTaskCompleter interface {
	CompleteTasks(ctx context.Context, featureID int64, targetTaskStatus models.TaskStatus, skipStatuses []models.TaskStatus) error
}

type featureTaskCompleterTx interface {
	CompleteTasksWithTx(ctx context.Context, tx *sql.Tx, featureID int64, targetTaskStatus models.TaskStatus, skipStatuses []models.TaskStatus) error
}

// UpdateFeatureKey renames a feature key. Returns an error if the new key is already in use.
func (s *FeatureService) UpdateFeatureKey(ctx context.Context, oldKey string, newKey string) error {
	// Check if new key already exists
	existing, err := s.repo.GetByKey(ctx, newKey)
	if err == nil && existing != nil {
		return fmt.Errorf("feature with key '%s' already exists", newKey)
	}
	if err := s.repo.UpdateKey(ctx, oldKey, newKey); err != nil {
		return fmt.Errorf("failed to update feature key from %s to %s: %w", oldKey, newKey, err)
	}
	if s.searchIndexer == nil {
		return nil
	}
	feature, err := s.repo.GetByKey(ctx, newKey)
	if err != nil {
		return fmt.Errorf("failed to get renamed feature %s for indexing: %w", newKey, err)
	}
	if feature == nil {
		return fmt.Errorf("renamed feature not found: %s", newKey)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, feature.ID); err != nil {
		return err
	}
	return nil
}

// SetFeatureStatusOverride sets or clears the manual status override flag for a feature.
func (s *FeatureService) SetFeatureStatusOverride(ctx context.Context, featureKey string, override bool) error {
	feature, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil {
		return fmt.Errorf("feature %s does not exist: %w", featureKey, err)
	}
	if err := s.repo.SetStatusOverride(ctx, feature.ID, override); err != nil {
		return fmt.Errorf("failed to set status override for feature %s: %w", featureKey, err)
	}
	return nil
}

// UpdateFeatureStatusIfNotOverridden updates the feature status only if the status_override flag is false.
// Returns true if the status was updated, false if skipped due to override.
func (s *FeatureService) UpdateFeatureStatusIfNotOverridden(ctx context.Context, featureKey string, newStatus models.FeatureStatus) (bool, error) {
	feature, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil {
		return false, fmt.Errorf("feature %s does not exist: %w", featureKey, err)
	}
	var updated bool
	if s.aggregateCoordinator != nil {
		updated, err = s.updateFeatureStatusWithAggregates(ctx, feature, newStatus)
	} else {
		updated, err = s.repo.UpdateStatusIfNotOverridden(ctx, feature.ID, newStatus)
	}
	if err != nil {
		return false, err
	}
	if !updated {
		return false, nil
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, feature.ID); err != nil {
		return false, err
	}
	return true, nil
}

func (s *FeatureService) updateFeatureStatusWithAggregates(ctx context.Context, feature *models.Feature, newStatus models.FeatureStatus) (bool, error) {
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return false, fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to begin conditional feature status transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	updated, err := txRepo.UpdateStatusIfNotOverriddenWithTx(ctx, tx, feature.ID, newStatus)
	if err != nil {
		return false, err
	}
	if updated {
		triggerKind := "status_update"
		featureWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelFeature)
		if featureWf.IsTerminalStatus(string(feature.Status)) && !featureWf.IsTerminalStatus(string(newStatus)) {
			triggerKind = "regression"
		}
		if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, feature.EpicID, cascadeTrigger{
			triggerKey: feature.Key, triggerKind: triggerKind, triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: feature.EpicID,
		}); err != nil {
			return false, fmt.Errorf("failed to maintain feature aggregates: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit conditional feature status: %w", err)
	}
	return updated, nil
}

// CascadeFeatureStatusToTasks sets all tasks in a feature to the given status.
func (s *FeatureService) CascadeFeatureStatusToTasks(ctx context.Context, featureKey string, targetTaskStatus models.TaskStatus) error {
	feature, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil {
		return fmt.Errorf("feature %s does not exist: %w", featureKey, err)
	}
	if s.aggregateCoordinator != nil {
		txRepo, ok := s.repo.(featureAggregateTxRepository)
		if !ok {
			return fmt.Errorf("feature repository does not support aggregate transactions")
		}
		tx, err := txRepo.BeginTx(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin feature cascade transaction: %w", err)
		}
		defer rollbackAfterAggregateMutation(tx)
		if err := txRepo.CascadeStatusToTasksWithTx(ctx, tx, feature.ID, targetTaskStatus); err != nil {
			return fmt.Errorf("failed to cascade status to tasks for feature %s: %w", featureKey, err)
		}
		if err := s.aggregateCoordinator.RefreshFeatureAndEpic(ctx, tx, feature.ID, cascadeTrigger{
			triggerKey: feature.Key, triggerKind: "task_cascade", triggerType: models.EntityTypeFeature, startLeg: cascadeLegFeature, featureID: feature.ID,
		}); err != nil {
			return fmt.Errorf("failed to maintain feature aggregates: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit feature cascade: %w", err)
		}
	} else if err := s.repo.CascadeStatusToTasks(ctx, feature.ID, targetTaskStatus); err != nil {
		return fmt.Errorf("failed to cascade status to tasks for feature %s: %w", featureKey, err)
	}
	return nil
}

// ResolveFeaturePath resolves the file path for a feature relative to projectRoot.
// If the feature has an explicit FilePath stored, uses that.
// Otherwise constructs the default path from epic key and feature key.
// Returns an empty string if the path cannot be determined.
func (s *FeatureService) ResolveFeaturePath(ctx context.Context, featureKey string, projectRoot string) string {
	feature, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil || feature == nil {
		return ""
	}
	if feature.FilePath != nil && *feature.FilePath != "" {
		return *feature.FilePath
	}
	// Construct default relative path using feature key
	// Feature key format: E07-F01, path: docs/plan/E07/E07-F01/feature.md
	parts := strings.SplitN(featureKey, "-", 2)
	if len(parts) == 2 {
		return fmt.Sprintf("docs/plan/%s/%s/feature.md", parts[0], featureKey)
	}
	return fmt.Sprintf("docs/plan/%s/feature.md", featureKey)
}

// UpdateFeatureFilePath updates the stored file path for a feature.
func (s *FeatureService) UpdateFeatureFilePath(ctx context.Context, featureKey string, filePath *string) error {
	if err := s.repo.UpdateFilePath(ctx, featureKey, filePath); err != nil {
		return fmt.Errorf("failed to update file path for feature %s: %w", featureKey, err)
	}
	return nil
}

// ListTasksForFeature returns all tasks belonging to a feature by feature ID.
// Returns an empty slice if the task repository is not available.
func (s *FeatureService) ListTasksForFeature(ctx context.Context, featureID int64) ([]*models.Task, error) {
	if s.taskRepo == nil {
		return []*models.Task{}, nil
	}
	tasks, err := s.taskRepo.ListByFeature(ctx, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks for feature ID %d: %w", featureID, err)
	}
	return tasks, nil
}

// ListRelatedDocuments returns all documents linked to a feature.
// Returns an empty slice if the document repository is not available.
func (s *FeatureService) ListRelatedDocuments(ctx context.Context, featureID int64) ([]*models.Document, error) {
	if s.docRepo == nil {
		return []*models.Document{}, nil
	}
	docs, err := s.docRepo.ListForFeature(ctx, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to list related documents for feature ID %d: %w", featureID, err)
	}
	return docs, nil
}

// ListRelatedDocumentsByKey returns all documents linked to a feature identified by key.
// Delegates to the shared EntityDocumentService if available, otherwise falls back to
// ListRelatedDocuments. Returns an empty slice if no document repository is configured.
func (s *FeatureService) ListRelatedDocumentsByKey(ctx context.Context, featureKey string) ([]*models.Document, error) {
	if s.docSvc != nil {
		return s.docSvc.ListDocumentsByKey(ctx, featureKey)
	}
	// Fallback for when only read-only docRepo is set (no writable doc repo)
	feature, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, fmt.Errorf("feature not found: %w", err)
	}
	return s.ListRelatedDocuments(ctx, feature.ID)
}

// CompleteFeature marks all tasks in a feature as completed and sets the feature status to completed.
// If force is false and there are incomplete tasks, returns an error with details.
// If force is true, all incomplete tasks are force-completed before marking the feature done.
//
// Returns a FeatureCompleteResult with details about what was completed.
func (s *FeatureService) CompleteFeature(ctx context.Context, featureKey string, force bool) (*FeatureCompleteResult, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.CompleteFeature",
		trace.WithAttributes(attribute.String("feature.key", featureKey)))
	defer span.End()
	feature, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, fmt.Errorf("feature %s does not exist: %w", featureKey, err)
	}
	if s.aggregateCoordinator != nil && s.taskRepo != nil {
		if repo, ok := s.repo.(featureCompletionSnapshotRepository); ok {
			return s.completeFeatureAtomically(ctx, feature, force, repo)
		}
	}
	return s.completeFeatureNonAtomic(ctx, featureKey, feature, force)
}

func (s *FeatureService) completeFeatureNonAtomic(ctx context.Context, featureKey string, feature *models.Feature, force bool) (*FeatureCompleteResult, error) {
	tasks, err := s.featureCompletionTasks(ctx, feature)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks for feature %s: %w", featureKey, err)
	}
	if len(tasks) == 0 {
		return s.completeEmptyFeature(ctx, featureKey, feature, force)
	}
	targets, err := resolveTaskCompletionTargets(s.entitySvc.GetWorkflowService())
	if err != nil {
		return nil, err
	}
	statusBreakdown, err := s.repo.GetTaskStatusBreakdown(ctx, feature.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get task status breakdown for feature %s: %w", featureKey, err)
	}
	result := featureCompletionResult(featureKey, tasks, statusBreakdown, force, targets)
	if result.RequiresForce {
		return result, nil
	}
	if err := s.completeFeatureTasks(ctx, featureKey, feature, result.AffectedTasks, targets); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *FeatureService) featureCompletionTasks(ctx context.Context, feature *models.Feature) ([]*models.Task, error) {
	if s.taskRepo == nil {
		return nil, nil
	}
	return s.taskRepo.ListByFeature(ctx, feature.ID)
}

func partitionCompletionTasks(tasks []*models.Task, targets completionTargets) (incompleteKeys []string, satisfiedCount int) {
	for _, task := range tasks {
		if targets.isTaskSatisfiedForComplete(task.Status) {
			satisfiedCount++
			continue
		}
		incompleteKeys = append(incompleteKeys, task.Key)
	}
	return incompleteKeys, satisfiedCount
}

func featureCompletionResult(featureKey string, tasks []*models.Task, breakdown map[models.TaskStatus]int, force bool, targets completionTargets) *FeatureCompleteResult {
	counts := make(map[string]int, len(breakdown))
	for key, value := range breakdown {
		counts[string(key)] = value
	}
	incompleteKeys, satisfiedCount := partitionCompletionTasks(tasks, targets)
	if len(incompleteKeys) > 0 && !force {
		return &FeatureCompleteResult{FeatureKey: featureKey, TotalCount: len(tasks), CompletedCount: satisfiedCount, AffectedTasks: incompleteKeys, StatusBreakdown: counts, RequiresForce: true}
	}
	affected := make([]string, 0)
	for _, task := range tasks {
		if !targets.isTaskCompleted(task.Status) {
			affected = append(affected, task.Key)
		}
	}
	return &FeatureCompleteResult{FeatureKey: featureKey, TotalCount: len(tasks), CompletedCount: len(tasks), AffectedTasks: affected, StatusBreakdown: counts, RequiresForce: false}
}

func (s *FeatureService) completeEmptyFeature(ctx context.Context, featureKey string, feature *models.Feature, force bool) (*FeatureCompleteResult, error) {
	if err := s.requireFeatureCompletionRoute(feature, force); err != nil {
		return nil, err
	}
	featureStatus, err := resolveFeatureCompletionTarget(s.entitySvc.GetWorkflowService())
	if err != nil {
		return nil, err
	}
	if s.aggregateCoordinator != nil {
		if err := s.completeEmptyFeatureWithAggregates(ctx, featureKey, feature, featureStatus); err != nil {
			return nil, err
		}
	} else {
		feature.Status = featureStatus
		if err := s.repo.Update(ctx, feature); err != nil {
			return nil, fmt.Errorf("failed to complete feature %s: %w", featureKey, err)
		}
	}
	return &FeatureCompleteResult{FeatureKey: featureKey, TotalCount: 0, CompletedCount: 0, AffectedTasks: []string{}, StatusBreakdown: map[string]int{}}, nil
}

func (s *FeatureService) completeEmptyFeatureWithAggregates(ctx context.Context, featureKey string, feature *models.Feature, featureStatus models.FeatureStatus) error {
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin feature completion transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	if err := txRepo.UpdateStatusTx(ctx, tx, feature.ID, string(featureStatus), nil, nil); err != nil {
		return fmt.Errorf("failed to complete feature %s: %w", featureKey, err)
	}
	if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, feature.EpicID, cascadeTrigger{triggerKey: feature.Key, triggerKind: "completion", triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: feature.EpicID}); err != nil {
		return fmt.Errorf("failed to maintain feature aggregates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit feature completion: %w", err)
	}
	return nil
}

func (s *FeatureService) completeFeatureTasks(ctx context.Context, featureKey string, feature *models.Feature, affectedKeys []string, targets completionTargets) error {
	if s.aggregateCoordinator != nil {
		return s.completeFeatureTasksWithAggregates(ctx, featureKey, feature, affectedKeys, targets)
	}
	if len(affectedKeys) > 0 {
		var err error
		if completer, ok := s.repo.(featureTaskCompleter); ok {
			err = completer.CompleteTasks(ctx, feature.ID, targets.taskStatus, targets.completedTaskStatuses)
		} else {
			err = s.repo.CascadeStatusToTasks(ctx, feature.ID, targets.taskStatus)
		}
		if err != nil {
			return fmt.Errorf("failed to complete tasks for feature %s: %w", featureKey, err)
		}
	}
	if err := s.RecalculateAndSetProgress(ctx, feature.ID); err != nil {
		return fmt.Errorf("failed to update feature progress: %w", err)
	}
	return nil
}

func (s *FeatureService) completeFeatureTasksWithAggregates(ctx context.Context, featureKey string, feature *models.Feature, affectedKeys []string, targets completionTargets) error {
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin feature completion transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	if len(affectedKeys) > 0 {
		if err := completeFeatureTasksInTx(ctx, tx, s.repo, txRepo, feature.ID, targets); err != nil {
			return fmt.Errorf("failed to complete tasks for feature %s: %w", featureKey, err)
		}
	}
	if err := s.aggregateCoordinator.RefreshFeatureAndEpic(ctx, tx, feature.ID, cascadeTrigger{triggerKey: feature.Key, triggerKind: "completion", triggerType: models.EntityTypeFeature, startLeg: cascadeLegFeature, featureID: feature.ID}); err != nil {
		return fmt.Errorf("failed to maintain feature aggregates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit feature completion: %w", err)
	}
	return nil
}

func completeFeatureTasksInTx(ctx context.Context, tx *sql.Tx, repo FeatureRepository, txRepo featureAggregateTxRepository, featureID int64, targets completionTargets) error {
	if completer, ok := repo.(featureTaskCompleterTx); ok {
		return completer.CompleteTasksWithTx(ctx, tx, featureID, targets.taskStatus, targets.completedTaskStatuses)
	}
	return txRepo.CascadeStatusToTasksWithTx(ctx, tx, featureID, targets.taskStatus)
}
