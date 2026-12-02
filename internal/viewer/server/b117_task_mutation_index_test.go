package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

type b117MutationIndexer struct {
	err           error
	indexCalls    []int64
	removeCalls   []int64
	onRemoveCheck func()
}

func (i *b117MutationIndexer) IndexEntity(_ context.Context, entityType models.EntityType, id int64) error {
	if entityType != models.EntityTypeTask {
		return nil
	}
	i.indexCalls = append(i.indexCalls, id)
	return i.err
}

func (i *b117MutationIndexer) RemoveEntity(_ context.Context, entityType models.EntityType, id int64) error {
	if entityType != models.EntityTypeTask {
		return nil
	}
	if i.onRemoveCheck != nil {
		i.onRemoveCheck()
	}
	i.removeCalls = append(i.removeCalls, id)
	return i.err
}

func b117CaptureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// TestB117C08TaskCreateUpdateDeleteIndexFailureKeepsResult proves create, update
// and delete keep their successful result when the shared post-persistence
// search hook fails, and that the hook receives the task type and ID.
func TestB117C08TaskCreateUpdateDeleteIndexFailureKeepsResult(t *testing.T) {
	ctx := context.Background()
	fault := errors.New("B117 injected mutation index failure")
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	logs := b117CaptureWarnings(t)
	indexer := &b117MutationIndexer{err: fault}
	svc := fixture.services.TaskService
	svc.SetSearchIndexer(indexer)

	task, _, err := svc.CreateTask(ctx, services.CreateTaskInput{EpicKey: "E01", FeatureKey: "E01-F01", Title: "Index create"})
	require.NoError(t, err)
	require.NotNil(t, task)
	require.Equal(t, []int64{task.ID}, indexer.indexCalls)
	require.Equal(t, 1, rowCount(t, fixture.db, "tasks", "id = ?", task.ID))
	require.Contains(t, logs.String(), "search index update failed; rebuild the unified search index to recover")

	title := "Index update"
	updated, err := svc.UpdateTask(ctx, task.Key, services.TaskUpdates{Title: &title})
	require.NoError(t, err)
	require.Equal(t, title, updated.Title)
	require.Equal(t, []int64{task.ID, task.ID}, indexer.indexCalls)

	logs.Reset()
	indexer.onRemoveCheck = func() {
		require.Equal(t, 0, rowCount(t, fixture.db, "tasks", "id = ?", task.ID), "removal runs after the delete persisted")
	}
	require.NoError(t, svc.DeleteTask(ctx, task.Key))
	require.Equal(t, []int64{task.ID}, indexer.removeCalls)
	require.Equal(t, 0, rowCount(t, fixture.db, "tasks", "id = ?", task.ID))
	require.Contains(t, logs.String(), "search index remove failed; rebuild the unified search index to recover")
}

// TestB117C08TaskDeleteFailureSkipsIndexRemoval proves a failed delete does not
// reach the removal hook.
func TestB117C08TaskDeleteFailureSkipsIndexRemoval(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 50)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "completed")
	fixture.injectAggregateFailure(failFeatureRead)
	indexer := &b117MutationIndexer{}
	fixture.services.TaskService.SetSearchIndexer(indexer)

	err := fixture.services.TaskService.DeleteTask(context.Background(), "T-E01-F01-001")

	require.ErrorIs(t, err, errInjectedAggregateFailure)
	require.Empty(t, indexer.removeCalls)
	require.Equal(t, 1, rowCount(t, fixture.db, "tasks", "id = ?", taskID))
}
