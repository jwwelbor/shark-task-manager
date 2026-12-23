package feature

import (
	"context"
	"database/sql"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// ListByEpicAndStatus retrieves features filtered by both epic and status
func (r *FeatureRepository) ListByEpicAndStatus(ctx context.Context, epicID int64, status models.FeatureStatus) ([]*models.Feature, error) {
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE epic_id = ? AND status = ?
		ORDER BY execution_order NULLS LAST, created_at
	`

	rows, err := r.db.QueryContext(ctx, query, epicID, status)
	if err != nil {
		return nil, fmt.Errorf("failed to list features by epic and status: %w", err)
	}
	defer rows.Close()

	var features []*models.Feature
	for rows.Next() {
		feature := &models.Feature{}
		err := rows.Scan(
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
		if err != nil {
			return nil, fmt.Errorf("failed to scan feature: %w", err)
		}
		features = append(features, feature)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating features: %w", err)
	}

	return features, nil
}

// GetTaskCount returns the total number of tasks for a feature
func (r *FeatureRepository) GetTaskCount(ctx context.Context, featureID int64) (int, error) {
	query := `SELECT COUNT(*) FROM tasks WHERE feature_id = ?`

	var count int
	err := r.db.QueryRowContext(ctx, query, featureID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to get task count: %w", err)
	}

	return count, nil
}

// CreateIfNotExists creates feature only if it doesn't exist.
// Returns feature (existing or newly created) and whether it was created.
func (r *FeatureRepository) CreateIfNotExists(ctx context.Context, feature *models.Feature) (*models.Feature, bool, error) {
	// Start transaction to prevent race conditions
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, created, err := r.createIfNotExistsWithTx(ctx, tx, feature)
	if err != nil {
		return nil, false, err
	}

	if !created {
		// Feature already existed; no need to commit
		return result, false, nil
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return result, true, nil
}

// createIfNotExistsWithTx performs the create-if-not-exists operation within a
// caller-provided transaction. This allows the service layer to own the transaction
// boundary when this operation must be composed with other atomic operations.
func (r *FeatureRepository) createIfNotExistsWithTx(ctx context.Context, tx *sql.Tx, feature *models.Feature) (*models.Feature, bool, error) {
	// Check if feature already exists
	existing, err := r.GetByKey(ctx, feature.Key)
	if err == nil {
		// Feature exists, return it
		return existing, false, nil
	}

	// Feature doesn't exist, create it
	if err := feature.Validate(); err != nil {
		return nil, false, fmt.Errorf("validation failed: %w", err)
	}

	query := `
		INSERT INTO features (epic_id, key, title, description, status, progress_pct, execution_order)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`

	result, err := tx.ExecContext(ctx, query,
		feature.EpicID,
		feature.Key,
		feature.Title,
		feature.Description,
		feature.Status,
		feature.ProgressPct,
		feature.ExecutionOrder,
	)
	if err != nil {
		return nil, false, fmt.Errorf("failed to create feature: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return nil, false, fmt.Errorf("failed to get last insert id: %w", err)
	}

	feature.ID = id

	return feature, true, nil
}

// UpdateKey updates the key of a feature
func (r *FeatureRepository) UpdateKey(ctx context.Context, oldKey string, newKey string) error {
	// Validate new key doesn't already exist
	existing, err := r.GetByKey(ctx, newKey)
	if err == nil && existing != nil {
		return fmt.Errorf("feature with key %s already exists", newKey)
	}

	query := `
		UPDATE features
		SET key = ?, updated_at = CURRENT_TIMESTAMP
		WHERE key = ?
	`

	result, err := r.db.ExecContext(ctx, query, newKey, oldKey)
	if err != nil {
		return fmt.Errorf("update feature key: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found: %s: %w", oldKey, repoerr.ErrNotFound)
	}

	return nil
}

// ============================================================================
// Cascading Status Calculation Methods (E07-F14)
// ============================================================================

// GetTaskStatusBreakdown retrieves the count of tasks by status for a feature
// Used for deriving feature status from child tasks
func (r *FeatureRepository) GetTaskStatusBreakdown(ctx context.Context, featureID int64) (map[models.TaskStatus]int, error) {
	query := `
		SELECT status, COUNT(*) as count
		FROM tasks
		WHERE feature_id = ?
		GROUP BY status
	`

	rows, err := r.db.QueryContext(ctx, query, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get task status breakdown: %w", err)
	}
	defer rows.Close()

	counts := make(map[models.TaskStatus]int)
	for rows.Next() {
		var status models.TaskStatus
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

// GetTaskStatusBreakdownByKey retrieves the count of tasks by status for a feature by its key
func (r *FeatureRepository) GetTaskStatusBreakdownByKey(ctx context.Context, featureKey string) (map[models.TaskStatus]int, error) {
	feature, err := r.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, err
	}
	return r.GetTaskStatusBreakdown(ctx, feature.ID)
}

// SetStatusOverride enables or disables status override for a feature
// When override=true, automatic status calculation is disabled
func (r *FeatureRepository) SetStatusOverride(ctx context.Context, featureID int64, override bool) error {
	query := `UPDATE features SET status_override = ? WHERE id = ?`

	result, err := r.db.ExecContext(ctx, query, override, featureID)
	if err != nil {
		return fmt.Errorf("failed to set status override: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", featureID, repoerr.ErrNotFound)
	}

	return nil
}

// UpdateStatusIfNotOverridden updates the status only if status_override is false
// Returns true if the status was updated, false if skipped due to override
func (r *FeatureRepository) UpdateStatusIfNotOverridden(ctx context.Context, featureID int64, newStatus models.FeatureStatus) (bool, error) {
	query := `
		UPDATE features
		SET status = ?
		WHERE id = ? AND (status_override = 0 OR status_override IS NULL)
	`

	result, err := r.db.ExecContext(ctx, query, newStatus, featureID)
	if err != nil {
		return false, fmt.Errorf("failed to update status: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}

	return rows > 0, nil
}

// UpdateStatusIfNotOverriddenWithTx conditionally updates feature status inside tx.
func (r *FeatureRepository) UpdateStatusIfNotOverriddenWithTx(ctx context.Context, tx *sql.Tx, featureID int64, newStatus models.FeatureStatus) (bool, error) {
	result, err := tx.ExecContext(ctx, `
		UPDATE features SET status = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND (status_override = 0 OR status_override IS NULL)`, newStatus, featureID)
	if err != nil {
		return false, fmt.Errorf("failed to update status in transaction: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to get rows affected: %w", err)
	}
	return rows > 0, nil
}

// GetContextData retrieves the context data JSON string for a feature by its ID
func (r *FeatureRepository) GetContextData(ctx context.Context, featureID int64) (*string, error) {
	query := `SELECT context_data FROM features WHERE id = ?`
	var contextData *string
	err := r.db.QueryRowContext(ctx, query, featureID).Scan(&contextData)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("feature not found with id %d: %w", featureID, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get feature context data: %w", err)
	}
	return contextData, nil
}

// UpdateContextData updates the context data JSON string for a feature
func (r *FeatureRepository) UpdateContextData(ctx context.Context, featureID int64, contextData *string) error {
	return updateContextData(ctx, r.db, featureID, contextData)
}

// UpdateContextDataTx updates the context data JSON string inside tx.
func (r *FeatureRepository) UpdateContextDataTx(ctx context.Context, tx *sql.Tx, featureID int64, contextData *string) error {
	if tx == nil {
		return fmt.Errorf("update feature context data: transaction is required")
	}
	return updateContextData(ctx, tx, featureID, contextData)
}

func updateContextData(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, featureID int64, contextData *string) error {
	query := `UPDATE features SET context_data = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	result, err := db.ExecContext(ctx, query, contextData, featureID)
	if err != nil {
		return fmt.Errorf("failed to update feature context data: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", featureID, repoerr.ErrNotFound)
	}
	return nil
}

// UpdateStatus updates only the status field of a feature.
func (r *FeatureRepository) UpdateStatus(ctx context.Context, featureID int64, status models.FeatureStatus) (retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.UpdateStatus",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "features"),
			attribute.Int64("db.id", featureID),
			attribute.String("db.new_status", string(status)),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `UPDATE features SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	result, err := r.db.ExecContext(ctx, query, status, featureID)
	if err != nil {
		return fmt.Errorf("failed to update feature status: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", featureID, repoerr.ErrNotFound)
	}
	return nil
}
