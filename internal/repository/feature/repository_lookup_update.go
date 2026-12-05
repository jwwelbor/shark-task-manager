package feature

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// getByNumericKey matches features where the key ends with the numeric part
// Example: "F11" matches "E07-F11", "E05-F11", etc.
func (r *FeatureRepository) getByNumericKey(ctx context.Context, numericKey string) (*models.Feature, error) {
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE key LIKE ?
	`

	// Match pattern: any epic prefix followed by the numeric key
	// E.g., "F11" -> "%F11" which matches "E07-F11", "E99-F11", etc.
	pattern := "%-" + numericKey

	feature := &models.Feature{}
	err := r.db.QueryRowContext(ctx, query, pattern).Scan(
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

	return feature, err
}

// getBySluggedKey matches features by parsing slugged key formats
// Formats: "F11-slug-name", "f11-slug-name", "E07-F11-slug-name"
func (r *FeatureRepository) getBySluggedKey(ctx context.Context, sluggedKey string) (*models.Feature, error) {
	// Parse slugged key to extract numeric part and slug
	// Possible formats:
	// - F11-user-auth-feature
	// - E07-F11-user-auth-feature

	parts := strings.Split(sluggedKey, "-")
	if len(parts) < 2 {
		return nil, sql.ErrNoRows
	}

	var numericPart string
	var slugPart string

	// Check if first part is epic (E##) or feature (F##)
	if strings.HasPrefix(parts[0], "E") && len(parts) >= 3 {
		// Format: E07-F11-slug-name
		numericPart = parts[1]                  // F11
		slugPart = strings.Join(parts[2:], "-") // slug-name

		// If the slug part is purely numeric (e.g., "015"), this is a task key format
		// like "E15-F11-015". Look up the parent feature instead of treating it as a slug.
		if repoutil.IsNumeric(slugPart) {
			featureKey := parts[0] + "-" + numericPart // e.g., "E15-F11"
			return r.getByExactKey(ctx, featureKey)
		}
	} else if strings.HasPrefix(parts[0], "F") {
		// Format: F11-slug-name
		numericPart = parts[0]                  // F11
		slugPart = strings.Join(parts[1:], "-") // slug-name
	} else {
		return nil, sql.ErrNoRows
	}

	// Qualified keys must bind both the complete parent key and slug. Shorthand
	// keys keep their historical single-row resolution for non-delete callers.
	keyPredicate := "key LIKE ?"
	pattern := "%-" + numericPart
	if strings.HasPrefix(sluggedKey, "E") {
		keyPredicate = "key = ?"
		parts := strings.Split(sluggedKey, "-")
		pattern = strings.Join(parts[:2], "-")
	}
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE ` + keyPredicate + ` AND slug = ?
	`
	slugLower := strings.ToLower(slugPart)

	feature := &models.Feature{}
	err := r.db.QueryRowContext(ctx, query, pattern, slugLower).Scan(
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

	return feature, err
}

// GetByFilePath retrieves a feature by its file path for collision detection
func (r *FeatureRepository) GetByFilePath(ctx context.Context, filePath string) (*models.Feature, error) {
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE file_path = ?
	`

	feature := &models.Feature{}
	err := r.db.QueryRowContext(ctx, query, filePath).Scan(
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
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // Not found is not an error
		}
		return nil, fmt.Errorf("get feature by file path: %w", err)
	}

	return feature, nil
}

// ListByEpic retrieves all features for an epic
func (r *FeatureRepository) ListByEpic(ctx context.Context, epicID int64) (_ []*models.Feature, retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.ListByEpic",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "features"),
			attribute.Int64("db.epic_id", epicID),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE epic_id = ?
		ORDER BY execution_order NULLS LAST, created_at
	`

	rows, err := r.db.QueryContext(ctx, query, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to list features: %w", err)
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

// List retrieves all features
func (r *FeatureRepository) List(ctx context.Context) (_ []*models.Feature, retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.List",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "features"),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		ORDER BY execution_order NULLS LAST, created_at
	`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list features: %w", err)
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

// BeginTx starts a new database transaction for use by the service layer.
// Services own transaction boundaries per Standard 8; repositories participate
// in service-owned transactions by accepting *sql.Tx parameters.
func (r *FeatureRepository) BeginTx(ctx context.Context) (*sql.Tx, error) {
	return r.db.BeginTxContext(ctx)
}

// Update updates an existing feature.
// It starts an internal transaction to handle execution_order cascade atomically.
// For service-owned transactions, use UpdateWithTx directly after calling BeginTx.
func (r *FeatureRepository) Update(ctx context.Context, feature *models.Feature) (retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.Update",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "features"),
			attribute.String("db.key", feature.Key),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	return r.updateInternal(ctx, feature, false)
}

// UpdateNoResequence updates a feature without cascading execution_order changes
// to siblings. Used to preserve intentional duplicate-order groups (parallel
// work) when callers re-assign a feature's order via
// `shark feature update --parallel`. Equivalent to Update in every other respect.
func (r *FeatureRepository) UpdateNoResequence(ctx context.Context, feature *models.Feature) (retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.UpdateNoResequence",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "features"),
			attribute.String("db.key", feature.Key),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	return r.updateInternal(ctx, feature, true)
}

// updateInternal performs the feature update. When forceSkipCascade is true the
// execution_order resequence is suppressed regardless of whether the order has
// actually changed.
//
// In the skip-cascade path (TD-008), no transaction is opened — the operation
// is a single non-cascading row update, so BEGIN/COMMIT add latency
// (meaningful on Turso, negligible on local SQLite) without any atomicity
// benefit.
func (r *FeatureRepository) updateInternal(ctx context.Context, feature *models.Feature, forceSkipCascade bool) error {
	if err := feature.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// Skip-cascade fast path: single-row UPDATE, no transaction. Used by
	// UpdateNoResequence (--parallel renumber).
	if forceSkipCascade {
		return r.updateRowDirect(ctx, feature)
	}

	// Check if execution_order is being changed - if so, cascade to other features.
	var needsCascade bool
	if feature.ExecutionOrder != nil {
		oldFeature, err := r.GetByID(ctx, feature.ID)
		if err != nil {
			return fmt.Errorf("failed to get old feature: %w", err)
		}

		// Check if order actually changed
		needsCascade = (oldFeature.ExecutionOrder == nil) ||
			(oldFeature.ExecutionOrder != nil && *oldFeature.ExecutionOrder != *feature.ExecutionOrder)
	}

	// Start transaction for cascade updates
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.updateWithTx(ctx, tx, feature, needsCascade); err != nil {
		return err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}
