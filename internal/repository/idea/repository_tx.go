package idea

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// GetByKeyTx retrieves an idea by its key inside tx.
func (r *IdeaRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Idea, error) {
	if tx == nil {
		return nil, fmt.Errorf("get idea by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// GetByIDTx retrieves an idea by its ID inside tx.
func (r *IdeaRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Idea, error) {
	if tx == nil {
		return nil, fmt.Errorf("get idea by id: transaction is required")
	}
	return r.getByIDWithExec(ctx, tx, id)
}

// UpdateStatusTx updates only the status field of an idea inside tx.
func (r *IdeaRepository) UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status models.IdeaStatus) error {
	if tx == nil {
		return fmt.Errorf("update idea status: transaction is required")
	}
	result, err := tx.ExecContext(ctx, `UPDATE ideas SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return fmt.Errorf("failed to update idea status in transaction: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("idea not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	return nil
}

// UpdateStatusIfCurrentTx atomically updates idea status inside tx only when
// the current stored status still matches expectedStatus (case-insensitive).
func (r *IdeaRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedStatus, newStatus models.IdeaStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "ideas", id, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("conditionally update idea status in transaction: %w", err)
	}
	return updated, nil
}

func (r *IdeaRepository) getByIDWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64) (*models.Idea, error) {
	query := `
		SELECT id, key, title, description, created_date, priority, display_order,
		       notes, related_docs, dependencies, status, size, created_at, updated_at,
		       converted_to_type, converted_to_key, converted_at
		FROM ideas
		WHERE id = ?
	`
	idea := &models.Idea{}
	err := exec.QueryRowContext(ctx, query, id).Scan(
		&idea.ID, &idea.Key, &idea.Title, &idea.Description, &idea.CreatedDate,
		&idea.Priority, &idea.Order, &idea.Notes, &idea.RelatedDocs,
		&idea.Dependencies, &idea.Status, &idea.Size, &idea.CreatedAt, &idea.UpdatedAt,
		&idea.ConvertedToType, &idea.ConvertedToKey, &idea.ConvertedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("idea not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get idea: %w", err)
	}
	return idea, nil
}

func (r *IdeaRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Idea, error) {
	query := `
		SELECT id, key, title, description, created_date, priority, display_order,
		       notes, related_docs, dependencies, status, size, created_at, updated_at,
		       converted_to_type, converted_to_key, converted_at
		FROM ideas
		WHERE UPPER(key) = UPPER(?)
	`
	idea := &models.Idea{}
	err := exec.QueryRowContext(ctx, query, key).Scan(
		&idea.ID, &idea.Key, &idea.Title, &idea.Description, &idea.CreatedDate,
		&idea.Priority, &idea.Order, &idea.Notes, &idea.RelatedDocs,
		&idea.Dependencies, &idea.Status, &idea.Size, &idea.CreatedAt, &idea.UpdatedAt,
		&idea.ConvertedToType, &idea.ConvertedToKey, &idea.ConvertedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("idea not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get idea: %w", err)
	}
	return idea, nil
}
