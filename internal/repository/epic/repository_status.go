package epic

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

func scanEpicRows(rows *sql.Rows, epics []*models.Epic) ([]*models.Epic, error) {
	for rows.Next() {
		epic := &models.Epic{}
		err := rows.Scan(
			&epic.ID,
			&epic.Key,
			&epic.Title,
			&epic.Description,
			&epic.Status,
			&epic.Priority,
			&epic.BusinessValue,
			&epic.Slug,
			&epic.FilePath,
			&epic.ContextData,
			&epic.Size,
			&epic.CreatedAt,
			&epic.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan epic: %w", err)
		}
		epics = append(epics, epic)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating epics: %w", err)
	}
	return epics, nil
}

// UpdateStatus updates the status of an epic
func (r *EpicRepository) UpdateStatus(ctx context.Context, epicID int64, status models.EpicStatus) (retErr error) {
	ctx, span := tracer.Start(ctx, "EpicRepository.UpdateStatus",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "epics"),
			attribute.Int64("db.id", epicID),
			attribute.String("db.new_status", string(status)),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `UPDATE epics SET status = ? WHERE id = ?`

	result, err := r.db.ExecContext(ctx, query, status, epicID)
	if err != nil {
		return fmt.Errorf("failed to update epic status: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("epic not found with id %d", epicID)
	}

	return nil
}

// UpdateStatusIfCurrent atomically updates epic status only when the current
// stored status still matches expectedStatus (case-insensitive).
func (r *EpicRepository) UpdateStatusIfCurrent(ctx context.Context, epicID int64, expectedStatus models.EpicStatus, newStatus models.EpicStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdate(ctx, r.db, "epics", epicID, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("failed to conditionally update epic status: %w", err)
	}
	return updated, nil
}

// GetByIDTx retrieves an epic by its ID within an existing transaction.
// Provides snapshot isolation for cascade idempotency checks (REQ-F-008):
// reading the entity inside the cascade transaction ensures the in-tx re-fetch
// reflects the most-recent committed state at the moment the transaction started.
func (r *EpicRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Epic, error) {
	if tx == nil {
		return nil, fmt.Errorf("get epic by id: transaction is required")
	}
	query := `
		SELECT id, key, title, description, status, priority, business_value,
		       slug, file_path, context_data, size, created_at, updated_at
		FROM epics
		WHERE id = ?
	`

	epic := &models.Epic{}
	err := tx.QueryRowContext(ctx, query, id).Scan(
		&epic.ID,
		&epic.Key,
		&epic.Title,
		&epic.Description,
		&epic.Status,
		&epic.Priority,
		&epic.BusinessValue,
		&epic.Slug,
		&epic.FilePath,
		&epic.ContextData,
		&epic.Size,
		&epic.CreatedAt,
		&epic.UpdatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("epic not found with id %d", id)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get epic by id in transaction: %w", err)
	}

	return epic, nil
}

// UpdateStatusTx updates an epic's status inside an existing transaction.
// Mirrors UpdateStatus() but accepts *sql.Tx so the cascade can own the transaction
// and roll back atomically across feature + epic updates.
// The agent and notes parameters are accepted for interface symmetry but are not
// written to the epics table (which has no agent/notes columns); they are
// intended for caller use when writing accompanying history rows.
func (r *EpicRepository) UpdateStatusTx(
	ctx context.Context,
	tx *sql.Tx,
	id int64,
	status string,
	_ *string, // agent — reserved for interface symmetry, not persisted to epics table
	_ *string, // notes — reserved for interface symmetry, not persisted to epics table
) error {
	if tx == nil {
		return fmt.Errorf("update epic status: transaction is required")
	}
	query := `UPDATE epics SET status = ? WHERE id = ?`
	result, err := tx.ExecContext(ctx, query, status, id)
	if err != nil {
		return fmt.Errorf("failed to update epic status in transaction: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("epic not found with id %d", id)
	}
	return nil
}

// CascadeStatusToFeaturesAndTasks updates the status of all child features and their tasks.
// Used when --force is specified to override workflow validation.
func (r *EpicRepository) CascadeStatusToFeaturesAndTasks(ctx context.Context, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus) error {
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.CascadeStatusToFeaturesAndTasksWithTx(ctx, tx, epicID, targetFeatureStatus, targetTaskStatus); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// CascadeStatusToFeaturesAndTasksWithTx performs the cascade within a caller-provided
// transaction. This allows the service layer to own the transaction boundary when
// this operation must be composed with other atomic operations.
func (r *EpicRepository) CascadeStatusToFeaturesAndTasksWithTx(ctx context.Context, tx *sql.Tx, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus) error {
	setCompletedAt := targetTaskStatus == models.TaskStatus("completed")
	return r.cascadeFeaturesAndTasksWithTx(ctx, tx, epicID, targetFeatureStatus, targetTaskStatus, []models.TaskStatus{targetTaskStatus}, setCompletedAt)
}

// CompleteFeaturesAndTasks updates child features and tasks (excluding
// skipTaskStatuses) to the target completion statuses, stamping completed_at.
func (r *EpicRepository) CompleteFeaturesAndTasks(ctx context.Context, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus, skipTaskStatuses []models.TaskStatus) error {
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.CompleteFeaturesAndTasksWithTx(ctx, tx, epicID, targetFeatureStatus, targetTaskStatus, skipTaskStatuses); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// CompleteFeaturesAndTasksWithTx completes child features and tasks inside tx,
// preserving skipTaskStatuses and stamping completed_at when unset.
func (r *EpicRepository) CompleteFeaturesAndTasksWithTx(ctx context.Context, tx *sql.Tx, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus, skipTaskStatuses []models.TaskStatus) error {
	return r.cascadeFeaturesAndTasksWithTx(ctx, tx, epicID, targetFeatureStatus, targetTaskStatus, skipTaskStatuses, true)
}

func buildEpicTaskNotInClause(target models.TaskStatus, skipStatuses []models.TaskStatus) (string, []interface{}) {
	if len(skipStatuses) == 0 {
		skipStatuses = []models.TaskStatus{target}
	}
	placeholders := make([]string, len(skipStatuses))
	args := make([]interface{}, len(skipStatuses))
	for i, s := range skipStatuses {
		placeholders[i] = "LOWER(?)"
		args[i] = s
	}
	return "LOWER(status) NOT IN (" + strings.Join(placeholders, ", ") + ")", args
}

func (r *EpicRepository) cascadeFeaturesAndTasksWithTx(ctx context.Context, tx *sql.Tx, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus, skipTaskStatuses []models.TaskStatus, setCompletedAt bool) error {
	if _, err := tx.ExecContext(ctx, `UPDATE features SET status = ? WHERE epic_id = ?`, targetFeatureStatus, epicID); err != nil {
		return fmt.Errorf("failed to cascade status to features: %w", err)
	}
	notInClause, skipArgs := buildEpicTaskNotInClause(targetTaskStatus, skipTaskStatuses)
	historyQuery := `
		INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at)
		SELECT 'task', id, status, ?, ?, ?, ?, ?
		FROM tasks
		WHERE feature_id IN (SELECT id FROM features WHERE epic_id = ?) AND ` + notInClause
	historyArgs := append([]interface{}{targetTaskStatus, "shark-cli", "Force-completed via epic cascade", true, dbconn.FormatTime(time.Now()), epicID}, skipArgs...)
	if _, err := tx.ExecContext(ctx, historyQuery, historyArgs...); err != nil {
		return fmt.Errorf("failed to create cascade task history: %w", err)
	}
	taskQuery := `UPDATE tasks SET status = ?`
	args := []interface{}{targetTaskStatus}
	if setCompletedAt {
		taskQuery += `, completed_at = COALESCE(completed_at, CURRENT_TIMESTAMP)`
	}
	taskQuery += ` WHERE feature_id IN (SELECT id FROM features WHERE epic_id = ?) AND ` + notInClause
	args = append(args, epicID)
	args = append(args, skipArgs...)
	if _, err := tx.ExecContext(ctx, taskQuery, args...); err != nil {
		return fmt.Errorf("failed to cascade status to tasks: %w", err)
	}
	return nil
}

// ============================================================================
// Status Rollup Methods (E07-F23)
// ============================================================================

// GetContextData retrieves the context data JSON string for an epic by its ID
func (r *EpicRepository) GetContextData(ctx context.Context, epicID int64) (*string, error) {
	query := `SELECT context_data FROM epics WHERE id = ?`
	var contextData *string
	err := r.db.QueryRowContext(ctx, query, epicID).Scan(&contextData)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("epic not found with id %d", epicID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get epic context data: %w", err)
	}
	return contextData, nil
}

// UpdateContextData updates the context data JSON string for an epic
func (r *EpicRepository) UpdateContextData(ctx context.Context, epicID int64, contextData *string) error {
	query := `UPDATE epics SET context_data = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	result, err := r.db.ExecContext(ctx, query, contextData, epicID)
	if err != nil {
		return fmt.Errorf("failed to update epic context data: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("epic not found with id %d", epicID)
	}
	return nil
}

// GetFeatureStatusRollup returns feature status counts for an epic
// Uses efficient GROUP BY query to aggregate feature statuses
// Used for epic status displays and rollup calculations
func (r *EpicRepository) GetFeatureStatusRollup(ctx context.Context, epicID int64) (map[string]int, error) {
	query := `
		SELECT status, COUNT(*) as count
		FROM features
		WHERE epic_id = ?
		GROUP BY status
	`

	rows, err := r.db.QueryContext(ctx, query, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature status rollup: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("failed to scan feature status count: %w", err)
		}
		counts[status] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating feature status counts: %w", err)
	}

	return counts, nil
}

// GetTaskStatusRollup returns task status counts across all features in an epic
// Uses efficient JOIN and GROUP BY to aggregate task statuses
// Used for epic status displays and task rollup calculations
func (r *EpicRepository) GetTaskStatusRollup(ctx context.Context, epicID int64) (map[string]int, error) {
	query := `
		SELECT t.status, COUNT(*) as count
		FROM tasks t
		JOIN features f ON t.feature_id = f.id
		WHERE f.epic_id = ?
		GROUP BY t.status
	`

	rows, err := r.db.QueryContext(ctx, query, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to get task status rollup: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("failed to scan task status count: %w", err)
		}
		counts[status] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating task status counts: %w", err)
	}

	return counts, nil
}

// EpicDisplayDataRaw holds the raw JSON strings from the epic_display_data view.
// The service layer is responsible for unmarshaling these into domain types.
type EpicDisplayDataRaw struct {
	FeaturesJSON      string
	TaskBreakdownJSON string
	BlockedTasksJSON  string
	DocumentsJSON     string
	NotesJSON         string
}

// GetEpicDisplayDataRaw fetches all display data for an epic in a single query
// using the epic_display_data view. Returns raw JSON strings that the service
// layer unmarshals into domain types.
func (r *EpicRepository) GetEpicDisplayDataRaw(ctx context.Context, epicID int64) (*EpicDisplayDataRaw, error) {
	query := `SELECT features_json, task_breakdown_json, blocked_tasks_json, documents_json, notes_json
		FROM epic_display_data WHERE id = ?`

	raw := &EpicDisplayDataRaw{}
	err := r.db.QueryRowContext(ctx, query, epicID).Scan(
		&raw.FeaturesJSON,
		&raw.TaskBreakdownJSON,
		&raw.BlockedTasksJSON,
		&raw.DocumentsJSON,
		&raw.NotesJSON,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query epic_display_data for epic %d: %w", epicID, err)
	}

	return raw, nil
}

// GetRecent returns the most recently created epics, ordered by created_at DESC.
// limit must be positive; the caller (service) is responsible for bounds-checking.
// Returns an empty (non-nil) slice if no rows exist.
func (r *EpicRepository) GetRecent(ctx context.Context, limit int) (_ []*models.Epic, retErr error) {
	ctx, span := tracer.Start(ctx, "EpicRepository.GetRecent",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "epics"),
			attribute.Int("db.limit", limit),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, key, title, description, status, priority, business_value,
		       slug, file_path, context_data, size, created_at, updated_at
		FROM epics
		ORDER BY created_at DESC
		LIMIT ?
	`

	rows, err := r.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get recent epics: %w", err)
	}
	defer rows.Close()

	return scanEpicRows(rows, []*models.Epic{})
}

// CountByStatus returns epic counts grouped by status.
func (r *EpicRepository) CountByStatus(ctx context.Context) (map[string]int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM epics GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("failed to count epics by status: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("failed to scan epic status count: %w", err)
		}
		counts[status] = count
	}
	return counts, rows.Err()
}
