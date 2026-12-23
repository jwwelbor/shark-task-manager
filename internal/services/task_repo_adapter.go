package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TaskAdapterRepository defines the minimal interface needed by
// NewTaskRepositoryAdapter.
type TaskAdapterRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Task, error)
	GetByID(ctx context.Context, id int64) (*models.Task, error)
	Update(ctx context.Context, task *models.Task) error
	UpdateStatus(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) error
	UpdateStatusIfCurrent(ctx context.Context, taskID int64, expectedStatus models.TaskStatus, newStatus models.TaskStatus) (bool, error)
	GetContextData(ctx context.Context, taskID int64) (*string, error)
	UpdateContextData(ctx context.Context, taskID int64, contextData *string) error
}

type taskRawStatusUpdater interface {
	GetByID(ctx context.Context, id int64) (*models.Task, error)
	StatusUpdateRaw(ctx context.Context, params models.StatusUpdateParams) ([]string, error)
}

type taskRawTxStatusUpdater interface {
	GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Task, error)
	StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) ([]string, error)
}

type taskDirectTxStatusUpdater interface {
	UpdateStatusTx(ctx context.Context, tx *sql.Tx, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) error
}

// taskRepositoryAdapter wraps a typed task repository to satisfy
// EntityRepository. Unlike the other entity adapters, tasks can't
// instantiate the generic entityAdapter directly: TaskRepository.UpdateStatus
// additionally threads an agent/notes pair and records entity_history side
// effects unless EntityService suppresses them via SkipHistory.
type taskRepositoryAdapter struct {
	*entityAdapter[*models.Task, models.TaskStatus]
	repo        TaskAdapterRepository
	skipHistory bool
}

// NewTaskRepositoryAdapter creates an EntityRepository adapter for tasks.
func NewTaskRepositoryAdapter(repo TaskAdapterRepository) EntityRepository {
	return &taskRepositoryAdapter{
		entityAdapter: newEntityAdapter[*models.Task, models.TaskStatus]("Task", repo),
		repo:          repo,
	}
}

func (a *taskRepositoryAdapter) withSkipHistory(skip bool) EntityRepository {
	if a.skipHistory == skip {
		return a
	}
	return &taskRepositoryAdapter{
		entityAdapter: a.entityAdapter,
		repo:          a.repo,
		skipHistory:   skip,
	}
}

func (a *taskRepositoryAdapter) UpdateStatus(ctx context.Context, id int64, status string) error {
	if a.skipHistory {
		if _, ok := a.repo.(taskRawStatusUpdater); ok {
			_, err := updateTaskStatusSkipHistory(ctx, a.repo, id, "", status, false)
			return err
		}
	}
	return a.repo.UpdateStatus(ctx, id, models.TaskStatus(status), nil, nil)
}

func (a *taskRepositoryAdapter) UpdateStatusIfCurrent(ctx context.Context, id int64, expectedCurrentStatus, newStatus string) (bool, error) {
	if a.skipHistory {
		if _, ok := a.repo.(taskRawStatusUpdater); ok {
			return updateTaskStatusSkipHistory(ctx, a.repo, id, expectedCurrentStatus, newStatus, true)
		}
	}
	return a.entityAdapter.UpdateStatusIfCurrent(ctx, id, expectedCurrentStatus, newStatus)
}

// UpdateStatusTx keeps transactional updates inside tx while suppressing
// repository history writes when EntityService owns history recording.
// DB-backed *repository.TaskRepository implements StatusUpdateRawWithTx;
// in-memory TaskAdapterRepository unit-test mocks have no SQL history insert to suppress.
func (a *taskRepositoryAdapter) UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status string) error {
	if tx == nil {
		return fmt.Errorf("taskRepositoryAdapter.UpdateStatusTx: transaction is required")
	}
	if a.skipHistory {
		if _, ok := a.repo.(taskRawTxStatusUpdater); ok {
			_, err := updateTaskStatusSkipHistoryTx(ctx, tx, a.repo, id, "", status, false)
			return err
		}
	}
	if setter, ok := a.repo.(taskDirectTxStatusUpdater); ok {
		return setter.UpdateStatusTx(ctx, tx, id, models.TaskStatus(status), nil, nil)
	}
	return a.entityAdapter.UpdateStatusTx(ctx, tx, id, status)
}

// UpdateStatusIfCurrentTx performs a guarded conditional update inside tx while
// suppressing repository history writes when EntityService owns history recording.
func (a *taskRepositoryAdapter) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedCurrentStatus, newStatus string) (bool, error) {
	if tx == nil {
		return false, fmt.Errorf("taskRepositoryAdapter.UpdateStatusIfCurrentTx: transaction is required")
	}
	if a.skipHistory {
		if _, ok := a.repo.(taskRawTxStatusUpdater); ok {
			return updateTaskStatusSkipHistoryTx(ctx, tx, a.repo, id, expectedCurrentStatus, newStatus, true)
		}
	}
	return a.entityAdapter.UpdateStatusIfCurrentTx(ctx, tx, id, expectedCurrentStatus, newStatus)
}

func updateTaskStatusSkipHistoryTx(ctx context.Context, tx *sql.Tx, repo any, id int64, expectedOld, newStatus string, guarded bool) (bool, error) {
	raw, ok := repo.(taskRawTxStatusUpdater)
	if !ok {
		return false, fmt.Errorf("skip-history transactional task status update requires StatusUpdateRawWithTx support")
	}
	task, err := raw.GetByIDTx(ctx, tx, id)
	if err != nil {
		return false, err
	}
	params, ok, err := buildSkipHistoryParams(task, id, expectedOld, newStatus, guarded)
	if err != nil || !ok {
		return false, err
	}
	_, err = raw.StatusUpdateRawWithTx(ctx, tx, params)
	if errors.Is(err, models.ErrGuardedUpdateStale) {
		return false, nil
	}
	return err == nil, err
}

func buildSkipHistoryParams(task *models.Task, id int64, expectedOld, newStatus string, guarded bool) (models.StatusUpdateParams, bool, error) {
	if task == nil {
		if guarded {
			return models.StatusUpdateParams{}, false, nil
		}
		return models.StatusUpdateParams{}, false, fmt.Errorf("task not found with id %d", id)
	}
	oldStatus := string(task.Status)
	if guarded {
		oldStatus = expectedOld
	}
	return models.StatusUpdateParams{
		TaskID:      id,
		NewStatus:   models.TaskStatus(newStatus),
		OldStatus:   oldStatus,
		TaskKey:     task.Key,
		StartedAt:   task.StartedAt,
		CompletedAt: task.CompletedAt,
		BlockedAt:   task.BlockedAt,
		Guarded:     guarded,
		SkipHistory: true,
	}, true, nil
}

func updateTaskStatusSkipHistory(ctx context.Context, repo any, id int64, expectedOld, newStatus string, guarded bool) (bool, error) {
	raw, ok := repo.(taskRawStatusUpdater)
	if !ok {
		return false, fmt.Errorf("skip-history task status update requires StatusUpdateRaw support")
	}
	task, err := raw.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	params, ok, err := buildSkipHistoryParams(task, id, expectedOld, newStatus, guarded)
	if err != nil || !ok {
		return false, err
	}
	_, err = raw.StatusUpdateRaw(ctx, params)
	if errors.Is(err, models.ErrGuardedUpdateStale) {
		return false, nil
	}
	return err == nil, err
}
