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

// UpdateWithTx updates a feature inside a caller-owned transaction while
// preserving execution-order resequencing unless skipResequence is true.
func (r *FeatureRepository) UpdateWithTx(ctx context.Context, tx *sql.Tx, feature *models.Feature, skipResequence bool) error {
	if tx == nil {
		return fmt.Errorf("transaction is required")
	}
	if err := feature.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	needsCascade := false
	if !skipResequence && feature.ExecutionOrder != nil {
		oldFeature, err := r.GetByIDTx(ctx, tx, feature.ID)
		if err != nil {
			return fmt.Errorf("failed to get old feature: %w", err)
		}
		needsCascade = oldFeature.ExecutionOrder == nil || *oldFeature.ExecutionOrder != *feature.ExecutionOrder
	}
	return r.updateWithTx(ctx, tx, feature, needsCascade)
}

// updateRowDirect performs a single-row feature UPDATE outside any transaction.
// Used by the --parallel update path (forceSkipCascade=true) where no sibling
// cascade is needed and atomicity across multiple rows is irrelevant. See
// TD-008 for the rationale.
func (r *FeatureRepository) updateRowDirect(ctx context.Context, feature *models.Feature) error {
	query := `
		UPDATE features
		SET title = ?, description = ?, status = ?, progress_pct = ?, execution_order = ?, file_path = ?, size = ?
		WHERE id = ?
	`

	result, err := r.db.ExecContext(ctx, query,
		feature.Title,
		feature.Description,
		feature.Status,
		feature.ProgressPct,
		feature.ExecutionOrder,
		feature.FilePath,
		feature.Size,
		feature.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update feature: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", feature.ID, repoerr.ErrNotFound)
	}

	return nil
}

// updateWithTx performs the feature update within a caller-provided transaction.
// The needsCascade flag indicates whether execution_order cascade is required.
// Validation must be performed by the caller before invoking this method.
func (r *FeatureRepository) updateWithTx(ctx context.Context, tx *sql.Tx, feature *models.Feature, needsCascade bool) error {
	if needsCascade {
		return r.updateFeatureWithCascade(ctx, tx, feature)
	}
	return r.updateFeatureWithoutCascade(ctx, tx, feature)
}

func (r *FeatureRepository) updateFeatureWithCascade(ctx context.Context, tx *sql.Tx, feature *models.Feature) error {
	// Get all features in the same epic (before any updates)
	allFeatures, err := r.listByEpicInTx(ctx, tx, feature.EpicID)
	if err != nil {
		return fmt.Errorf("failed to list features for cascade: %w", err)
	}

	// Convert to repoutil.OrderedItem format
	var items []repoutil.OrderedItem
	for _, f := range allFeatures {
		items = append(items, repoutil.OrderedItem{
			ID:             f.ID,
			ExecutionOrder: f.ExecutionOrder,
		})
	}

	// Resequence
	resequenced := repoutil.ResequenceOrders(items, feature.ID, feature.ExecutionOrder)

	// Update ALL features with new orders
	updateQuery := "UPDATE features SET execution_order = ? WHERE id = ?"
	for _, item := range resequenced {
		_, err := tx.ExecContext(ctx, updateQuery, item.ExecutionOrder, item.ID)
		if err != nil {
			return fmt.Errorf("failed to cascade update order for feature %d: %w", item.ID, err)
		}
	}

	// Now update the main feature's other fields (execution_order already updated above)
	query := `
		UPDATE features
		SET title = ?, description = ?, status = ?, progress_pct = ?, file_path = ?, size = ?
		WHERE id = ?
	`

	result, err := tx.ExecContext(ctx, query,
		feature.Title,
		feature.Description,
		feature.Status,
		feature.ProgressPct,
		feature.FilePath,
		feature.Size,
		feature.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update feature: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", feature.ID, repoerr.ErrNotFound)
	}
	return nil
}

func (r *FeatureRepository) updateFeatureWithoutCascade(ctx context.Context, tx *sql.Tx, feature *models.Feature) error {
	// No cascade needed, just update the feature normally
	query := `
		UPDATE features
		SET title = ?, description = ?, status = ?, progress_pct = ?, execution_order = ?, file_path = ?, size = ?
		WHERE id = ?
	`

	result, err := tx.ExecContext(ctx, query,
		feature.Title,
		feature.Description,
		feature.Status,
		feature.ProgressPct,
		feature.ExecutionOrder,
		feature.FilePath,
		feature.Size,
		feature.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update feature: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found with id %d: %w", feature.ID, repoerr.ErrNotFound)
	}
	return nil
}

// listByEpicInTx lists features by epic within a transaction
func (r *FeatureRepository) listByEpicInTx(ctx context.Context, tx *sql.Tx, epicID int64) ([]*models.Feature, error) {
	query := `
		SELECT id, epic_id, key, title, slug, description, status, progress_pct, execution_order,
		       file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE epic_id = ?
		ORDER BY execution_order ASC
	`

	rows, err := tx.QueryContext(ctx, query, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to query features: %w", err)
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

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating features: %w", err)
	}

	return features, nil
}

// Delete deletes a feature (and all its tasks via CASCADE)
func (r *FeatureRepository) Delete(ctx context.Context, id int64) (retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.Delete",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "DELETE"),
			attribute.String("db.table", "features"),
			attribute.Int64("db.id", id),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := "DELETE FROM features WHERE id = ?"

	result, err := r.db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete feature: %w", err)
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

// DeleteWithTx deletes a feature and its dependent tasks in a caller-owned transaction.
func (r *FeatureRepository) DeleteWithTx(ctx context.Context, tx *sql.Tx, id int64) error {
	if tx == nil {
		return fmt.Errorf("transaction is required")
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM features WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to delete feature: %w", err)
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

// UpdateFilePath updates or clears the file path for a feature
func (r *FeatureRepository) UpdateFilePath(ctx context.Context, featureKey string, newFilePath *string) error {
	query := `
		UPDATE features
		SET file_path = ?, updated_at = CURRENT_TIMESTAMP
		WHERE key = ?
	`

	result, err := r.db.ExecContext(ctx, query, newFilePath, featureKey)
	if err != nil {
		return fmt.Errorf("update feature file path: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("feature not found: %s: %w", featureKey, repoerr.ErrNotFound)
	}

	return nil
}

// ListByStatus retrieves all features with a specific status
func (r *FeatureRepository) ListByStatus(ctx context.Context, status models.FeatureStatus) ([]*models.Feature, error) {
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE status = ?
		ORDER BY execution_order NULLS LAST, created_at
	`

	rows, err := r.db.QueryContext(ctx, query, status)
	if err != nil {
		return nil, fmt.Errorf("failed to list features by status: %w", err)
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
