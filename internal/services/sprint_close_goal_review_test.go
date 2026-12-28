package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// closeWithReviewError closes a sprint whose goal-review read fails with
// reviewErr, and asserts that nothing was written. The DB only supplies the
// transaction; every repository call is mocked.
func closeWithReviewError(t *testing.T, reviewErr error) error {
	t.Helper()
	var statusUpdated, completionCreated bool
	mockRepo := &MockSprintRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Sprint, error) {
			return &models.Sprint{ID: 1, Key: "S001", Status: "active"}, nil
		},
		GetLatestGoalReviewTxFunc: func(context.Context, *sql.Tx, int64) (*models.SprintGoalReview, error) {
			return nil, reviewErr
		},
		UpdateStatusTxFunc: func(context.Context, *sql.Tx, int64, models.SprintStatus) error {
			statusUpdated = true
			return nil
		},
		CreateCompletionTxFunc: func(context.Context, *sql.Tx, *models.SprintCompletion) error {
			completionCreated = true
			return nil
		},
	}
	svc := NewSprintService(mockRepo, workflow.NewService(""), nil, nil, nil, newTestDB(t))

	result, err := svc.CloseSprintWithCarryover(context.Background(), "S001", CarryoverNext)

	require.Error(t, err)
	assert.Nil(t, result)
	assert.False(t, statusUpdated, "sprint status must not change")
	assert.False(t, completionCreated, "no completion row may be written")
	return err
}

// B141: a missing goal review is an unmet close precondition, not a missing
// entity, so the repository's not-found sentinel must not escape the service.
func TestCloseSprintWithCarryover_B141_MissingGoalReviewHidesSentinel(t *testing.T) {
	for name, reviewErr := range map[string]error{
		"repository sentinel": repoerr.ErrNotFound,
		"sql no rows":         sql.ErrNoRows,
	} {
		t.Run(name, func(t *testing.T) {
			err := closeWithReviewError(t, reviewErr)

			assert.EqualError(t, err, "cannot close sprint S001: accepted sprint goal review is required")
			assert.False(t, repoerr.IsNotFound(err), "close failure must not classify as entity-not-found")
		})
	}
}

// B141: a failed review lookup says nothing about whether a review exists, so
// it must not be reported as a missing review and must keep its cause.
func TestCloseSprintWithCarryover_B141_GoalReviewLookupFailureKeepsCause(t *testing.T) {
	lookupErr := errors.New("disk I/O error")

	err := closeWithReviewError(t, lookupErr)

	assert.ErrorIs(t, err, lookupErr)
	assert.EqualError(t, err, "cannot close sprint S001: failed to read sprint goal review: disk I/O error")
}
