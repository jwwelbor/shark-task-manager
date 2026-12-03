package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// UpdateTask updates task fields (title, description, priority, etc).
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: task key to update
//   - updates: fields to update (only non-nil fields are updated)
//
// Returns:
//   - *models.Task: the updated task
//   - error: validation errors, not found errors, or repository errors
//
// Errors:
//   - NotFoundError: task not found
//   - ValidationError: invalid field values
//   - RepositoryError: database update failed
func (s *TaskService) UpdateTask(ctx context.Context, key string, updates TaskUpdates) (*models.Task, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.UpdateTask",
		trace.WithAttributes(attribute.String("task.key", key)),
	)
	defer span.End()

	task, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to update task %s: %w", key, err))
	}

	applyTaskUpdates(task, updates)

	if err := task.Validate(); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to update task %s: validation error: %w", key, err))
	}

	task, err = s.saveTaskUpdate(ctx, task, updates)
	if err != nil {
		if errors.Is(err, errClearerUnsupported) {
			return nil, recordSpanError(span, err)
		}
		return nil, recordSpanError(span, fmt.Errorf("failed to update task %s: %w", key, err))
	}

	// `--tag` on update is additive only; detach goes through `shark task tag rm`.
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeTask, task.ID, updates.Tags); err != nil {
		return nil, recordSpanError(span, err)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, task.ID); err != nil {
		return nil, recordSpanError(span, err)
	}

	return task, nil
}

var errClearerUnsupported = errors.New("task repository does not support clearing dependency relationships")

type taskMetadataUpdater interface {
	UpdateTaskMetadata(ctx context.Context, task *models.Task, skipResequence, clearDependencies bool) (*models.Task, error)
}

// applyTaskUpdates copies the non-nil update fields onto the task.
func applyTaskUpdates(task *models.Task, updates TaskUpdates) {
	if updates.Title != nil {
		task.Title = *updates.Title
	}
	if updates.Description != nil {
		task.Description = updates.Description
	}
	if updates.Priority != nil {
		task.Priority = *updates.Priority
	}
	if updates.AgentType != nil {
		task.AgentType = updates.AgentType
	}
	if updates.ExecutionOrder != nil {
		task.ExecutionOrder = updates.ExecutionOrder
	}
	if updates.FilePath != nil {
		task.FilePath = updates.FilePath
	}

	applyTaskSizeAndDependsOn(task, updates)
}

// applyTaskSizeAndDependsOn applies the three-branch (clear, set, leave) Size
// logic (E07-F42 AC-T1) and DependsOn logic (B048): ClearDependsOn takes
// precedence and nulls the JSON-encoded dependency column; DependsOn sets it to
// the new JSON-encoded list; otherwise it is left unchanged.
func applyTaskSizeAndDependsOn(task *models.Task, updates TaskUpdates) {
	if updates.ClearSize {
		task.Size = nil
	} else if updates.Size != nil {
		task.Size = updates.Size
	}
	if updates.ClearDependsOn {
		task.DependsOn = nil
	} else if updates.DependsOn != nil {
		task.DependsOn = updates.DependsOn
	}
}

// saveTaskUpdate persists the task. When --parallel was passed
// (SkipResequence=true), siblings keep their existing execution_order values
// instead of being renumbered.
func (s *TaskService) saveTaskUpdate(ctx context.Context, task *models.Task, updates TaskUpdates) (*models.Task, error) {
	if updater, ok := s.repo.(taskMetadataUpdater); ok {
		return updater.UpdateTaskMetadata(ctx, task, updates.SkipResequence, updates.ClearDependsOn)
	}
	// Retain the existing contract for embeddings of the public repository interface.
	if updates.ClearDependsOn {
		clearer, ok := s.repo.(taskDependencyClearer)
		if !ok {
			return nil, errClearerUnsupported
		}
		return task, clearer.UpdateClearingDependencies(ctx, task, updates.SkipResequence)
	}
	if updates.SkipResequence {
		return task, s.repo.UpdateNoResequence(ctx, task)
	}
	return task, s.repo.Update(ctx, task)
}

// DeleteTask deletes a task by key.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: task key to delete
//
// Returns:
//   - error: NotFoundError if task doesn't exist, or repository errors
//
// Errors:
//   - NotFoundError: task not found
//   - ConstraintError: task has dependent tasks that must be deleted first
//   - RepositoryError: database delete failed
func (s *TaskService) DeleteTask(ctx context.Context, key string) error {
	ctx, span := s.getTracer().Start(ctx, "TaskService.DeleteTask",
		trace.WithAttributes(attribute.String("task.key", key)),
	)
	defer span.End()

	// Get task
	task, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return recordSpanError(span, fmt.Errorf("failed to delete task %s: %w", key, err))
	}

	// Check for dependent tasks
	dependents, err := s.repo.GetTaskDependents(ctx, key)
	if err != nil {
		return recordSpanError(span, fmt.Errorf("failed to delete task %s: error checking dependents: %w", key, err))
	}
	if len(dependents) > 0 {
		return recordSpanError(span, fmt.Errorf("failed to delete task %s: task has dependent tasks that must be deleted first", key))
	}

	if err := s.deleteTaskPersist(ctx, task); err != nil {
		return recordSpanError(span, err)
	}
	if err := removeEntityFromIndexIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, task.ID); err != nil {
		return recordSpanError(span, err)
	}

	return nil
}

// deleteTaskPersist deletes the task and, when aggregate coordination is
// available, refreshes the parent cache before committing.
func (s *TaskService) deleteTaskPersist(ctx context.Context, task *models.Task) error {
	if s.aggregateCoordinator == nil {
		if err := s.repo.Delete(ctx, task.ID); err != nil {
			return fmt.Errorf("failed to delete task %s: %w", task.Key, err)
		}
		return nil
	}
	txRepo, ok := s.repo.(taskDeleteWithTx)
	if !ok {
		return fmt.Errorf("task repository does not support transactional delete")
	}
	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin task aggregate transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	if err := txRepo.DeleteWithTx(ctx, tx, task.ID); err != nil {
		return fmt.Errorf("failed to delete task %s: %w", task.Key, err)
	}
	if err := s.aggregateCoordinator.RefreshFeatureAndEpic(ctx, tx, task.FeatureID, cascadeTrigger{
		triggerKey: task.Key, triggerKind: "deletion", triggerType: models.EntityTypeTask, startLeg: cascadeLegFeature, featureID: task.FeatureID,
	}); err != nil {
		return fmt.Errorf("failed to maintain task aggregates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit task aggregate transaction: %w", err)
	}
	return nil
}
