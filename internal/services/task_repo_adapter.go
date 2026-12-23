package services

import (
	"context"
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

func updateTaskStatusSkipHistory(ctx context.Context, repo any, id int64, expectedOld, newStatus string, guarded bool) (bool, error) {
	raw, ok := repo.(taskRawStatusUpdater)
	if !ok {
		return false, fmt.Errorf("skip-history task status update requires StatusUpdateRaw support")
	}
	task, err := raw.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	if task == nil {
		if guarded {
			return false, nil
		}
		return false, fmt.Errorf("task not found with id %d", id)
	}
	oldStatus := string(task.Status)
	if guarded {
		oldStatus = expectedOld
	}
	_, err = raw.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID:      id,
		NewStatus:   models.TaskStatus(newStatus),
		OldStatus:   oldStatus,
		TaskKey:     task.Key,
		StartedAt:   task.StartedAt,
		CompletedAt: task.CompletedAt,
		BlockedAt:   task.BlockedAt,
		Guarded:     guarded,
		SkipHistory: true,
	})
	if errors.Is(err, models.ErrGuardedUpdateStale) {
		return false, nil
	}
	return err == nil, err
}
