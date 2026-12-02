package services

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// GetTask retrieves a task by key.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: task key in any format (T-E07-F01-001, E07-F01-001, slugged variants)
//
// Returns:
//   - *models.Task: the task if found
//   - error: NotFoundError if task doesn't exist, or repository errors
//
// Errors:
//   - NotFoundError: task with given key not found
//   - RepositoryError: database query failed
func (s *TaskService) GetTask(ctx context.Context, key string) (*models.Task, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.GetTask",
		trace.WithAttributes(attribute.String("task.key", key)),
	)
	defer span.End()

	task, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to get task %s: %w", key, err))
	}
	if err := s.enrichRejectionCounts(ctx, []*models.Task{task}); err != nil {
		return nil, recordSpanError(span, err)
	}
	return task, nil
}

// enrichRejectionCounts populates the derived RejectionCount and LastRejectionAt
// fields on each task by issuing a single batched query against entity_notes.
// No-op for an empty slice. Mirrors the pattern used by GetTaskWithTags for tag
// enrichment.
func (s *TaskService) enrichRejectionCounts(ctx context.Context, tasks []*models.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	counts, lastTimes, err := s.repo.GetRejectionCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("failed to load rejection counts: %w", err)
	}
	for _, t := range tasks {
		t.RejectionCount = counts[t.ID]
		if last, ok := lastTimes[t.ID]; ok {
			t.LastRejectionAt = last
		}
	}
	return nil
}

// GetTaskWithTags returns the task and the sorted list of tag names attached to
// it. When tagSvc is nil the tags slice is nil (graceful degradation —
// consistent with F04 REQ-F-018). When ListTagsForEntity fails the method
// returns (nil, nil, wrappedErr) per AC-T3.
func (s *TaskService) GetTaskWithTags(ctx context.Context, key string) (*models.Task, []string, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.GetTaskWithTags",
		trace.WithAttributes(attribute.String("task.key", key)),
	)
	defer span.End()

	task, err := s.GetTask(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	if s.tagSvc == nil {
		return task, nil, nil
	}
	names, err := s.tagSvc.ListTagsForEntity(ctx, models.EntityTypeTask, task.ID)
	if err != nil {
		return nil, nil, recordSpanError(span, fmt.Errorf("load tags for task %s: %w", key, err))
	}
	return task, names, nil
}

// ListTasks retrieves tasks matching the given filters.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: filter criteria (epic, feature, status, agent, show_all, title_search, priority, etc.)
//
// Returns:
//   - []*models.Task: list of matching tasks (empty if none found)
//   - error: repository errors
//
// Errors:
//   - RepositoryError: database query failed
func (s *TaskService) ListTasks(ctx context.Context, filters TaskFilters) ([]*models.Task, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.ListTasks",
		trace.WithAttributes(attribute.String("task.filter.epic", filters.EpicKey)),
	)
	defer span.End()

	taggedIDSet, err := s.taggedIDSet(ctx, filters.Tags)
	if err != nil {
		return nil, recordSpanError(span, err)
	}
	if taggedIDSet != nil && len(taggedIDSet) == 0 {
		return []*models.Task{}, nil // REQ-F-017 short-circuit
	}

	tasks, err := s.getOrInitQueryService().ListTasks(ctx, filters)
	if err != nil {
		return nil, recordSpanError(span, err)
	}

	// Block 2: post-filter in-memory (E28-F05 §2.5.2).
	tasks = filterByTagIDs(tasks, taggedIDSet, func(t *models.Task) int64 { return t.ID })

	// Block 3: enrich tasks with rejection counts before any rejection-aware
	// filtering or downstream display (warning indicator in task_table, JSON
	// rejection_count field, --has-rejections filter).
	if err := s.enrichRejectionCounts(ctx, tasks); err != nil {
		return nil, recordSpanError(span, err)
	}

	// Block 4: apply HasRejections filter after enrichment populates counts.
	if filters.HasRejections {
		tasks = onlyRejected(tasks)
	}

	span.SetAttributes(attribute.Int("task.result_count", len(tasks)))
	return tasks, nil
}

// taggedIDSet resolves the AND tag filter to a set of task IDs (E28-F05
// §2.5.2). It returns nil when no tag filter is set and an empty non-nil set
// when no entity matches.
func (s *TaskService) taggedIDSet(ctx context.Context, tags []string) (map[int64]struct{}, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	if s.tagSvc == nil {
		return nil, &TagFilterUnavailableError{}
	}
	ids, err := s.tagSvc.EntityIDsByTags(ctx, models.EntityTypeTask, tags, TagQueryOpAnd)
	if err != nil {
		return nil, err
	}
	set := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set, nil
}

