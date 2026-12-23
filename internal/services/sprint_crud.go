package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// CreateSprint creates a new sprint with validation.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - input: CreateSprintInput with name, goal, and dates
//
// Returns:
//   - *models.Sprint: the created sprint with ID populated
//   - error: validation errors or repository errors
//
// Validation:
//   - Name must be non-empty after trimming whitespace
//   - StartDate must be before EndDate
func (s *SprintService) CreateSprint(ctx context.Context, input CreateSprintInput) (*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.CreateSprint",
		trace.WithAttributes(
			attribute.String("sprint.name", input.Name),
		),
	)
	defer span.End()

	// Validate name is non-empty
	if strings.TrimSpace(input.Name) == "" {
		return nil, recordSpanError(span, fmt.Errorf("sprint name cannot be empty"))
	}

	// Validate date ordering
	if !input.EndDate.After(input.StartDate) {
		return nil, recordSpanError(span, fmt.Errorf("sprint end_date must be after start_date"))
	}

	// Generate key
	key, err := s.repo.GetNextKey(ctx)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to generate sprint key: %w", err))
	}

	// Generate slug from name
	slug := utils.GenerateSlug(input.Name)
	filePath := filepath.Join("docs", "plan", "sprints", key+".md")

	// Get default status from workflow
	initialStatus := s.workflowSvc.NormalizeStatus(s.workflowSvc.GetInitialStatusString())

	// Create sprint model
	newSprint := &models.Sprint{
		Key:       key,
		Name:      input.Name,
		Goal:      input.Goal,
		StartDate: input.StartDate,
		EndDate:   input.EndDate,
		Status:    models.SprintStatus(initialStatus),
		Slug:      slug,
		FilePath:  filePath,
	}

	// Validate model
	if err := newSprint.Validate(); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("sprint validation failed: %w", err))
	}

	// Create in repository
	if err := s.repo.Create(ctx, newSprint); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to create sprint: %w", err))
	}

	s.applyDefaultSprintCapacity(ctx, newSprint.ID)

	slog.Info("sprint created", "key", newSprint.Key, "name", newSprint.Name, "status", newSprint.Status)
	return newSprint, nil
}

// GetSprint retrieves a sprint by key.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: sprint key (e.g., "S001")
//
// Returns:
//   - *models.Sprint: the sprint, or error if not found
//   - error: NotFoundError or repository errors
func (s *SprintService) GetSprint(ctx context.Context, key string) (*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.GetSprint",
		trace.WithAttributes(attribute.String("sprint.key", key)),
	)
	defer span.End()

	sprint, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		var notFound *models.NotFoundError
		if errors.Is(err, repository.ErrNotFound) || errors.As(err, &notFound) {
			return nil, recordSpanError(span, &models.NotFoundError{Entity: fmt.Sprintf("sprint %s", key)})
		}
		return nil, recordSpanError(span, fmt.Errorf("failed to get sprint %s: %w", key, err))
	}
	slog.Debug("sprint retrieved", "key", key, "found", true)
	return sprint, nil
}

// ListSprints retrieves sprints, optionally filtered by status.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: SprintListFilters with optional status filter
//
// Returns:
//   - []*models.Sprint: list of sprints (empty slice if none found)
//   - error: repository errors
func (s *SprintService) ListSprints(ctx context.Context, filters *SprintListFilters) ([]*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.ListSprints")
	defer span.End()

	var sprints []*models.Sprint
	var err error
	if filters != nil && filters.Status != "" {
		sprints, err = s.listSprintsByExactStatuses(
			ctx,
			workflowStatusVocabulary(s.workflowSvc, []string{filters.Status}),
		)
	} else {
		sprints, err = s.repo.List(ctx, nil)
	}
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to list sprints: %w", err))
	}

	// Return empty slice instead of nil for consistency
	if sprints == nil {
		return []*models.Sprint{}, nil
	}

	slog.Info("sprint list", "status", func() string {
		if filters == nil {
			return ""
		}
		return filters.Status
	}(), "count", len(sprints))
	return sprints, nil
}

func (s *SprintService) listSprintsByExactStatuses(ctx context.Context, statuses []string) ([]*models.Sprint, error) {
	var result []*models.Sprint
	seenSprintIDs := make(map[int64]bool)
	for _, status := range statuses {
		statusValue := models.SprintStatus(status)
		statusSprints, err := s.repo.List(ctx, &sprint.SprintListFilters{Status: &statusValue})
		if err != nil {
			return nil, err
		}
		for _, candidate := range statusSprints {
			if !seenSprintIDs[candidate.ID] {
				seenSprintIDs[candidate.ID] = true
				result = append(result, candidate)
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result, nil
}

func (s *SprintService) listSprintsByWorkflowStatuses(ctx context.Context, statuses []string) ([]*models.Sprint, error) {
	return s.listSprintsByExactStatuses(ctx, workflowStatusVocabulary(s.workflowSvc, statuses))
}

// UpdateSprint updates an existing sprint.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: sprint key
//   - updates: UpdateSprintInput with optional fields
//
// Returns:
//   - *models.Sprint: the updated sprint
//   - error: validation errors or repository errors
//
// Validation:
//   - Name (if provided) must be non-empty
//   - EndDate (if provided) must be after StartDate
func (s *SprintService) UpdateSprint(ctx context.Context, key string, updates UpdateSprintInput) (*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.UpdateSprint",
		trace.WithAttributes(attribute.String("sprint.key", key)),
	)
	defer span.End()

	// Get current sprint
	current, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to update sprint %s: %w", key, err))
	}

	// Apply updates
	if updates.Name != nil {
		name := strings.TrimSpace(*updates.Name)
		if name == "" {
			return nil, recordSpanError(span, fmt.Errorf("sprint name cannot be empty"))
		}
		current.Name = name
		current.Slug = utils.GenerateSlug(name)
	}

	if updates.Goal != nil {
		current.Goal = *updates.Goal
	}

	if updates.EndDate != nil {
		// Validate date ordering
		if !updates.EndDate.After(current.StartDate) {
			return nil, recordSpanError(span, fmt.Errorf("sprint end_date must be after start_date"))
		}
		current.EndDate = *updates.EndDate
	}

	// Validate updated model
	if err := current.Validate(); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("sprint validation failed: %w", err))
	}

	// Update in repository
	if err := s.repo.Update(ctx, current); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to update sprint %s: %w", key, err))
	}

	slog.Info("sprint updated", "key", key)
	return current, nil
}

