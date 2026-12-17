package epic

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// GetByKeyTx retrieves an epic by its numeric or slugged key inside tx.
func (r *EpicRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Epic, error) {
	if tx == nil {
		return nil, fmt.Errorf("get epic by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// UpdateStatusIfCurrentTx atomically updates epic status inside tx only when
// the current stored status still matches expectedStatus (case-insensitive).
func (r *EpicRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, epicID int64, expectedStatus, newStatus models.EpicStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "epics", epicID, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("failed to conditionally update epic status in transaction: %w", err)
	}
	return updated, nil
}

func (r *EpicRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Epic, error) {
	query := `
		SELECT id, key, title, description, status, priority, business_value,
		       slug, file_path, context_data, size, created_at, updated_at
		FROM epics
		WHERE key = ?
	`

	epic := &models.Epic{}
	err := exec.QueryRowContext(ctx, query, key).Scan(
		&epic.ID, &epic.Key, &epic.Title, &epic.Description, &epic.Status,
		&epic.Priority, &epic.BusinessValue, &epic.Slug, &epic.FilePath,
		&epic.ContextData, &epic.Size, &epic.CreatedAt, &epic.UpdatedAt,
	)
	if err == nil {
		return epic, nil
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to get epic: %w", err)
	}

	if !repoutil.ContainsHyphen(key) {
		return nil, sql.ErrNoRows
	}
	numericKey, slugVal, ok := repoutil.SplitAtFirstHyphen(key)
	if !ok || slugVal == "" {
		return nil, sql.ErrNoRows
	}

	slugQuery := `
		SELECT id, key, title, description, status, priority, business_value,
		       slug, file_path, context_data, size, created_at, updated_at
		FROM epics
		WHERE key = ? AND slug = ?
	`
	err = exec.QueryRowContext(ctx, slugQuery, numericKey, slugVal).Scan(
		&epic.ID, &epic.Key, &epic.Title, &epic.Description, &epic.Status,
		&epic.Priority, &epic.BusinessValue, &epic.Slug, &epic.FilePath,
		&epic.ContextData, &epic.Size, &epic.CreatedAt, &epic.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get epic by slug: %w", err)
	}
	return epic, nil
}
