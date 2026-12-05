package services

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// CreateTask creates a new task with automatic key generation and file creation.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - input: task creation parameters including epic, feature, title, agent, priority, etc.
//
// Returns:
//   - *models.Task: the created task with generated key and ID
//   - bool: true when an existing file was linked (vs. a new placeholder created)
//   - error: validation errors, repository errors, or file creation errors
//
// Errors:
//   - ValidationError: if input validation fails (missing epic/feature, invalid priority)
//   - ConflictError: if task key already exists or file path is claimed
//   - RepositoryError: if database operation fails
func (s *TaskService) CreateTask(ctx context.Context, input CreateTaskInput) (*models.Task, bool, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.CreateTask",
		trace.WithAttributes(
			attribute.String("task.epic_key", input.EpicKey),
			attribute.String("task.feature_key", input.FeatureKey),
			attribute.String("task.title", input.Title),
		),
	)
	defer span.End()

	if err := s.validateTaskCreation(ctx, input); err != nil {
		return nil, false, recordSpanError(span, err)
	}
	priority := input.Priority
	if priority == 0 {
		priority = 5
	}

	task, linked, err := s.persistNewTask(ctx, input, priority)
	if err != nil {
		return nil, false, recordSpanError(span, err)
	}
	if err := s.attachTaskTagsAndIndex(ctx, task.ID, input.Tags); err != nil {
		return nil, false, recordSpanError(span, err)
	}
	if s.aggregateCoordinator == nil {
		s.maybeReopenParentFeature(ctx, input.FeatureKey, task.Key)
	}
	return task, linked, nil
}

func (s *TaskService) validateTaskCreation(ctx context.Context, input CreateTaskInput) error {
	switch {
	case input.EpicKey == "":
		return fmt.Errorf("failed to create task: epic key is required")
	case input.FeatureKey == "":
		return fmt.Errorf("failed to create task: feature key is required")
	case input.Title == "":
		return fmt.Errorf("failed to create task: title is required")
	case input.Priority > 10:
		return fmt.Errorf("failed to create task: priority must be between 1 and 10")
	}
	if err := enforceTagsRequired(ctx, s.tagSvc, models.EntityTypeTask, input.Tags); err != nil {
		return err
	}
	return enforceSizeRequired(s.sizeCfg, models.EntityTypeTask, input.Size)
}

func (s *TaskService) persistNewTask(ctx context.Context, input CreateTaskInput, priority int) (*models.Task, bool, error) {
	if s.creatorSvc != nil {
		result, err := s.creatorSvc.CreateTask(ctx, taskcreation.CreateTaskInput{
			EpicKey:        input.EpicKey,
			FeatureKey:     input.FeatureKey,
			Title:          input.Title,
			Description:    input.Description,
			AgentType:      input.AgentType,
			Priority:       priority,
			DependsOn:      strings.Join(input.DependsOn, ","),
			ExecutionOrder: input.ExecutionOrder,
			Filename:       input.FilePath,
			Force:          input.Force,
			Create:         input.CreateFile,
			Size:           input.Size,
			Body:           input.Body,
			CustomKey:      input.CustomKey,
		})
		if err != nil {
			return nil, false, fmt.Errorf("failed to create task: %w", err)
		}
		return result.Task, result.FileWasLinked, nil
	}
	if s.aggregateCoordinator != nil {
		return nil, false, fmt.Errorf("failed to create task: transactional creator is required when aggregate maintenance is enabled")
	}
	task, err := s.createTaskWithoutCreator(ctx, input, priority)
	return task, false, err
}

// A partially wired service can create a repository-only task without file orchestration.
func (s *TaskService) createTaskWithoutCreator(ctx context.Context, input CreateTaskInput, priority int) (*models.Task, error) {
	key, err := s.nextFallbackTaskKey(ctx, input)
	if err != nil {
		return nil, err
	}
	agentType := input.AgentType
	task := &models.Task{
		BaseEntity: models.BaseEntity{Key: key, Title: input.Title, Size: input.Size},
		Status:     models.TaskStatus(s.entitySvc.GetWorkflowService().GetDefaultStatus()),
		Priority:   priority,
		AgentType:  &agentType,
	}
	if err := task.Validate(); err != nil {
		return nil, fmt.Errorf("failed to create task: validation error: %w", err)
	}
	if err := s.repo.Create(ctx, task); err != nil {
		return nil, fmt.Errorf("failed to create task: %w", err)
	}
	return task, nil
}

