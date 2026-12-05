package services

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

type taskMetadataRepositoryMock struct {
	*MockTaskRepository
	update func(*models.Task, bool, bool) (*models.Task, error)
}

func (m *taskMetadataRepositoryMock) UpdateTaskMetadata(_ context.Context, task *models.Task, skipResequence, clearDependencies bool) (*models.Task, error) {
	return m.update(task, skipResequence, clearDependencies)
}

func TestTaskService_UpdateTaskReturnsPersistedHoldSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name        string
		skip, clear bool
	}{
		{name: "normal"},
		{name: "parallel", skip: true},
		{name: "clear dependencies", clear: true},
	} {
		t.Run(tc.name, func(t *testing.T) { verifyTaskMetadataSnapshot(t, tc.skip, tc.clear) })
	}
}

func verifyTaskMetadataSnapshot(t *testing.T, skip, clearDependencies bool) {
	t.Helper()
	original := models.Task{
		BaseEntity: models.BaseEntity{ID: 1, Key: "T-E91-F01-001", Title: "before"},
		Status:     "active", Priority: 5,
	}
	title := "after"
	reason := "Prerequisite task T-E91-F01-002 was reopened"
	at := sql.NullTime{Time: time.Unix(123, 0), Valid: true}
	calls := 0
	repo := &taskMetadataRepositoryMock{
		MockTaskRepository: &MockTaskRepository{
			GetByKeyFunc: func(context.Context, string) (*models.Task, error) { return &original, nil },
		},
		update: func(task *models.Task, gotSkip, gotClear bool) (*models.Task, error) {
			calls++
			require.Equal(t, "after", task.Title)
			require.Equal(t, models.TaskStatus("active"), task.Status)
			require.Equal(t, skip, gotSkip)
			require.Equal(t, clearDependencies, gotClear)
			persisted := *task
			persisted.Status, persisted.BlockedReason, persisted.BlockedAt = "dependency_hold", &reason, at
			return &persisted, nil
		},
	}
	svc := NewTaskService(repo, NewEntityService(newMockWorkflowService()), nil)
	got, err := svc.UpdateTask(context.Background(), original.Key, TaskUpdates{
		Title: &title, SkipResequence: skip, ClearDependsOn: clearDependencies,
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, "after", got.Title)
	require.Equal(t, models.TaskStatus("dependency_hold"), got.Status)
	require.Equal(t, &reason, got.BlockedReason)
	require.Equal(t, at, got.BlockedAt)
}
