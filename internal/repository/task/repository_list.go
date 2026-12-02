package task

import (
	"context"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// ListByFeature retrieves all tasks for a feature
func (r *TaskRepository) ListByFeature(ctx context.Context, featureID int64) (_ []*models.Task, retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.ListByFeature",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "tasks"),
			attribute.Int64("db.feature_id", featureID),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		WHERE feature_id = ?
		ORDER BY execution_order NULLS LAST, priority ASC, created_at ASC, key ASC
	`

	return r.queryTasks(ctx, query, featureID)
}

// ListByFeatureKey retrieves all tasks for a feature using the feature key directly.
// This avoids the two-step lookup (feature key → feature ID → tasks) and is more
// efficient for remote databases where each round-trip has network latency.
func (r *TaskRepository) ListByFeatureKey(ctx context.Context, featureKey string) ([]*models.Task, error) {
	query := `
		SELECT t.id, t.feature_id, t.key, t.title, t.slug, t.description, t.status, t.agent_type, t.priority,
		       t.depends_on, t.assigned_agent, t.file_path, t.blocked_reason, t.execution_order,
		       t.created_at, t.started_at, t.completed_at, t.blocked_at, t.updated_at,
		       t.completed_by, t.completion_notes, t.files_changed, t.tests_passed,
		       t.verification_status, t.time_spent_minutes, t.context_data, t.size
		FROM tasks t
		INNER JOIN features f ON t.feature_id = f.id
		WHERE f.key = ?
		ORDER BY t.execution_order NULLS LAST, t.priority ASC, t.created_at ASC, t.key ASC
	`

	return r.queryTasks(ctx, query, featureKey)
}

// ListByEpic retrieves all tasks for an epic (via features)
func (r *TaskRepository) ListByEpic(ctx context.Context, epicKey string) (_ []*models.Task, retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.ListByEpic",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "tasks"),
			attribute.String("db.key", epicKey),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT t.id, t.feature_id, t.key, t.title, t.slug, t.description, t.status, t.agent_type, t.priority,
		       t.depends_on, t.assigned_agent, t.file_path, t.blocked_reason, t.execution_order,
		       t.created_at, t.started_at, t.completed_at, t.blocked_at, t.updated_at,
		       t.completed_by, t.completion_notes, t.files_changed, t.tests_passed,
		       t.verification_status, t.time_spent_minutes, t.context_data, t.size
		FROM tasks t
		INNER JOIN features f ON t.feature_id = f.id
		INNER JOIN epics e ON f.epic_id = e.id
		WHERE e.key = ?
		ORDER BY t.execution_order NULLS LAST, t.priority ASC, t.created_at ASC, t.key ASC
	`

	return r.queryTasks(ctx, query, epicKey)
}

// ListBlockedTasksByEpic retrieves all blocked tasks for an epic.
// This method is more efficient than loading all tasks and filtering client-side.
func (r *TaskRepository) ListBlockedTasksByEpic(ctx context.Context, epicKey string, blockedStatuses []string) ([]*models.Task, error) {
	if len(blockedStatuses) == 0 {
		return []*models.Task{}, nil
	}
	placeholders := make([]string, len(blockedStatuses))
	args := make([]interface{}, 0, len(blockedStatuses)+1)
	args = append(args, epicKey)
	for index, status := range blockedStatuses {
		placeholders[index] = "?"
		args = append(args, status)
	}
	query := `
		SELECT t.id, t.feature_id, t.key, t.title, t.slug, t.description, t.status, t.agent_type, t.priority,
		       t.depends_on, t.assigned_agent, t.file_path, t.blocked_reason, t.execution_order,
		       t.created_at, t.started_at, t.completed_at, t.blocked_at, t.updated_at,
		       t.completed_by, t.completion_notes, t.files_changed, t.tests_passed,
		       t.verification_status, t.time_spent_minutes, t.context_data, t.size
		FROM tasks t
		INNER JOIN features f ON t.feature_id = f.id
		INNER JOIN epics e ON f.epic_id = e.id
		WHERE e.key = ? AND t.status IN (` + strings.Join(placeholders, ", ") + `)
		ORDER BY t.blocked_at DESC NULLS LAST, t.priority ASC, t.created_at ASC, t.key ASC
	`

	return r.queryTasks(ctx, query, args...)
}

// FilterByStatus retrieves tasks filtered by status
func (r *TaskRepository) FilterByStatus(ctx context.Context, status models.TaskStatus) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		WHERE status = ?
		ORDER BY execution_order NULLS LAST, priority ASC, created_at ASC, key ASC
	`

	return r.queryTasks(ctx, query, status)
}

// FilterByAgentType retrieves tasks filtered by agent type
func (r *TaskRepository) FilterByAgentType(ctx context.Context, agentType string) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		WHERE agent_type = ?
		ORDER BY execution_order NULLS LAST, priority ASC, created_at ASC, key ASC
	`

	return r.queryTasks(ctx, query, agentType)
}

