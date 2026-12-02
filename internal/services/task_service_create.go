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

	// Validate required fields
	if input.EpicKey == "" {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: epic key is required"))
	}
	if input.FeatureKey == "" {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: feature key is required"))
	}
	if input.Title == "" {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: title is required"))
	}

	// Validate optional fields
	if input.Priority > 10 {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: priority must be between 1 and 10"))
	}

	if err := enforceTagsRequired(ctx, s.tagSvc, models.EntityTypeTask, input.Tags); err != nil {
		return nil, false, recordSpanError(span, err)
	}
	if err := enforceSizeRequired(s.sizeCfg, models.EntityTypeTask, input.Size); err != nil {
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
		// Map services.CreateTaskInput to taskcreation.CreateTaskInput
		// DependsOn []string -> string (join with comma for creator)
		dependsOnStr := strings.Join(input.DependsOn, ",")

		creatorInput := taskcreation.CreateTaskInput{
			EpicKey:        input.EpicKey,
			FeatureKey:     input.FeatureKey,
			Title:          input.Title,
			Description:    input.Description,
			AgentType:      input.AgentType,
			Priority:       priority,
			DependsOn:      dependsOnStr,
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
			return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: %w", err))
		}

		if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeTask, result.Task.ID, input.Tags); err != nil {
			return nil, false, recordSpanError(span, err)
		}
		if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, result.Task.ID); err != nil {
			return nil, false, recordSpanError(span, err)
		}

		if s.aggregateCoordinator == nil {
			s.maybeReopenParentFeature(ctx, input.FeatureKey, result.Task.Key)
		}
		return result.Task, result.FileWasLinked, nil
	}
	if s.aggregateCoordinator != nil {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: transactional creator is required when aggregate maintenance is enabled"))
	}

	// Fallback path (no creatorSvc): generate key via repository prefix search.
	// This path should rarely be hit in production since GetTaskService() always
	// wires a creatorSvc, but it keeps the service functional when creatorSvc is nil
	// (e.g., in unit tests that don't need file creation).

	// Build key prefix and find next available sequence number
	epicKey := strings.ToUpper(input.EpicKey)
	featureKey := strings.ToUpper(input.FeatureKey)
	// Normalise feature key: if it contains the epic prefix already, strip it
	if strings.Contains(featureKey, "-") {
		parts := strings.SplitN(featureKey, "-", 2)
		featureKey = parts[len(parts)-1]
	}
	keyPrefix := fmt.Sprintf("T-%s-%s-", epicKey, featureKey)

	// Find existing tasks with this prefix to determine next sequence number
	existing, err := s.repo.ListByKeyPrefix(ctx, keyPrefix)
	if err != nil {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: could not query existing keys: %w", err))
	}
	nextSeq := len(existing) + 1
	taskKey := fmt.Sprintf("%s%03d", keyPrefix, nextSeq)

	// Ensure generated key is not already taken (handles gaps from deletions)
	for {
		taken := false
		for _, t := range existing {
			if strings.EqualFold(t.Key, taskKey) {
				taken = true
				break
			}
		}
		if !taken {
			break
		}
		nextSeq++
		taskKey = fmt.Sprintf("%s%03d", keyPrefix, nextSeq)
	}

	// Create task model
	agentType := input.AgentType
	task := &models.Task{BaseEntity: models.BaseEntity{Key: taskKey,
		Title: input.Title,
		Size:  input.Size}, Status: models.TaskStatus(s.entitySvc.GetWorkflowService().GetDefaultStatus()),
		Priority:       priority,
		AgentType:      &agentType,
		ExecutionOrder: nil,
	}

	// Validate model
	if err := task.Validate(); err != nil {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: validation error: %w", err))
	}

	// Save to repository
	if err := s.repo.Create(ctx, task); err != nil {
		return nil, false, recordSpanError(span, fmt.Errorf("failed to create task: %w", err))
	}

	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeTask, task.ID, input.Tags); err != nil {
		return nil, false, recordSpanError(span, err)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, task.ID); err != nil {
		return nil, false, recordSpanError(span, err)
	}

	if s.aggregateCoordinator == nil {
		s.maybeReopenParentFeature(ctx, input.FeatureKey, task.Key)
	}
	return task, false, nil
}
