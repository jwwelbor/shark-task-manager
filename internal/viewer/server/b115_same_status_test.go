package server

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115SameStatusRefreshesStaleProgressWithoutLifecycleWrites(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 99)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	var indexed []int64
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(kind models.EntityType, id int64) error {
		require.Equal(t, models.EntityTypeTask, kind)
		indexed = append(indexed, id)
		return nil
	}))
	result, err := fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "todo", services.TransitionOptions{Force: true})
	require.NoError(t, err)
	require.False(t, result.Transitioned)
	require.Equal(t, "todo", result.FromStatus)
	require.Equal(t, "todo", result.ToStatus)
	require.Equal(t, []int64{taskID}, indexed)
	require.Equal(t, 0.0, featureProgress(t, fixture.db, fixture.featureID))
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id=?", taskID))
	require.Zero(t, rowCount(t, fixture.db, "entity_history", "1=1"))
	require.Zero(t, rowCount(t, fixture.db, "entity_notes", "1=1"))
}
