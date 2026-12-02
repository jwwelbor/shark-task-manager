package services

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// LinkDocument links a document to a task, creating the document record if it doesn't exist.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - taskKey: the task to link the document to
//   - title: document title
//   - path: document file path
//
// Returns:
//   - *models.Document: the created or retrieved document
//   - error: if task not found, writableDocRepo not configured, or database operation fails
func (s *TaskService) LinkDocument(ctx context.Context, taskKey, title, path string) (*models.Document, error) {
	if s.docSvc == nil {
		return nil, fmt.Errorf("writable document repository not configured")
	}
	return s.docSvc.LinkDocumentByKey(ctx, taskKey, title, path)
}

// UnlinkDocument removes the link between a document and a task.
// This operation is idempotent: it succeeds even if the document is not linked.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - taskKey: the task to unlink the document from
//   - title: document title to look up and unlink
//
// Returns:
//   - error: if task not found, writableDocRepo not configured, or database operation fails
func (s *TaskService) UnlinkDocument(ctx context.Context, taskKey, title string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	return s.docSvc.UnlinkDocumentByKey(ctx, taskKey, title)
}

// ListRelatedDocuments retrieves all documents linked to a task.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - taskKey: the task key to list documents for
//
// Returns:
//   - []*models.Document: list of linked documents
//   - error: if task not found, docRepo not configured, or database operation fails
func (s *TaskService) ListRelatedDocuments(ctx context.Context, taskKey string) ([]*models.Document, error) {
	if s.docRepo == nil {
		return nil, fmt.Errorf("document repository not configured")
	}

	task, err := s.repo.GetByKey(ctx, taskKey)
	if err != nil {
		return nil, fmt.Errorf("task not found: %w", err)
	}

	docs, err := s.docRepo.ListForTask(ctx, task.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to list documents for task %s: %w", taskKey, err)
	}

	return docs, nil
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

// GetWorkSessions retrieves work sessions and statistics for a task.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - taskKey: the task key to get sessions for
//
// Returns:
//   - *TaskWorkSessions: work sessions and aggregated statistics
//   - error: if task not found, session repo not configured, or database operation fails
func (s *TaskService) GetWorkSessions(ctx context.Context, taskKey string) (*TaskWorkSessions, error) {
	if s.historyService == nil {
		return nil, fmt.Errorf("work session repository not configured")
	}
	// historyService.GetWorkSessions requires taskID and taskTitle; look up task first.
	task, err := s.repo.GetByKey(ctx, taskKey)
	if err != nil {
		return nil, fmt.Errorf("task not found: %w", err)
	}
	return s.historyService.GetWorkSessions(ctx, taskKey, task.ID, task.Title)
}

// GetTaskHistory retrieves the complete status change history for a task.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - taskKey: the task key to get history for
//
// Returns:
//   - []*models.TaskHistory: all history records in chronological order
//   - error: if history repo not configured, or database operation fails
func (s *TaskService) GetTaskHistory(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
	if s.historyService == nil {
		return nil, fmt.Errorf("history repository not configured")
	}
	return s.historyService.GetTaskHistory(ctx, taskKey)
}

// ListHistory retrieves task history records with optional filters.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filters: optional filters for limiting results
//
// Returns:
//   - []*models.TaskHistory: matching history records
//   - error: if history repo not configured, or database operation fails
func (s *TaskService) ListHistory(ctx context.Context, filters HistoryFilters) ([]*models.TaskHistory, error) {
	if s.historyService == nil {
		return nil, fmt.Errorf("history repository not configured")
	}
	return s.historyService.ListHistory(ctx, filters)
}

// GetSessionAnalytics retrieves aggregated work session analytics for a feature or epic.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - input: specifies scope (epic or feature) and optional agent filter
//
// Returns:
//   - *SessionAnalytics: aggregated analytics data
//   - error: if session repo not configured, entity not found, or database operation fails
func (s *TaskService) GetSessionAnalytics(ctx context.Context, input SessionAnalyticsInput) (*SessionAnalytics, error) {
	if s.historyService == nil {
		return nil, fmt.Errorf("work session repository not configured")
	}
	return s.historyService.GetSessionAnalytics(ctx, input)
}
