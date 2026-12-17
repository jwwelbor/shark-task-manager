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
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
	"github.com/jwwelbor/shark-task-manager/internal/slug"
)

var tracer = repoutil.NewTracer("internal/repository/feature")

// FeatureRepository handles CRUD operations for features
type FeatureRepository struct {
	db *dbconn.DB
}

type featureInsertExecutor interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

// NewFeatureRepository creates a new FeatureRepository
func NewFeatureRepository(db *dbconn.DB) *FeatureRepository {
	return &FeatureRepository{db: db}
}

// Create creates a new feature
func (r *FeatureRepository) Create(ctx context.Context, feature *models.Feature) (retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.Create",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "INSERT"),
			attribute.String("db.table", "features"),
			attribute.String("db.key", feature.Key),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	if err := feature.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// Generate slug from title
	generatedSlug := slug.Generate(feature.Title)
	feature.Slug = &generatedSlug

	return insertFeature(ctx, r.db, feature)
}

// CreateWithTx creates a feature inside a caller-owned transaction.
func (r *FeatureRepository) CreateWithTx(ctx context.Context, tx *sql.Tx, feature *models.Feature) error {
	if tx == nil {
		return fmt.Errorf("transaction is required")
	}
	if err := feature.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	if feature.Slug == nil {
		generatedSlug := slug.Generate(feature.Title)
		feature.Slug = &generatedSlug
	}
	return insertFeature(ctx, tx, feature)
}

