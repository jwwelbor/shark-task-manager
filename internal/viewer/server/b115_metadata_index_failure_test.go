package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115MetadataIndexFailurePreservesPersistedResult(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	observer, err := sql.Open("sqlite", filepath.Join(fixture.projectRoot, "progress-coherency.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = observer.Close() })
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	fail, calls := false, 0
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(kind models.EntityType, id int64) error {
		calls++
		require.Equal(t, models.EntityTypeTask, kind)
		require.Equal(t, taskID, id)
		var persisted string
		require.NoError(t, observer.QueryRow("SELECT title FROM tasks WHERE id=?", id).Scan(&persisted))
		require.Equal(t, "updated metadata", persisted)
		if fail {
			return errors.New("injected metadata index failure")
		}
		return nil
	}))
	title := "updated metadata"
	updates := services.TaskUpdates{Title: &title}
	healthy, err := fixture.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", updates)
	require.NoError(t, err)
	fail = true
	failedIndex, err := fixture.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", updates)
	require.NoError(t, err)
	require.Equal(t, healthy.ID, failedIndex.ID)
	require.Equal(t, healthy.Title, failedIndex.Title)
	require.Equal(t, healthy.Status, failedIndex.Status)
	require.Equal(t, healthy.BlockedReason, failedIndex.BlockedReason)
	require.Equal(t, healthy.BlockedAt, failedIndex.BlockedAt)
	require.Equal(t, 2, calls)
	require.Contains(t, logs.String(), "injected metadata index failure")
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id=?", taskID))
}
