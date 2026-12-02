package services

import (
	"context"
	"fmt"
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

	if err := s.validateCreateInput(ctx, input); err != nil {
		return nil, false, recordSpanError(span, err)
	}

	// Set default priority if not provided
	priority := input.Priority
	if priority == 0 {
		priority = 5 // Default priority
	}

	// Delegate to creatorSvc when available - it handles proper key generation,
	// file creation, and all task creation orchestration.
	if s.creatorSvc != nil {
		task, linked, err := s.createViaCreator(ctx, input, priority)
		if err != nil {
			return nil, false, recordSpanError(span, err)
		}
		return task, linked, nil
	}
	if s.aggregateCoordinator != nil {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: transactional creator is required when aggregate maintenance is enabled"))
	}

	// Fallback path (no creatorSvc): generate key via repository prefix search.
	// It keeps the service functional when creatorSvc is nil (e.g., unit tests).
	task, err := s.createViaRepository(ctx, input, priority)
	if err != nil {
		return nil, false, recordSpanError(span, err)
	}
	return task, false, nil
}

// validateCreateInput checks required and optional fields and the tag and size
// requirements for task creation.
func (s *TaskService) validateCreateInput(ctx context.Context, input CreateTaskInput) error {
	if input.EpicKey == "" {
		return fmt.Errorf("failed to create task: epic key is required")
	}
	if input.FeatureKey == "" {
		return fmt.Errorf("failed to create task: feature key is required")
	}
	if input.Title == "" {
		return fmt.Errorf("failed to create task: title is required")
	}
	if input.Priority > 10 {
		return fmt.Errorf("failed to create task: priority must be between 1 and 10")
	}
	if err := enforceTagsRequired(ctx, s.tagSvc, models.EntityTypeTask, input.Tags); err != nil {
		return err
	}
	return enforceSizeRequired(s.sizeCfg, models.EntityTypeTask, input.Size)
}

// createViaCreator delegates creation to the task creator and finishes the
// post-persistence steps.
func (s *TaskService) createViaCreator(ctx context.Context, input CreateTaskInput, priority int) (*models.Task, bool, error) {
	// DependsOn []string -> string (join with comma for creator)
	creatorInput := taskcreation.CreateTaskInput{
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
	}

	result, err := s.creatorSvc.CreateTask(ctx, creatorInput)
	if err != nil {
		return nil, false, fmt.Errorf("failed to create task: %w", err)
	}
	if err := s.finishTaskCreate(ctx, input, result.Task); err != nil {
		return nil, false, err
	}
	return result.Task, result.FileWasLinked, nil
}

// finishTaskCreate attaches tags, indexes the task and reopens the parent
// feature when no aggregate coordinator owns that maintenance.
func (s *TaskService) finishTaskCreate(ctx context.Context, input CreateTaskInput, task *models.Task) error {
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeTask, task.ID, input.Tags); err != nil {
		return err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, task.ID); err != nil {
		return err
	}
	if s.aggregateCoordinator == nil {
		s.maybeReopenParentFeature(ctx, input.FeatureKey, task.Key)
	}
	return nil
}

// createViaRepository creates a task directly through the repository, building
// the key from the existing keys under the feature prefix.
func (s *TaskService) createViaRepository(ctx context.Context, input CreateTaskInput, priority int) (*models.Task, error) {
	keyPrefix := taskKeyPrefix(input.EpicKey, input.FeatureKey)
	existing, err := s.repo.ListByKeyPrefix(ctx, keyPrefix)
	if err != nil {
		return nil, fmt.Errorf("failed to create task: could not query existing keys: %w", err)
	}
	taskKey := nextFreeTaskKey(keyPrefix, existing)

	agentType := input.AgentType
	task := &models.Task{BaseEntity: models.BaseEntity{Key: taskKey,
		Title: input.Title,
		Size:  input.Size}, Status: models.TaskStatus(s.entitySvc.GetWorkflowService().GetDefaultStatus()),
		Priority:       priority,
		AgentType:      &agentType,
		ExecutionOrder: nil,
	}
	if err := task.Validate(); err != nil {
		return nil, fmt.Errorf("failed to create task: validation error: %w", err)
	}
	if err := s.repo.Create(ctx, task); err != nil {
		return nil, fmt.Errorf("failed to create task: %w", err)
	}
	if err := s.finishTaskCreate(ctx, input, task); err != nil {
		return nil, err
	}
	return task, nil
}

// taskKeyPrefix builds "T-<EPIC>-<FEATURE>-", stripping an epic prefix already
// present in the feature key.
func taskKeyPrefix(epicKey, featureKey string) string {
	epicKey = strings.ToUpper(epicKey)
	featureKey = strings.ToUpper(featureKey)
	if strings.Contains(featureKey, "-") {
		parts := strings.SplitN(featureKey, "-", 2)
		featureKey = parts[len(parts)-1]
	}
	return fmt.Sprintf("T-%s-%s-", epicKey, featureKey)
}

// nextFreeTaskKey returns the first sequence key under prefix not already taken
// (handles gaps from deletions).
func nextFreeTaskKey(prefix string, existing []*models.Task) string {
	taken := make(map[string]bool, len(existing))
	for _, t := range existing {
		taken[strings.ToUpper(t.Key)] = true
	}
	for seq := len(existing) + 1; ; seq++ {
		key := fmt.Sprintf("%s%03d", prefix, seq)
		if !taken[strings.ToUpper(key)] {
			return key
		}
	}
}
