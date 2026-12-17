package bug

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// GetByKeyTx retrieves a bug by its key (case-insensitive) inside tx.
func (r *BugRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Bug, error) {
	if tx == nil {
		return nil, fmt.Errorf("get bug by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// GetByIDTx retrieves a bug by its database ID inside tx.
func (r *BugRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Bug, error) {
	if tx == nil {
		return nil, fmt.Errorf("get bug by id: transaction is required")
	}
	return r.getByIDWithExec(ctx, tx, id)
}

// UpdateStatusTx updates only the status field of a bug inside tx.
func (r *BugRepository) UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status models.BugStatus) error {
	if tx == nil {
		return fmt.Errorf("update bug status: transaction is required")
	}
	return r.updateStatusWithExec(ctx, tx, id, status)
}

// UpdateStatusIfCurrentTx atomically updates bug status inside tx only when
// the current stored status still matches expectedStatus (case-insensitive).
func (r *BugRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedStatus, newStatus models.BugStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "bugs", id, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("conditionally update bug status in transaction: %w", err)
	}
	return updated, nil
}

func (r *BugRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Bug, error) {
	query := fmt.Sprintf(`SELECT %s FROM bugs WHERE UPPER(key) = UPPER(?)`, bugSelectColumns)
	bug, err := scanBug(exec.QueryRowContext(ctx, query, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("bug not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get bug: %w", err)
	}
	return bug, nil
}

func (r *BugRepository) getByIDWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64) (*models.Bug, error) {
	query := fmt.Sprintf(`SELECT %s FROM bugs WHERE id = ?`, bugSelectColumns)
	bug, err := scanBug(exec.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("bug not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get bug: %w", err)
	}
	return bug, nil
}

func (r *BugRepository) updateStatusWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64, status models.BugStatus) error {
	result, err := exec.ExecContext(ctx, `UPDATE bugs SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return fmt.Errorf("failed to update bug status: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("bug not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	return nil
}
