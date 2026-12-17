package sprint

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// GetByKeyTx retrieves a sprint by its key (case-insensitive) inside tx.
func (r *SprintRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Sprint, error) {
	if tx == nil {
		return nil, fmt.Errorf("get sprint by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// GetByIDTx retrieves a sprint by its database ID inside tx.
func (r *SprintRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Sprint, error) {
	if tx == nil {
		return nil, fmt.Errorf("get sprint by id: transaction is required")
	}
	return r.getByIDWithExec(ctx, tx, id)
}

// UpdateStatusIfCurrentTx atomically updates the sprint's status inside tx only
// when the current stored status still matches expectedStatus (case-insensitive).
func (r *SprintRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedStatus, newStatus models.SprintStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "sprints", id, string(expectedStatus), string(newStatus), false)
	if err != nil {
		return false, fmt.Errorf("conditionally update sprint status in transaction: %w", err)
	}
	return updated, nil
}

func (r *SprintRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Sprint, error) {
	query := fmt.Sprintf(`SELECT %s FROM sprints WHERE UPPER(key) = UPPER(?)`, sprintSelectColumns)
	sprint, err := scanSprint(exec.QueryRowContext(ctx, query, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("sprint not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint: %w", err)
	}
	return sprint, nil
}

func (r *SprintRepository) getByIDWithExec(ctx context.Context, exec dbconn.QueryExecutor, id int64) (*models.Sprint, error) {
	query := fmt.Sprintf(`SELECT %s FROM sprints WHERE id = ?`, sprintSelectColumns)
	sprint, err := scanSprint(exec.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("sprint not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint: %w", err)
	}
	return sprint, nil
}