// FilterCombined retrieves tasks with multiple filter criteria
func (r *TaskRepository) FilterCombined(ctx context.Context, status *models.TaskStatus, epicKey *string, agentType *string, maxPriority *int) (_ []*models.Task, retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.FilterCombined",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "tasks"),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT t.id, t.feature_id, t.key, t.title, t.slug, t.description, t.status, t.agent_type, t.priority,
		       t.depends_on, t.assigned_agent, t.file_path, t.blocked_reason, t.execution_order,
		       t.created_at, t.started_at, t.completed_at, t.blocked_at, t.updated_at,
		       t.completed_by, t.completion_notes, t.files_changed, t.tests_passed,
		       t.verification_status, t.time_spent_minutes, t.context_data, t.size
		FROM tasks t
	`

	query, args := appendCombinedFilters(query, status, epicKey, agentType, maxPriority)

	query += " ORDER BY t.execution_order NULLS LAST, t.priority ASC, t.created_at ASC, t.key ASC"

	tasks, err := r.queryTasks(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return tasks, nil
}

// appendCombinedFilters appends the optional join and WHERE clauses for
// FilterCombined to query and returns the extended query with its arguments.
func appendCombinedFilters(query string, status *models.TaskStatus, epicKey *string, agentType *string, maxPriority *int) (string, []interface{}) {
	args := []interface{}{}
	conditions := []string{}

	if epicKey != nil {
		query += `
		INNER JOIN features f ON t.feature_id = f.id
		INNER JOIN epics e ON f.epic_id = e.id
		`
		conditions = append(conditions, "e.key = ?")
		args = append(args, *epicKey)
	}

	if status != nil {
		conditions = append(conditions, "t.status = ?")
		args = append(args, *status)
	}

	if agentType != nil {
		conditions = append(conditions, "t.agent_type = ?")
		args = append(args, *agentType)
	}

	if maxPriority != nil {
		conditions = append(conditions, "t.priority <= ?")
		args = append(args, *maxPriority)
	}

	if len(conditions) > 0 {
		query += " WHERE "
		for i, cond := range conditions {
			if i > 0 {
				query += " AND "
			}
			query += cond
		}
	}

	return query, args
}

// ListByKeyPrefix retrieves all tasks whose key starts with the given prefix.
// Used by key generation to find globally unique keys regardless of feature_id.
func (r *TaskRepository) ListByKeyPrefix(ctx context.Context, prefix string) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		WHERE key LIKE ?
		ORDER BY key ASC
	`

	return r.queryTasks(ctx, query, prefix+"%")
}

