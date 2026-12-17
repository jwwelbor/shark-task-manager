package question

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// GetByKeyTx reads a Question by canonical key inside tx.
func (r *QuestionRepository) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Question, error) {
	if tx == nil {
		return nil, fmt.Errorf("get question by key: transaction is required")
	}
	return r.getByKeyWithExec(ctx, tx, key)
}

// GetByIDTx reads a Question by database ID inside tx.
func (r *QuestionRepository) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Question, error) {
	return r.GetByIDWithTx(ctx, tx, id)
}

// UpdateStatusTx updates only the stored base status inside tx.
func (r *QuestionRepository) UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status models.QuestionStatus) error {
	if tx == nil {
		return fmt.Errorf("update question status: transaction is required")
	}
	result, err := tx.ExecContext(ctx, "UPDATE questions SET status = ? WHERE id = ?", status, id)
	if err != nil {
		return fmt.Errorf("update question status in transaction: %w", err)
	}
	return requireRowsAffected(result, "update status", id)
}

// UpdateStatusIfCurrentTx atomically updates status inside tx if it still equals expected.
func (r *QuestionRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expected, next models.QuestionStatus) (bool, error) {
	updated, err := dbconn.ConditionalStatusUpdateTx(ctx, tx, "questions", id, string(expected), string(next), false)
	if err != nil {
		return false, fmt.Errorf("conditionally update question status in transaction: %w", err)
	}
	return updated, nil
}

func (r *QuestionRepository) getByKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, key string) (*models.Question, error) {
	if err := models.ValidateQuestionKey(key); err != nil {
		return nil, fmt.Errorf("get question by key: %w", err)
	}
	question, err := scanQuestion(exec.QueryRowContext(ctx,
		fmt.Sprintf("SELECT %s FROM questions WHERE key = ?", questionSelectColumns), key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("question not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get question by key: %w", err)
	}
	return question, nil
}