func insertFeature(ctx context.Context, executor featureInsertExecutor, feature *models.Feature) error {
	result, err := executor.ExecContext(ctx, `
		INSERT INTO features (epic_id, key, title, slug, description, status, status_override, progress_pct, execution_order, file_path, context_data, size)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		feature.EpicID, feature.Key, feature.Title, feature.Slug, feature.Description,
		feature.Status, feature.StatusOverride, feature.ProgressPct, feature.ExecutionOrder,
		feature.FilePath, feature.ContextData, feature.Size,
	)
	if err != nil {
		return fmt.Errorf("failed to create feature: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}
	feature.ID = id
	return nil
}

// GetByID retrieves a feature by its ID
func (r *FeatureRepository) GetByID(ctx context.Context, id int64) (_ *models.Feature, retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.GetByID",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "features"),
			attribute.Int64("db.id", id),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE id = ?
	`

	feature := &models.Feature{}
	err := r.db.QueryRowContext(ctx, query, id).Scan(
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
		return nil, fmt.Errorf("failed to get feature: %w", err)
	}

	return feature, nil
}

// GetByKey retrieves a feature by its key with support for multiple key formats:
// - Full key: "E07-F11"
// - Numeric key: "F11" or "f11"
// - Slugged key: "F11-slug-name" or "f11-slug-name"
// - Full key with slug: "E07-F11-slug-name"
//
// The method tries lookups in this order:
// 1. Exact match on key column
// 2. Pattern match for numeric key (key LIKE '%F11')
// 3. Pattern match for slugged key (key || '-' || slug matches input)
func (r *FeatureRepository) GetByKey(ctx context.Context, key string) (_ *models.Feature, retErr error) {
	ctx, span := tracer.Start(ctx, "FeatureRepository.GetByKey",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "features"),
			attribute.String("db.key", key),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	return r.getByKeyWithExec(ctx, r.db, key)
}

// GetByKeyTx retrieves a feature by its key inside tx.
func (r *FeatureRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Feature, error) {
	if tx == nil {
		return nil, fmt.Errorf("get feature by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

func (r *FeatureRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Feature, error) {
	// Normalize key to uppercase for comparison
	normalizedKey := strings.ToUpper(key)

	// Try 1: Exact match on key column
	feature, err := r.getByExactKeyWithExec(ctx, exec, normalizedKey)
	if err == nil {
		return feature, nil
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to get feature by exact key: %w", err)
	}

	// Try 2: Numeric key pattern (F11, f11) -> match features with key ending in -F11
	if strings.HasPrefix(normalizedKey, "F") && repoutil.IsNumeric(strings.TrimPrefix(normalizedKey, "F")) {
		feature, err = r.getByNumericKeyWithExec(ctx, exec, normalizedKey)
		if err == nil {
			return feature, nil
		}
		if err != sql.ErrNoRows {
			return nil, fmt.Errorf("failed to get feature by numeric key: %w", err)
		}
	}

	// Try 3: Slugged key pattern (F11-slug-name or E07-F11-slug-name)
	// Extract the numeric part and slug, then match against key and slug columns
	if !isValidFeatureSlugSelector(normalizedKey) {
		return nil, sql.ErrNoRows
	}
	feature, err = r.getBySluggedKeyWithExec(ctx, exec, normalizedKey)
	if err == nil {
		return feature, nil
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to get feature by slugged key: %w", err)
	}

	// No match found
	return nil, sql.ErrNoRows
}

// ResolveDocumentUnlinkKey resolves a feature selector for related-docs delete.
// Unlike GetByKey's compatibility lookup, shorthand selectors must be unique
// before the document service lists or removes any links.
func (r *FeatureRepository) ResolveDocumentUnlinkKey(ctx context.Context, key string) (*models.Feature, error) {
	if ctx == nil {
		return nil, errors.New("resolve feature for document unlink: context is required")
	}
	parts := strings.Split(strings.ToUpper(strings.TrimSpace(key)), "-")
	if strings.HasPrefix(parts[0], "E") {
		return r.resolveQualifiedUnlinkSelector(ctx, parts)
	}
	if strings.HasPrefix(parts[0], "F") {
		return r.resolveShorthandUnlinkSelector(ctx, key, parts)
	}
	feature, err := r.GetByKey(ctx, key)
	return feature, mapFeatureLookupError(err)
}

func (r *FeatureRepository) resolveQualifiedUnlinkSelector(ctx context.Context, parts []string) (*models.Feature, error) {
	if len(parts) < 2 || !isNumericFeaturePart(parts[0], "E") || !isNumericFeaturePart(parts[1], "F") {
		return nil, mapFeatureLookupError(sql.ErrNoRows)
	}
	featureKey := strings.Join(parts[:2], "-")
	if len(parts) == 2 || (len(parts) == 3 && repoutil.IsNumeric(parts[2])) {
		feature, err := r.getByExactKey(ctx, featureKey)
		return feature, mapFeatureLookupError(err)
	}
	suffix := strings.Join(parts[2:], "-")
	if suffix == "" {
		return nil, mapFeatureLookupError(sql.ErrNoRows)
	}
	feature, err := r.getByExactKeyAndSlug(ctx, featureKey, strings.ToLower(suffix))
	return feature, mapFeatureLookupError(err)
}

func (r *FeatureRepository) resolveShorthandUnlinkSelector(ctx context.Context, key string, parts []string) (*models.Feature, error) {
	if !isNumericFeaturePart(parts[0], "F") {
		return nil, mapFeatureLookupError(sql.ErrNoRows)
	}
	if len(parts) == 1 {
		return r.findUniqueFeatureForUnlink(ctx, key, "%-"+parts[0], "")
	}
	suffix := strings.Join(parts[1:], "-")
	if suffix == "" || repoutil.IsNumeric(suffix) {
		return nil, mapFeatureLookupError(sql.ErrNoRows)
	}
	return r.findUniqueFeatureForUnlink(ctx, key, "%-"+parts[0], strings.ToLower(suffix))
}

func isNumericFeaturePart(part, prefix string) bool {
	return strings.HasPrefix(part, prefix) && repoutil.IsNumeric(strings.TrimPrefix(part, prefix))
}

func isValidFeatureSlugSelector(key string) bool {
	parts := strings.Split(key, "-")
	if len(parts) < 2 {
		return false
	}
	if strings.HasPrefix(parts[0], "E") {
		return len(parts) >= 3 && isNumericFeaturePart(parts[0], "E") && isNumericFeaturePart(parts[1], "F")
	}
	return strings.HasPrefix(parts[0], "F") && isNumericFeaturePart(parts[0], "F") && strings.Join(parts[1:], "-") != ""
}

func (r *FeatureRepository) getByExactKeyAndSlug(ctx context.Context, key, slug string) (*models.Feature, error) {
	query := `SELECT id, epic_id, key, title, slug, description, status,
	 COALESCE(status_override, 0), progress_pct, execution_order, file_path,
	 context_data, size, created_at, updated_at FROM features WHERE key = ? AND slug = ?`
	feature := &models.Feature{}
	err := r.db.QueryRowContext(ctx, query, key, slug).Scan(
		&feature.ID, &feature.EpicID, &feature.Key, &feature.Title, &feature.Slug,
		&feature.Description, &feature.Status, &feature.StatusOverride, &feature.ProgressPct,
		&feature.ExecutionOrder, &feature.FilePath, &feature.ContextData, &feature.Size,
		&feature.CreatedAt, &feature.UpdatedAt,
	)
	return feature, err
}

func mapFeatureLookupError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("feature not found: %w", repoerr.ErrNotFound)
	}
	return err
}

func (r *FeatureRepository) findUniqueFeatureForUnlink(ctx context.Context, selector, keyPattern, slugValue string) (*models.Feature, error) {
	query := `SELECT id, epic_id, key, title, slug, description, status,
	 COALESCE(status_override, 0), progress_pct, execution_order, file_path,
	 context_data, size, created_at, updated_at FROM features WHERE key LIKE ?`
	args := []interface{}{keyPattern}
	if slugValue != "" {
		query += ` AND slug = ?`
		args = append(args, slugValue)
	}
	query += ` LIMIT 2`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve feature for document unlink: %w", err)
	}
	defer rows.Close()
	var found *models.Feature
	for rows.Next() {
		feature := &models.Feature{}
		if err := rows.Scan(&feature.ID, &feature.EpicID, &feature.Key, &feature.Title, &feature.Slug,
			&feature.Description, &feature.Status, &feature.StatusOverride, &feature.ProgressPct,
			&feature.ExecutionOrder, &feature.FilePath, &feature.ContextData, &feature.Size,
			&feature.CreatedAt, &feature.UpdatedAt); err != nil {
			return nil, fmt.Errorf("failed to resolve feature for document unlink: %w", err)
		}
		if found != nil {
			return nil, fmt.Errorf("%w: %q; use a fully qualified feature key", repoerr.ErrAmbiguousKey, selector)
		}
		found = feature
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to resolve feature for document unlink: %w", err)
	}
	if found == nil {
		return nil, fmt.Errorf("feature not found: %w", repoerr.ErrNotFound)
	}
	return found, nil
}

// getByExactKey performs exact match lookup on the key column
func (r *FeatureRepository) getByExactKey(ctx context.Context, key string) (*models.Feature, error) {
	return r.getByExactKeyWithExec(ctx, r.db, key)
}

func (r *FeatureRepository) getByExactKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Feature, error) {
	query := `
		SELECT id, epic_id, key, title, slug, description, status, COALESCE(status_override, 0) as status_override, progress_pct,
		       execution_order, file_path, context_data, size, created_at, updated_at
		FROM features
		WHERE key = ?
	`

	feature := &models.Feature{}
	err := exec.QueryRowContext(ctx, query, key).Scan(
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
