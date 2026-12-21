package sprint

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

// CreateTx creates a new sprint record inside tx.
func (r *SprintRepository) CreateTx(ctx context.Context, tx *sql.Tx, sprint *models.Sprint) error {
	if tx == nil {
		return fmt.Errorf("create sprint: transaction is required")
	}
	return r.createWithExec(ctx, tx, sprint)
}

// GetNextKeyTx returns the next available sprint key inside tx.
func (r *SprintRepository) GetNextKeyTx(ctx context.Context, tx *sql.Tx) (string, error) {
	if tx == nil {
		return "", fmt.Errorf("get next sprint key: transaction is required")
	}
	return r.getNextKeyWithExec(ctx, tx)
}

// ListTx retrieves all sprints, optionally filtered, inside tx.
func (r *SprintRepository) ListTx(ctx context.Context, tx *sql.Tx, filters *SprintListFilters) ([]*models.Sprint, error) {
	if tx == nil {
		return nil, fmt.Errorf("list sprints: transaction is required")
	}
	return r.listWithExec(ctx, tx, filters)
}

func (r *SprintRepository) createWithExec(ctx context.Context, exec dbconn.QueryExecutor, sprint *models.Sprint) error {
	if err := sprint.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	const query = `
		INSERT INTO sprints (
			key, name, goal, start_date, end_date, status, slug, file_path
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`
	result, err := exec.ExecContext(ctx, query,
		sprint.Key,
		sprint.Name,
		sprint.Goal,
		sprint.StartDate,
		sprint.EndDate,
		sprint.Status,
		sprint.Slug,
		sprint.FilePath,
	)
	if err != nil {
		return fmt.Errorf("failed to create sprint: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}
	sprint.ID = id
	return nil
}

func (r *SprintRepository) getNextKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor) (string, error) {
	const query = `SELECT COALESCE(MAX(CAST(SUBSTR(key, 2) AS INTEGER)), 0) FROM sprints`
	var maxNum int
	if err := exec.QueryRowContext(ctx, query).Scan(&maxNum); err != nil {
		return "", fmt.Errorf("failed to get next sprint key: %w", err)
	}
	return fmt.Sprintf("S%03d", maxNum+1), nil
}

func (r *SprintRepository) listWithExec(ctx context.Context, exec dbconn.QueryExecutor, filters *SprintListFilters) ([]*models.Sprint, error) {
	query := fmt.Sprintf(`SELECT %s FROM sprints`, sprintSelectColumns)
	var conditions []string
	var args []interface{}
	if filters != nil && filters.Status != nil {
		conditions = append(conditions, "status = ?")
		args = append(args, *filters.Status)
	}
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY created_at DESC"

	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list sprints: %w", err)
	}
	defer rows.Close()

	var sprints []*models.Sprint
	for rows.Next() {
		sprint, err := scanSprint(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan sprint: %w", err)
		}
		sprints = append(sprints, sprint)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating sprints: %w", err)
	}
	return sprints, nil
}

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
