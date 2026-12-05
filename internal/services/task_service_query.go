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

	taggedIDSet, err := s.taskTagFilter(ctx, filters.Tags)
	if err != nil {
		return nil, recordSpanError(span, err)
	}
	if taggedIDSet != nil && len(taggedIDSet) == 0 {
		return []*models.Task{}, nil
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
		filtered := tasks[:0]
		for _, t := range tasks {
			if t.RejectionCount > 0 {
				filtered = append(filtered, t)
			}
		}
		tasks = filtered
	}

	span.SetAttributes(attribute.Int("task.result_count", len(tasks)))
	return tasks, nil
}

// taskTagFilter returns a nil map when there is no tag filter.
func (s *TaskService) taskTagFilter(ctx context.Context, tags []string) (map[int64]struct{}, error) {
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
	filter := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		filter[id] = struct{}{}
	}
	return filter, nil
}

// sortTasks sorts tasks by execution order ascending, then priority descending.
func sortTasks(tasks []*models.Task) {
	for i := 0; i < len(tasks); i++ {
		for j := i + 1; j < len(tasks); j++ {
			if taskSortsAfter(tasks[i], tasks[j]) {
				tasks[i], tasks[j] = tasks[j], tasks[i]
			}
		}
	}
}

func taskSortsAfter(left, right *models.Task) bool {
	leftOrder, rightOrder := 0, 0
	if left.ExecutionOrder != nil {
		leftOrder = *left.ExecutionOrder
	}
	if right.ExecutionOrder != nil {
		rightOrder = *right.ExecutionOrder
	}
	return leftOrder > rightOrder || (leftOrder == rightOrder && left.Priority < right.Priority)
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

// RelationshipWithTask combines relationship and related-entity info for
// output. This type is returned by GetTaskRelationships, GetTaskBlockedBy,
// GetTaskBlocks, and (via TaskDisplayData) GetTaskDisplayData.
//
// B049: the related entity is not always a task -- task_display_data's
// blocked_by_json/blocks_json/relationships_json now cover cross-entity
// relationships (e.g. a task blocking a feature). The TaskKey/TaskTitle/
// TaskStatus field names are kept as-is for backward compatibility with
// existing JSON consumers; they hold the *related entity's* key/title/status
// regardless of its type. EntityType disambiguates what that entity actually
// is ("task", "feature", "epic", "bug", "change", "tech_debt", "question").
// Producers that only ever resolve tasks (e.g. resolveTaskRelationships) set
// EntityType to "task".
type RelationshipWithTask struct {
	RelationshipType string `json:"relationship_type"`
	Direction        string `json:"direction"` // "outgoing" or "incoming"
	TaskKey          string `json:"task_key"`
	TaskTitle        string `json:"task_title"`
	TaskStatus       string `json:"task_status"`
	EntityType       string `json:"entity_type,omitempty"`
}

// TaskDisplayData holds all supplementary data needed to render a task detail view.
// This is returned by GetTaskDisplayData which fetches everything in a single SQL query.
type TaskDisplayData struct {
	BlockedBy     []RelationshipWithTask
	Blocks        []RelationshipWithTask
	Relationships []RelationshipWithTask
	Dependencies  []*models.Task
	RelatedDocs   []*models.Document
	Notes         []*models.EntityNote
}

// taskDependencyJSON is the JSON helper for dependency rows from the task_display_data view.
type taskDependencyJSON struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// GetTaskDisplayData fetches all data needed to display a task in a single SQL query
// via the task_display_data view. This reduces round-trips from ~5 to 1, critical for
// Turso cloud databases where each round-trip costs ~150-200ms.
func (s *TaskService) GetTaskDisplayData(ctx context.Context, task *models.Task) (*TaskDisplayData, error) {
	return s.getOrInitQueryService().GetTaskDisplayData(ctx, task)
}