// List retrieves all tasks
func (r *TaskRepository) List(ctx context.Context) (_ []*models.Task, retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.List",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "tasks"),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		ORDER BY execution_order NULLS LAST, priority ASC, created_at ASC, key ASC
	`

	tasks, err := r.queryTasks(ctx, query)
	if err != nil {
		return nil, err
	}

	return tasks, nil
}

// ListWithViewerRelationships returns all tasks with their relationship data
// pre-resolved via the viewer_task_relationships view. One DB round-trip replaces
// the N+1 per-task calls that previously caused Hierarchy and FeatureTasks to hang.
// The RelationshipsJSON field contains a JSON array from the view.
func (r *TaskRepository) ListWithViewerRelationships(ctx context.Context) ([]*models.ViewerTaskWithRelationships, error) {
	query := `
		SELECT t.id, t.feature_id, t.key, t.title, t.slug, t.description, t.status,
		       t.agent_type, t.priority, t.depends_on, t.assigned_agent, t.file_path,
		       t.blocked_reason, t.execution_order, t.created_at, t.started_at,
		       t.completed_at, t.blocked_at, t.updated_at, t.completed_by,
		       t.completion_notes, t.files_changed, t.tests_passed,
		       t.verification_status, t.time_spent_minutes, t.context_data, t.size,
		       COALESCE(vtr.relationships_json, '[]') AS relationships_json
		FROM tasks t
		LEFT JOIN viewer_task_relationships vtr ON vtr.task_id = t.id
		ORDER BY t.execution_order NULLS LAST, t.priority ASC, t.created_at ASC, t.key ASC
	`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks with viewer relationships: %w", err)
	}
	defer rows.Close()

	var result []*models.ViewerTaskWithRelationships
	for rows.Next() {
		row := &models.ViewerTaskWithRelationships{Task: &models.Task{}}
		var relsJSON string
		err := rows.Scan(
			&row.Task.ID, &row.Task.FeatureID, &row.Task.Key, &row.Task.Title,
			&row.Task.Slug, &row.Task.Description, &row.Task.Status,
			&row.Task.AgentType, &row.Task.Priority, &row.Task.DependsOn,
			&row.Task.AssignedAgent, &row.Task.FilePath,
			&row.Task.BlockedReason, &row.Task.ExecutionOrder,
			&row.Task.CreatedAt, &row.Task.StartedAt,
			&row.Task.CompletedAt, &row.Task.BlockedAt, &row.Task.UpdatedAt,
			&row.Task.CompletedBy, &row.Task.CompletionNotes,
			&row.Task.FilesChanged, &row.Task.TestsPassed,
			&row.Task.VerificationStatus, &row.Task.TimeSpentMinutes,
			&row.Task.ContextData, &row.Task.Size,
			&relsJSON,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan viewer task row: %w", err)
		}
		row.RelationshipsJSON = relsJSON
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating viewer task rows: %w", err)
	}
	return result, nil
}

// ListByFeatureWithViewerRelationships returns tasks for a specific feature with
// relationship data pre-resolved via the viewer_task_relationships view.
// One DB round-trip replaces per-task relationship calls in FeatureTasks.
func (r *TaskRepository) ListByFeatureWithViewerRelationships(ctx context.Context, featureID int64) ([]*models.ViewerTaskWithRelationships, error) {
	query := `
		SELECT t.id, t.feature_id, t.key, t.title, t.slug, t.description, t.status,
		       t.agent_type, t.priority, t.depends_on, t.assigned_agent, t.file_path,
		       t.blocked_reason, t.execution_order, t.created_at, t.started_at,
		       t.completed_at, t.blocked_at, t.updated_at, t.completed_by,
		       t.completion_notes, t.files_changed, t.tests_passed,
		       t.verification_status, t.time_spent_minutes, t.context_data, t.size,
		       COALESCE(vtr.relationships_json, '[]') AS relationships_json
		FROM tasks t
		LEFT JOIN viewer_task_relationships vtr ON vtr.task_id = t.id
		WHERE t.feature_id = ?
		ORDER BY t.execution_order NULLS LAST, t.priority ASC, t.created_at ASC, t.key ASC
	`
	rows, err := r.db.QueryContext(ctx, query, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks by feature with viewer relationships: %w", err)
	}
	defer rows.Close()

	var result []*models.ViewerTaskWithRelationships
	for rows.Next() {
		row := &models.ViewerTaskWithRelationships{Task: &models.Task{}}
		var relsJSON string
		err := rows.Scan(
			&row.Task.ID, &row.Task.FeatureID, &row.Task.Key, &row.Task.Title,
			&row.Task.Slug, &row.Task.Description, &row.Task.Status,
			&row.Task.AgentType, &row.Task.Priority, &row.Task.DependsOn,
			&row.Task.AssignedAgent, &row.Task.FilePath,
			&row.Task.BlockedReason, &row.Task.ExecutionOrder,
			&row.Task.CreatedAt, &row.Task.StartedAt,
			&row.Task.CompletedAt, &row.Task.BlockedAt, &row.Task.UpdatedAt,
			&row.Task.CompletedBy, &row.Task.CompletionNotes,
			&row.Task.FilesChanged, &row.Task.TestsPassed,
			&row.Task.VerificationStatus, &row.Task.TimeSpentMinutes,
			&row.Task.ContextData, &row.Task.Size,
			&relsJSON,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan viewer task row by feature: %w", err)
		}
		row.RelationshipsJSON = relsJSON
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating viewer task rows by feature: %w", err)
	}
	return result, nil
}

// FindByFileChanged searches for tasks that created or modified a specific file
func (r *TaskRepository) FindByFileChanged(ctx context.Context, filePath string) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		WHERE files_changed IS NOT NULL
		  AND files_changed LIKE ?
		ORDER BY completed_at DESC NULLS LAST
	`

	// Use SQL LIKE pattern for partial matching
	pattern := "%" + filePath + "%"

	return r.queryTasks(ctx, query, pattern)
}

// GetUnverifiedTasks retrieves all tasks with verification_status != 'verified'
func (r *TaskRepository) GetUnverifiedTasks(ctx context.Context) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		WHERE verification_status != 'verified'
		  AND status IN ('ready_for_review', 'completed')
		ORDER BY completed_at DESC NULLS LAST
	`

	return r.queryTasks(ctx, query)
}

// GetRecent returns the most recently created tasks, ordered by created_at DESC.
// limit must be positive; the caller (service) is responsible for bounds-checking.
// Returns an empty (non-nil) slice if no rows exist.
func (r *TaskRepository) GetRecent(ctx context.Context, limit int) (_ []*models.Task, retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.GetRecent",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "tasks"),
			attribute.Int("db.limit", limit),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data, size
		FROM tasks
		ORDER BY created_at DESC
		LIMIT ?
	`

	tasks, err := r.queryTasks(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get recent tasks: %w", err)
	}

	if tasks == nil {
		tasks = []*models.Task{}
	}

	return tasks, nil
}