func (s *TaskService) nextFallbackTaskKey(ctx context.Context, input CreateTaskInput) (string, error) {
	epicKey := strings.ToUpper(input.EpicKey)
	featureKey := strings.ToUpper(input.FeatureKey)
	if _, suffix, found := strings.Cut(featureKey, "-"); found {
		featureKey = suffix
	}
	prefix := fmt.Sprintf("T-%s-%s-", epicKey, featureKey)
	existing, err := s.repo.ListByKeyPrefix(ctx, prefix)
	if err != nil {
		return "", fmt.Errorf("failed to create task: could not query existing keys: %w", err)
	}
	for sequence := len(existing) + 1; ; sequence++ {
		key := fmt.Sprintf("%s%03d", prefix, sequence)
		if !slices.ContainsFunc(existing, func(task *models.Task) bool {
			return strings.EqualFold(task.Key, key)
		}) {
			return key, nil
		}
	}
}

func (s *TaskService) attachTaskTagsAndIndex(ctx context.Context, taskID int64, tags []string) error {
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeTask, taskID, tags); err != nil {
		return err
	}
	return indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, taskID)
}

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

	// Get existing task
	task, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to update task %s: %w", key, err))
	}

	applyTaskUpdates(task, updates)
	if err := task.Validate(); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to update task %s: validation error: %w", key, err))
	}
	task, err = s.persistTaskUpdates(ctx, key, task, updates)
	if err != nil {
		return nil, recordSpanError(span, err)
	}
	// Update tags add links. Detachment is a separate command.
	if err := s.attachTaskTagsAndIndex(ctx, task.ID, updates.Tags); err != nil {
		return nil, recordSpanError(span, err)
	}
	return task, nil
}

func applyTaskUpdates(task *models.Task, updates TaskUpdates) {
	applyTaskFieldUpdates(task, updates)
	applyTaskSizeAndDependencyUpdates(task, updates)
}

// applyTaskFieldUpdates applies the non-nil scalar updates.
func applyTaskFieldUpdates(task *models.Task, updates TaskUpdates) {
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
}

// applyTaskSizeAndDependencyUpdates applies the clear-or-set fields.
func applyTaskSizeAndDependencyUpdates(task *models.Task, updates TaskUpdates) {
	// Three-branch Size update logic (E07-F42 AC-T1).
	if updates.ClearSize {
		task.Size = nil
	} else if updates.Size != nil {
		task.Size = updates.Size
	}

	// Three-branch DependsOn update logic (B048): ClearDependsOn takes
	// precedence over DependsOn; otherwise leave unchanged.
	if updates.ClearDependsOn {
		task.DependsOn = nil
	} else if updates.DependsOn != nil {
		task.DependsOn = updates.DependsOn
	}
}

type taskMetadataUpdater interface {
	UpdateTaskMetadata(ctx context.Context, task *models.Task, skipResequence, clearDependencies bool) (*models.Task, error)
}

func (s *TaskService) persistTaskUpdates(ctx context.Context, key string, task *models.Task, updates TaskUpdates) (*models.Task, error) {
	if updater, ok := s.repo.(taskMetadataUpdater); ok {
		updated, err := updater.UpdateTaskMetadata(ctx, task, updates.SkipResequence, updates.ClearDependsOn)
		if err != nil {
			return nil, fmt.Errorf("failed to update task %s: %w", key, err)
		}
		return updated, nil
	}
	var err error
	switch {
	case updates.ClearDependsOn:
		clearer, ok := s.repo.(taskDependencyClearer)
		if !ok {
			return nil, fmt.Errorf("task repository does not support clearing dependency relationships")
		}
		err = clearer.UpdateClearingDependencies(ctx, task, updates.SkipResequence)
	case updates.SkipResequence:
		err = s.repo.UpdateNoResequence(ctx, task)
	default:
		err = s.repo.Update(ctx, task)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update task %s: %w", key, err)
	}
	return task, nil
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

	if err := s.deleteTaskAndRefreshAggregates(ctx, key, task); err != nil {
		return recordSpanError(span, err)
	}
	if err := removeEntityFromIndexIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, task.ID); err != nil {
		return recordSpanError(span, err)
	}
	return nil
}

func (s *TaskService) deleteTaskAndRefreshAggregates(ctx context.Context, key string, task *models.Task) error {
	if s.aggregateCoordinator == nil {
		if err := s.repo.Delete(ctx, task.ID); err != nil {
			return fmt.Errorf("failed to delete task %s: %w", key, err)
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
		return fmt.Errorf("failed to delete task %s: %w", key, err)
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
