package changecard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// GetByKeyTx retrieves a change-card by its key inside tx.
func (r *ChangeCardRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.ChangeCard, error) {
	if tx == nil {
		return nil, fmt.Errorf("get change-card by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// GetByIDTx retrieves a change-card by its database ID inside tx.
func (r *ChangeCardRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.ChangeCard, error) {
	if tx == nil {
		return nil, fmt.Errorf("get change-card by id: transaction is required")
	}
	return r.getByIDWithExec(ctx, tx, id)
}

// UpdateStatusTx updates only the status of a change-card inside tx.
func (r *ChangeCardRepository) UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status models.ChangeCardStatus) error {
	if tx == nil {
		return fmt.Errorf("update change-card status: transaction is required")
	}
	return r.updateStatusWithExec(ctx, tx, id, status)
}

// UpdateStatusIfCurrentTx atomically updates change-card status inside tx only
// when the current stored status still matches expectedStatus (case-insensitive).
func (r *ChangeCardRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedStatus, newStatus models.ChangeCardStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "change_cards", id, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("conditionally update change-card status in transaction: %w", err)
	}
	return updated, nil
}

func (r *ChangeCardRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.ChangeCard, error) {
	originalKey := strings.ToUpper(key)
	normalizedKey := originalKey
	if canonical, err := keys.NormalizeChangeKey(originalKey); err == nil {
		normalizedKey = canonical
	}

	card, err := r.getByExactKeyWithExec(ctx, exec, normalizedKey)
	if err == nil {
		return card, nil
	}
	if !errors.Is(err, repoerr.ErrNotFound) {
		return nil, err
	}
	if normalizedKey != originalKey {
		card, err = r.getByExactKeyWithExec(ctx, exec, originalKey)
		if err == nil {
			return card, nil
		}
		if !errors.Is(err, repoerr.ErrNotFound) {
			return nil, err
		}
	}

	if canonicalKey, slug, ok := splitChangeCardSlugKey(key); ok {
		query := `SELECT ` + changeCardSelectColumns + ` FROM change_cards WHERE key = ? AND slug = ?`
		card, scanErr := scanCard(exec.QueryRowContext(ctx, query, canonicalKey, slug))
		if scanErr == nil {
			return card, nil
		}
		if !errors.Is(scanErr, sql.ErrNoRows) {
			return nil, fmt.Errorf("failed to get change-card by key and slug: %w: %w", repoerr.ErrDatabaseFailure, scanErr)
		}
	}

	return nil, fmt.Errorf("change-card not found: %s: %w", key, repoerr.ErrNotFound)
}

func (r *ChangeCardRepository) getByExactKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.ChangeCard, error) {
	query := `SELECT ` + changeCardSelectColumns + ` FROM change_cards WHERE key = ?`
	card, err := scanCard(exec.QueryRowContext(ctx, query, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("change-card not found: %s: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get change-card: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	return card, nil
}

func (r *ChangeCardRepository) getByIDWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64) (*models.ChangeCard, error) {
	query := `SELECT ` + changeCardSelectColumns + ` FROM change_cards WHERE id = ?`
	card, err := scanCard(exec.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("change-card not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get change-card: %w", err)
	}
	return card, nil
}

func (r *ChangeCardRepository) updateStatusWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64, status models.ChangeCardStatus) error {
	result, err := exec.ExecContext(ctx, `UPDATE change_cards SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return fmt.Errorf("failed to update change-card status: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("change-card not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	return nil
}
