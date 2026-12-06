package server

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115MetadataTagFailurePreservesPersistedEditWithoutIndex(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	attempts := 0
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	title := "persisted despite tag error"
	result, err := fixture.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &title, Tags: []string{"unknown-b115-tag"}})
	var unregistered *services.UnregisteredTagError
	require.ErrorAs(t, err, &unregistered)
	require.Nil(t, result)
	require.Zero(t, attempts)
	var persisted string
	require.NoError(t, fixture.db.QueryRow(`SELECT title FROM tasks WHERE id=?`, taskID).Scan(&persisted))
	require.Equal(t, title, persisted)
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id=?", taskID))
}
