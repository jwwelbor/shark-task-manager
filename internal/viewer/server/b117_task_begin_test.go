package server

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

// TestB117C08BeginFailureSkipsIndexAndWrites cancels the context so the
// transaction cannot begin: the begin error propagates by identity, nothing is
// persisted and the index hook never runs.
func TestB117C08BeginFailureSkipsIndexAndWrites(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error {
		t.Fatal("index invoked after the transaction failed to begin")
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := fixture.services.TaskService.TransitionStatus(ctx, "T-E01-F01-001", "completed",
		services.TransitionOptions{Force: true, Reason: "must not begin"})

	require.Nil(t, result)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "failed to begin task aggregate transaction")
	b117AssertUnchangedProgress(t, fixture, taskID, "todo", "active", 0)
	b117witness.Record(t, "C08.begin-failure-skips-hook")
}