// DeleteSprint deletes a sprint by key.
// Sprints can only be deleted when in "planning" status.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: sprint key
//
// Returns:
//   - error: validation errors or repository errors
//
// Validation:
//   - Sprint status must be "planning"
func (s *SprintService) DeleteSprint(ctx context.Context, key string) error {
	ctx, span := s.getTracer().Start(ctx, "SprintService.DeleteSprint",
		trace.WithAttributes(attribute.String("sprint.key", key)),
	)
	defer span.End()

	sprint, err := s.GetSprint(ctx, key)
	if err != nil {
		return recordSpanError(span, fmt.Errorf("failed to delete sprint %s: %w", key, err))
	}

	// Only allow deletion of sprints in the initial (planning) status.
	initialStatus := s.workflowSvc.GetInitialStatusString()
	if !workflowStatusMatchesAny(s.workflowSvc, string(sprint.Status), []string{initialStatus}) {
		return recordSpanError(span, fmt.Errorf("cannot delete sprint %s in status %s: only sprints in %s status can be deleted", key, sprint.Status, initialStatus))
	}

	if err := s.repo.Delete(ctx, sprint.ID); err != nil {
		return recordSpanError(span, fmt.Errorf("failed to delete sprint %s: %w", key, err))
	}

	slog.Info("sprint deleted", "key", key, "status_was", sprint.Status)
	return nil
}

// StartSprint transitions a sprint to active status.
// Enforces single-active-sprint constraint: only one sprint can be active at a time.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: sprint key
//
// Returns:
//   - *models.Sprint: the updated sprint with new status
//   - error: validation errors or repository errors
//
// Validation:
//   - Current sprint status must allow transition to "active"
//   - No other sprint can be in "active" status
func (s *SprintService) StartSprint(ctx context.Context, key string) (*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.StartSprint",
		trace.WithAttributes(attribute.String("sprint.key", key)),
	)
	defer span.End()

	// Get sprint
	sprint, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to start sprint %s: %w", key, err))
	}

	// Validate workflow transition. Use the designated execution-phase status
	// so custom workflows with renamed statuses work without code changes.
	activeStatus, err := s.executionPhaseStatus()
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("cannot start sprint %s: %w", key, err))
	}
	// The default sprint workflow routes planning directly to its execution
	// status. startTransitionTarget also supports custom planning workflows
	// whose pass route includes one explicit intermediate gate.
	targetStatus := s.startTransitionTarget(string(sprint.Status), activeStatus)
	if err := s.workflowSvc.ValidateTransition(string(sprint.Status), targetStatus); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("cannot start sprint %s in status %s: %w", key, sprint.Status, err))
	}
	if s.workflowSvc.ProjectRoot() != "" && workflowStatusMatchesAny(
		s.workflowSvc,
		string(sprint.Status),
		s.workflowSvc.GetStatusesByPhase("research"),
	) {
		if err := research.ValidateEntity(s.workflowSvc.ProjectRoot(), sprint); err != nil {
			return nil, recordSpanError(span, fmt.Errorf("cannot start sprint %s from research: %w", key, err))
		}
	}

	// Update status
	if err := s.repo.UpdateStatus(ctx, sprint.ID, models.SprintStatus(targetStatus)); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to start sprint %s: %w", key, err))
	}

	// Reload and return updated sprint
	updated, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to reload sprint %s after starting: %w", key, err))
	}

	slog.Info("sprint transitioned", "key", key, "from", sprint.Status, "to", updated.Status)
	return updated, nil
}

// CloseSprint transitions a sprint to closing status.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: sprint key
//
// Returns:
//   - *models.Sprint: the updated sprint with new status
//   - error: validation errors or repository errors
//
// Validation:
//   - Current sprint status must allow transition to "closing"
//
// Note: Carryover logic is deferred to a future feature.
func (s *SprintService) CloseSprint(ctx context.Context, key string) (*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.CloseSprint",
		trace.WithAttributes(attribute.String("sprint.key", key)),
	)
	defer span.End()

	// Get sprint
	sprint, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to close sprint %s: %w", key, err))
	}

	// Validate workflow transition. Use the designated review-phase status so
	// custom workflows with renamed statuses work without code changes.
	closingStatus, err := s.reviewPhaseStatus()
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("cannot close sprint %s: %w", key, err))
	}
	if err := s.workflowSvc.ValidateTransition(string(sprint.Status), closingStatus); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("cannot close sprint %s in status %s: %w", key, sprint.Status, err))
	}

	// Update status
	if err := s.repo.UpdateStatus(ctx, sprint.ID, models.SprintStatus(closingStatus)); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to close sprint %s: %w", key, err))
	}

	// Reload and return updated sprint
	updated, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to reload sprint %s after closing: %w", key, err))
	}

	slog.Info("sprint transitioned", "key", key, "from", sprint.Status, "to", updated.Status)
	return updated, nil
}
