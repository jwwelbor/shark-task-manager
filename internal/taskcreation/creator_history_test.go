package taskcreation

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spyEntityHistoryTxCreator struct {
	captured []*models.EntityHistory
	err      error
}

func (s *spyEntityHistoryTxCreator) CreateTx(_ context.Context, _ *sql.Tx, history *models.EntityHistory) error {
	s.captured = append(s.captured, history)
	return s.err
}

func TestCreator_UsesEntityHistoryCreateTx(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("records_expected_entity_history_fields", func(t *testing.T) {
		spy := &spyEntityHistoryTxCreator{}
		c := &Creator{historyRepo: spy}

		err := c.insertTaskHistory(context.Background(), nil, 42, models.TaskStatus("todo"), now)
		require.NoError(t, err)
		require.Len(t, spy.captured, 1)

		got := spy.captured[0]
		assert.Equal(t, models.EntityTypeTask, got.EntityType)
		assert.Equal(t, int64(42), got.EntityID)
		assert.Nil(t, got.FromStatus)
		assert.Equal(t, "todo", got.ToStatus)
		require.NotNil(t, got.ChangedBy)
		assert.NotEmpty(t, *got.ChangedBy)
		require.NotNil(t, got.Notes)
		assert.Equal(t, "Task created", *got.Notes)
		assert.Equal(t, now, got.ChangedAt)
	})

	t.Run("propagates_create_tx_error", func(t *testing.T) {
		sentinel := errors.New("history insert failed")
		c := &Creator{historyRepo: &spyEntityHistoryTxCreator{err: sentinel}}

		err := c.insertTaskHistory(context.Background(), nil, 42, models.TaskStatus("todo"), now)
		require.ErrorIs(t, err, sentinel)
		assert.Contains(t, err.Error(), "failed to create history record")
	})
}
