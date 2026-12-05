package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
	"github.com/stretchr/testify/require"
)

// b117TxRepo records which raw-status entry point the adapter chose.
type b117TxRepo struct {
	MockTaskRepository
	txCalls int
}

func (r *b117TxRepo) StatusUpdateRawWithTx(_ context.Context, _ *sql.Tx, params models.StatusUpdateParams) ([]string, error) {
	r.txCalls++
	return []string{"T-E01-F01-009"}, nil
}

func b117AdapterTask(status string) *models.Task {
	return &models.Task{BaseEntity: models.BaseEntity{ID: 7, Key: "T-E01-F01-007"}, Status: models.TaskStatus(status)}
}

func TestB117C08AdapterCacheAndFallbackCharacterization(t *testing.T) {
	ctx := context.Background()
	t.Run("cache hit skips lookup, miss reads the repository", func(t *testing.T) {
		reads := 0
		var keys []string
		repo := &MockTaskRepository{
			GetByIDFunc: func(context.Context, int64) (*models.Task, error) {
				reads++
				return b117AdapterTask("todo"), nil
			},
			StatusUpdateRawFunc: func(_ context.Context, params models.StatusUpdateParams) ([]string, error) {
				keys = append(keys, params.TaskKey)
				return nil, nil
			},
		}
		adapter := &taskEntityRepoAdapter{repo: repo, opts: &statusTransitionOpts{}, lastTask: b117AdapterTask("todo")}
		require.NoError(t, adapter.UpdateStatus(ctx, 7, "completed"))
		require.Zero(t, reads)
		require.NoError(t, adapter.UpdateStatus(ctx, 8, "completed"))
		require.Equal(t, 1, reads)
		require.Equal(t, []string{"T-E01-F01-007", "T-E01-F01-007"}, keys)
	})
	t.Run("nil options fall back to plain repository updates", func(t *testing.T) {
		var plain, cas int
		repo := &MockTaskRepository{
			UpdateStatusFunc: func(_ context.Context, id int64, status models.TaskStatus, agent, notes *string) error {
				plain++
				require.Equal(t, int64(7), id)
				require.Equal(t, models.TaskStatus("completed"), status)
				require.Nil(t, agent)
				require.Nil(t, notes)
				return nil
			},
			UpdateStatusIfCurrentFunc: func(_ context.Context, _ int64, expected, next models.TaskStatus) (bool, error) {
				cas++
				require.Equal(t, models.TaskStatus("todo"), expected)
				require.Equal(t, models.TaskStatus("completed"), next)
				return true, nil
			},
		}
		adapter := &taskEntityRepoAdapter{repo: repo, lastTask: b117AdapterTask("todo")}
		require.NoError(t, adapter.UpdateStatus(ctx, 7, "completed"))
		ok, err := adapter.UpdateStatusIfCurrent(ctx, 7, "todo", "completed")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, [2]int{1, 1}, [2]int{plain, cas})
	})
	b117witness.Record(t, "C08.adapter-cache-and-fallback")
}

func TestB117C08AdapterGuardedWriteCharacterization(t *testing.T) {
	ctx := context.Background()
	t.Run("expected-status mismatch writes nothing", func(t *testing.T) {
		repo := &MockTaskRepository{StatusUpdateRawFunc: func(context.Context, models.StatusUpdateParams) ([]string, error) {
			t.Fatal("write attempted for a stale expected status")
			return nil, nil
		}}
		adapter := &taskEntityRepoAdapter{repo: repo, opts: &statusTransitionOpts{}, lastTask: b117AdapterTask("review")}
		ok, err := adapter.UpdateStatusIfCurrent(ctx, 7, "todo", "completed")
		require.NoError(t, err)
		require.False(t, ok)
	})
	t.Run("non-stale write error is surfaced", func(t *testing.T) {
		cause := errors.New("disk failure")
		repo := &MockTaskRepository{StatusUpdateRawFunc: func(context.Context, models.StatusUpdateParams) ([]string, error) {
			return nil, cause
		}}
		adapter := &taskEntityRepoAdapter{repo: repo, opts: &statusTransitionOpts{}, lastTask: b117AdapterTask("todo")}
		ok, err := adapter.UpdateStatusIfCurrent(ctx, 7, "todo", "completed")
		require.ErrorIs(t, err, cause)
		require.False(t, ok)
	})
	t.Run("transaction routes writes and unblocked keys are captured", func(t *testing.T) {
		plain := &MockTaskRepository{StatusUpdateRawFunc: func(context.Context, models.StatusUpdateParams) ([]string, error) {
			return []string{"T-E01-F01-008"}, nil
		}}
		direct := &taskEntityRepoAdapter{repo: plain, opts: &statusTransitionOpts{}, lastTask: b117AdapterTask("todo")}
		require.NoError(t, direct.UpdateStatus(ctx, 7, "completed"))
		require.Equal(t, []string{"T-E01-F01-008"}, direct.unblockedKeys)

		txRepo := &b117TxRepo{}
		inTx := &taskEntityRepoAdapter{repo: txRepo, tx: &sql.Tx{}, opts: &statusTransitionOpts{}, lastTask: b117AdapterTask("todo")}
		require.NoError(t, inTx.UpdateStatus(ctx, 7, "completed"))
		require.Equal(t, 1, txRepo.txCalls)
		require.Equal(t, []string{"T-E01-F01-009"}, inTx.unblockedKeys)
	})
	b117witness.Record(t, "C08.adapter-guarded-write")
}
