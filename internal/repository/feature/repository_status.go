package feature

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
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// UpdateStatusIfCurrent atomically updates feature status only when the current
// stored status still matches expectedStatus (case-insensitive).
func (r *FeatureRepository) UpdateStatusIfCurrent(ctx context.Context, featureID int64, expectedStatus models.FeatureStatus, newStatus models.FeatureStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdate(ctx, r.db, "features", featureID, string(expectedStatus), string(newStatus), true)
	if err != nil {
		return false, fmt.Errorf("conditionally update feature status: %w", err)
	}
	return updated, nil
}

// UpdateStatusIfCurrentTx atomically updates feature status inside tx only when
// the stored status still matches expectedStatus.
func (r *FeatureRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, featureID int64, expectedStatus models.FeatureStatus, newStatus models.FeatureStatus) (bool, error) {
	if tx == nil {
		return false, fmt.Errorf("conditionally update feature status: transaction is required")
	}
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "features", featureID, string(expectedStatus), string(newStatus), true)
	if err != nil {
		return false, fmt.Errorf("conditionally update feature status in transaction: %w", err)
	}
	return updated, nil
}

// GetByIDTx retrieves a feature by its ID within an existing transaction.
// Provides snapshot isolation for cascade idempotency checks (REQ-F-008):
// reading the entity inside the cascade transaction ensures the in-tx re-fetch
// reflects the most-recent committed state at the moment the transaction started.
func (r *FeatureRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Feature, error) {
	if tx == nil {
		return nil, fmt.Errorf("get feature by id in transaction: transaction is required")
	}
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE id = ?
	`

	feature := &models.Feature{}
	err := tx.QueryRowContext(ctx, query, id).Scan(
		&feature.ID,
		&feature.EpicID,
		&feature.Key,
		&feature.Title,
		&feature.Slug,
		&feature.Description,
		&feature.Status,
		&feature.StatusOverride,
		&feature.ProgressPct,
		&feature.ExecutionOrder,
		&feature.FilePath,
		&feature.ContextData,
		&feature.Size,
		&feature.CreatedAt,
		&feature.UpdatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("feature not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get feature by id in transaction: %w", err)
	}

	return feature, nil
}

// UpdateStatusTx updates a feature's status inside an existing transaction.
// Mirrors UpdateStatus() but accepts *sql.Tx so the cascade can own the transaction
// and roll back atomically across feature + epic updates.
// The agent and notes parameters are accepted for interface symmetry but are not
// written to the features table (which has no agent/notes columns); they are
// intended for caller use when writing accompanying history rows.
func (r *FeatureRepository) UpdateStatusTx(
	ctx context.Context,
	tx *sql.Tx,
	id int64,
	status string,
	_ *string, // agent — reserved for interface symmetry, not persisted to features table
	_ *string, // notes — reserved for interface symmetry, not persisted to features table
) error {
	if tx == nil {
		return fmt.Errorf("update feature status in transaction: transaction is required")
	}
	query := `UPDATE features SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	result, err := tx.ExecContext(ctx, query, status, id)
	if err != nil {
		return fmt.Errorf("failed to update feature status in transaction: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	return nil
}

// CascadeStatusToTasks updates the status of all child tasks to match a target task status
// Used when --force is specified to override workflow validation
func (r *FeatureRepository) CascadeStatusToTasks(ctx context.Context, featureID int64, targetTaskStatus models.TaskStatus) error {
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.CascadeStatusToTasksWithTx(ctx, tx, featureID, targetTaskStatus); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit task status cascade: %w", err)
	}

	return nil
}

// CascadeStatusToTasksWithTx updates child task statuses and history inside tx.
func (r *FeatureRepository) CascadeStatusToTasksWithTx(ctx context.Context, tx *sql.Tx, featureID int64, targetTaskStatus models.TaskStatus) error {
	setCompletedAt := targetTaskStatus == models.TaskStatus("completed")
	return r.cascadeStatusToTasksWithTx(ctx, tx, featureID, targetTaskStatus, []models.TaskStatus{targetTaskStatus}, setCompletedAt, -1)
}

// CompleteTasks updates all child tasks not already in skipStatuses to
// targetTaskStatus, stamping completed_at when unset.
func (r *FeatureRepository) CompleteTasks(ctx context.Context, featureID int64, targetTaskStatus models.TaskStatus, skipStatuses []models.TaskStatus) error {
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.CompleteTasksWithTx(ctx, tx, featureID, targetTaskStatus, skipStatuses); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit task completion cascade: %w", err)
	}
	return nil
}

