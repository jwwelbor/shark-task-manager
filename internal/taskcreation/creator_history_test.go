package taskcreation

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	testdb "github.com/jwwelbor/shark-task-manager/internal/test"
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

func newIsolatedRollbackCreator(t *testing.T, ctx context.Context, historyCreator EntityHistoryTxCreator) (*sql.DB, *Creator) {
	t.Helper()
	// Use an isolated WAL SQLite DB rather than ":memory:" with SetMaxOpenConns(1):
	// Creator.CreateTask performs non-tx reads while holding the write transaction,
	// which deadlocks on a single-connection in-memory pool.
	sqlDB := testdb.NewIsolatedTestDB(t)
	repoDB := repository.NewDB(sqlDB)
	epicRepo := repository.NewEpicRepository(repoDB)
	featureRepo := repository.NewFeatureRepository(repoDB)
	taskRepo := repository.NewTaskRepository(repoDB)

	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E95", Title: "History rollback"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	featurePath := "docs/plan/E95/E95-F01/feature.md"
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E95-F01", Title: "History rollback", FilePath: &featurePath}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	require.NoError(t, featureRepo.Create(ctx, feature))

	creator := NewCreator(repoDB, NewKeyGenerator(taskRepo, featureRepo), NewValidator(epicRepo, featureRepo, taskRepo),
		templates.NewRenderer(templates.NewLoader("")), taskRepo, historyCreator, epicRepo, featureRepo, t.TempDir(), nil)
	return sqlDB, creator
}

func TestCreator_CreateTask_RollsBackOnHistoryTxError(t *testing.T) {
	ctx := context.Background()
	sentinel := errors.New("history tx boom")
	spy := &spyEntityHistoryTxCreator{err: sentinel}
	sqlDB, creator := newIsolatedRollbackCreator(t, ctx, spy)

	result, err := creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    "E95",
		FeatureKey: "F01",
		Title:      "Should roll back",
		AgentType:  "general",
		Priority:   5,
	})

	require.ErrorIs(t, err, sentinel)
	assert.Contains(t, err.Error(), "failed to create history record")
	assert.Nil(t, result)
	require.Len(t, spy.captured, 1)

	var taskCount int
	require.NoError(t, sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks").Scan(&taskCount))
	assert.Zero(t, taskCount)
}
