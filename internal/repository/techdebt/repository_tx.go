package techdebt

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// GetByKeyTx retrieves a tech-debt item by its key (case-insensitive) inside tx.
func (r *TechDebtRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.TechDebt, error) {
	if tx == nil {
		return nil, fmt.Errorf("get tech-debt by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// GetByIDTx retrieves a tech-debt item by its database ID inside tx.
func (r *TechDebtRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.TechDebt, error) {
	if tx == nil {
		return nil, fmt.Errorf("get tech-debt by id: transaction is required")
	}
	return r.getByIDWithExec(ctx, tx, id)
}

// UpdateStatusTx updates only the status field of a tech-debt item inside tx.
func (r *TechDebtRepository) UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status models.TechDebtStatus) error {
	if tx == nil {
		return fmt.Errorf("update tech-debt status: transaction is required")
	}
	return r.updateStatusWithExec(ctx, tx, id, status)
}

// UpdateStatusIfCurrentTx atomically updates tech-debt status inside tx only
// when the current stored status still matches expectedStatus (case-insensitive).
func (r *TechDebtRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedStatus, newStatus models.TechDebtStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "tech_debts", id, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("conditionally update tech-debt status in transaction: %w", err)
	}
	return updated, nil
}

func (r *TechDebtRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.TechDebt, error) {
	normalizedKey := strings.ToUpper(strings.TrimSpace(key))
	query := fmt.Sprintf(`SELECT %s FROM tech_debts WHERE key = ?`, techDebtSelectColumns)

	td, err := scanTechDebt(exec.QueryRowContext(ctx, query, normalizedKey))
	if err == nil {
		return td, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to get tech-debt: %w: %w", repoerr.ErrDatabaseFailure, err)
	}

	parts := strings.SplitN(normalizedKey, "-", 3)
	if len(parts) >= 3 {
		numericKey := parts[0] + "-" + parts[1]
		slug := strings.ToLower(normalizedKey[len(numericKey)+1:])

		slugQuery := fmt.Sprintf(`SELECT %s FROM tech_debts WHERE key = ? AND slug = ?`, techDebtSelectColumns)
		td, scanErr := scanTechDebt(exec.QueryRowContext(ctx, slugQuery, numericKey, slug))
		if scanErr == nil {
			return td, nil
		}
		if !errors.Is(scanErr, sql.ErrNoRows) {
			return nil, fmt.Errorf("failed to get tech-debt by key and slug: %w: %w", repoerr.ErrDatabaseFailure, scanErr)
		}
	}

	return nil, fmt.Errorf("tech-debt not found with key %q: %w", key, repoerr.ErrNotFound)
}

func (r *TechDebtRepository) getByIDWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64) (*models.TechDebt, error) {
	query := fmt.Sprintf(`SELECT %s FROM tech_debts WHERE id = ?`, techDebtSelectColumns)
	td, err := scanTechDebt(exec.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("tech-debt not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get tech-debt: %w", err)
	}
	return td, nil
}

func (r *TechDebtRepository) updateStatusWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64, status models.TechDebtStatus) error {
	result, err := exec.ExecContext(ctx, `UPDATE tech_debts SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return fmt.Errorf("failed to update tech-debt status: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("tech-debt not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	return nil
}