// onlyRejected keeps the tasks that have at least one rejection.
func onlyRejected(tasks []*models.Task) []*models.Task {
	filtered := tasks[:0]
	for _, t := range tasks {
		if t.RejectionCount > 0 {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

// sortTasks sorts tasks by execution order ascending, then priority descending
func sortTasks(tasks []*models.Task) {
	for i := 0; i < len(tasks); i++ {
		for j := i + 1; j < len(tasks); j++ {
			// Get execution orders
			order1 := 0
			if tasks[i].ExecutionOrder != nil {
				order1 = *tasks[i].ExecutionOrder
			}
			order2 := 0
			if tasks[j].ExecutionOrder != nil {
				order2 = *tasks[j].ExecutionOrder
			}

			// Compare execution order first
			if order1 > order2 {
				tasks[i], tasks[j] = tasks[j], tasks[i]
			} else if order1 == order2 {
				// If order is same, compare priority (descending)
				if tasks[i].Priority < tasks[j].Priority {
					tasks[i], tasks[j] = tasks[j], tasks[i]
				}
			}
		}
	}
}

// ListTasksWithPagination retrieves a paginated list of tasks matching the given filters.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: criteria for task filtering (epic, feature, status, agent, limit, offset)
//
// Returns:
//   - []*models.Task: filtered and paginated tasks
//   - int: total count of tasks (before pagination) for UI pagination controls
//   - error: repository errors
//
// Pagination behavior:
//   - Limit=0: returns all filtered tasks
//   - Offset >= total: returns empty slice
//   - Applies pagination after filtering and sorting
//
// Errors:
//   - RepositoryError: database query failed
func (s *TaskService) ListTasksWithPagination(ctx context.Context, filters TaskFilters) ([]*models.Task, int, error) {
	return s.getOrInitQueryService().ListTasksWithPagination(ctx, filters)
}

// GetTasksByStatus groups tasks by status and returns count per status.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: additional filters to apply (epic, feature, agent)
//
// Returns:
//   - map[string]int: status -> count mapping
//   - error: repository errors
//
// Errors:
//   - RepositoryError: database query failed
func (s *TaskService) GetTasksByStatus(ctx context.Context, filters TaskFilters) (map[string]int, error) {
	return s.getOrInitQueryService().GetTasksByStatus(ctx, filters)
}

// GetTasksByAgent groups tasks by agent type and returns count per agent.
// Excludes completed tasks by default unless ShowAll filter is set.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: filters to apply (ShowAll to include completed tasks)
//
// Returns:
//   - map[string]int: agent_type -> count mapping
//   - error: repository errors
//
// Errors:
//   - RepositoryError: database query failed
func (s *TaskService) GetTasksByAgent(ctx context.Context, filters TaskFilters) (map[string]int, error) {
	return s.getOrInitQueryService().GetTasksByAgent(ctx, filters)
}

// GetBlockedTasks returns all blocked tasks matching the given filters.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: additional filters to apply (epic, feature, agent)
//
// Returns:
//   - []*models.Task: blocked tasks
//   - error: repository errors
//
// Errors:
//   - RepositoryError: database query failed
func (s *TaskService) GetBlockedTasks(ctx context.Context, filters TaskFilters) ([]*models.Task, error) {
	return s.getOrInitQueryService().GetBlockedTasks(ctx, filters)
}

// SearchByFile finds tasks that reference or are related to the given file path,
// optionally filtered by epic key, feature key, or status.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filePath: file path to search for in task associations
//   - filters: optional filters (EpicKey, FeatureKey, Status)
//
// Returns:
//   - []*models.Task: tasks that reference the given file matching the filters
//   - error: repository errors
func (s *TaskService) SearchByFile(ctx context.Context, filePath string, filters TaskFilters) ([]*models.Task, error) {
	return s.getOrInitQueryService().SearchByFile(ctx, filePath, filters)
}

// GetTaskByID retrieves a task by its database ID.
// This is used by history display to resolve task keys from history records,
// which store task IDs rather than keys.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - id: database ID of the task
//
// Returns:
//   - *models.Task: the task if found
//   - error: NotFoundError if task doesn't exist, or repository errors
func (s *TaskService) GetTaskByID(ctx context.Context, id int64) (*models.Task, error) {
	task, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get task by ID %d: %w", id, err)
	}
	return task, nil
}