// CompleteTasksWithTx completes child tasks inside tx, preserving skipStatuses
// and stamping completed_at when unset.
func (r *FeatureRepository) CompleteTasksWithTx(ctx context.Context, tx *sql.Tx, featureID int64, targetTaskStatus models.TaskStatus, skipStatuses []models.TaskStatus) error {
	return r.cascadeStatusToTasksWithTx(ctx, tx, featureID, targetTaskStatus, skipStatuses, true, -1)
}

// CascadeStatusToTasksObservedWithTx rejects a mutation that does not update
// the transaction-visible affected set selected by the service.
func (r *FeatureRepository) CascadeStatusToTasksObservedWithTx(ctx context.Context, tx *sql.Tx, featureID int64, targetTaskStatus models.TaskStatus, skipStatuses []models.TaskStatus, expectedCount int) error {
	return r.cascadeStatusToTasksWithTx(ctx, tx, featureID, targetTaskStatus, skipStatuses, true, expectedCount)
}

func buildFeatureStatusNotInClause(target models.TaskStatus, skipStatuses []models.TaskStatus) (string, []interface{}) {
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

func (r *FeatureRepository) cascadeStatusToTasksWithTx(ctx context.Context, tx *sql.Tx, featureID int64, targetTaskStatus models.TaskStatus, skipStatuses []models.TaskStatus, setCompletedAt bool, expectedCount int) error {
	notInClause, skipArgs := buildFeatureStatusNotInClause(targetTaskStatus, skipStatuses)
	historyQuery := `
		INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at)
		SELECT 'task', id, status, ?, ?, ?, ?, ?
		FROM tasks
		WHERE feature_id = ? AND ` + notInClause
	historyArgs := append([]interface{}{targetTaskStatus, "shark-cli", "Force-completed via feature cascade", true, dbconn.FormatTime(time.Now()), featureID}, skipArgs...)
	if _, err := tx.ExecContext(ctx, historyQuery, historyArgs...); err != nil {
		return fmt.Errorf("failed to create cascade task history: %w", err)
	}

	query := `UPDATE tasks SET status = ?`
	args := []interface{}{targetTaskStatus}
	if setCompletedAt {
		query += `, completed_at = COALESCE(completed_at, CURRENT_TIMESTAMP)`
	}
	query += ` WHERE feature_id = ? AND ` + notInClause
	args = append(args, featureID)
	args = append(args, skipArgs...)

	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to cascade status to tasks: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if expectedCount >= 0 && rows != int64(expectedCount) {
		return fmt.Errorf("feature completion task set changed: expected %d updates, got %d", expectedCount, rows)
	}
	return nil
}

// FeatureDisplayDataRaw holds the raw JSON strings from the feature_display_data view.
// The service layer is responsible for unmarshaling these into domain types.
type FeatureDisplayDataRaw struct {
	TasksJSON         string
	TaskBreakdownJSON string
	DocumentsJSON     string
	NotesJSON         string
}

// GetFeatureDisplayDataRaw fetches all display data for a feature in a single query
// using the feature_display_data view. Returns raw JSON strings that the service
// layer unmarshals into domain types.
func (r *FeatureRepository) GetFeatureDisplayDataRaw(ctx context.Context, featureID int64) (*FeatureDisplayDataRaw, error) {
	query := `SELECT tasks_json, task_breakdown_json, documents_json, notes_json
		FROM feature_display_data WHERE id = ?`

	raw := &FeatureDisplayDataRaw{}
	err := r.db.QueryRowContext(ctx, query, featureID).Scan(
		&raw.TasksJSON,
		&raw.TaskBreakdownJSON,
		&raw.DocumentsJSON,
		&raw.NotesJSON,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query feature_display_data for feature %d: %w", featureID, err)
	}

	return raw, nil
}

// CountByStatus returns feature counts grouped by status.
// GetRecent returns the most recently created features, ordered by created_at DESC.
// limit must be positive; the caller (service) is responsible for bounds-checking.
// Returns an empty (non-nil) slice if no rows exist.
func (r *FeatureRepository) GetRecent(ctx context.Context, limit int) (_ []*models.Feature, retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.GetRecent",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "features"),
			attribute.Int("db.limit", limit),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		ORDER BY created_at DESC
		LIMIT ?
	`

	rows, err := r.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get recent features: %w", err)
	}
	defer rows.Close()

	features := []*models.Feature{}
	for rows.Next() {
		f := &models.Feature{}
		err := rows.Scan(featureScanTargets(f)...)
		if err != nil {
			return nil, fmt.Errorf("failed to scan feature: %w", err)
		}
		features = append(features, f)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating features: %w", err)
	}

	return features, nil
}

func (r *FeatureRepository) CountByStatus(ctx context.Context) (map[string]int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM features GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("failed to count features by status: %w", err)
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
	return counts, rows.Err()
}
