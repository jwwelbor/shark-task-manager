package task

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestTaskMetadataEdit_KeepsLiveHoldState(t *testing.T) {
	for _, variant := range []struct {
		name            string
		parallel, clear bool
	}{
		{name: "normal"},
		{name: "parallel", parallel: true},
		{name: "clear dependencies", clear: true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			t.Run("hold established after read", func(t *testing.T) {
				verifyMetadataHoldIsolation(t, variant.parallel, variant.clear, false)
			})
			t.Run("hold released after read", func(t *testing.T) {
				verifyMetadataHoldIsolation(t, variant.parallel, variant.clear, true)
			})
		})
	}
}

func verifyMetadataHoldIsolation(t *testing.T, parallel, clearDependencies, release bool) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	dependent := dependencySelectionTask(t, s, "002", "active", root)
	linkDependency(t, s, root.ID, dependent.ID)
	setLegacyDependencies(t, s, dependent.ID, `["T-E91-F01-001"]`)
	if release {
		require.NoError(t, s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, nil, configuredSelectionPolicy()))
	}
	stale := selectionSnapshots(t, s, dependent)[0]

	// Deliberately change the hold between the edit's read and write.
	if release {
		releaseMetadataFixture(t, s, root, dependent)
	} else {
		require.NoError(t, s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, nil, configuredSelectionPolicy()))
	}
	before := selectionSnapshots(t, s, dependent)[0]
	hist := NewTaskHistoryRepository(s.db)
	history, err := hist.ListByTask(ctx, dependent.ID)
	require.NoError(t, err)
	require.NotEqual(t, stale.Status, before.Status)
	stale.Title = "metadata edit"
	if clearDependencies {
		stale.DependsOn = nil
	}
	got, err := s.repo.UpdateTaskMetadata(ctx, stale, parallel, clearDependencies)
	require.NoError(t, err)
	require.Equal(t, "metadata edit", got.Title)
	require.Equal(t, before.Status, got.Status)
	require.Equal(t, before.BlockedAt, got.BlockedAt)
	require.Equal(t, before.BlockedReason, got.BlockedReason)
	require.Equal(t, selectionSnapshots(t, s, dependent)[0], got)
	gotHistory, err := hist.ListByTask(ctx, dependent.ID)
	require.NoError(t, err)
	require.Equal(t, history, gotHistory)
	requireMetadataDependencyEdges(t, s, root, dependent, got, clearDependencies)
}

func releaseMetadataFixture(t *testing.T, s *splitFixture, root, dependent *models.Task) {
	t.Helper()
	keys, err := s.repo.StatusUpdateRaw(context.Background(), models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped",
		TerminalStatuses: []string{"shipped"}, BlockedStatuses: configuredSelectionPolicy().BlockedStatuses,
		BlockedPhaseConfigured: true, UnblockedStatus: "queued",
	})
	require.NoError(t, err)
	require.Equal(t, []string{dependent.Key}, keys)
}

func requireMetadataDependencyEdges(t *testing.T, s *splitFixture, root, dependent, got *models.Task, cleared bool) {
	t.Helper()
	ctx := context.Background()
	outgoing, err := s.repo.GetTaskDependencies(ctx, dependent.Key)
	require.NoError(t, err)
	incoming, err := s.repo.GetTaskDependencies(ctx, root.Key)
	require.NoError(t, err)
	require.Len(t, incoming, 1)
	require.Equal(t, dependent.Key, incoming[0].Key)
	if cleared {
		require.Nil(t, got.DependsOn)
		require.Empty(t, outgoing)
	} else {
		require.Equal(t, stringPointer(`["T-E91-F01-001"]`), got.DependsOn)
		require.Len(t, outgoing, 1)
		require.Equal(t, root.Key, outgoing[0].Key)
	}
}

func TestTaskMetadataEdit_PreservesExplicitFullRowUpdate(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	task := s.task(t, "T-E91-F01-001", "explicit update", "active", 5, nil)
	task.Status = "blocked"
	task.BlockedReason = stringPointer("manual full-row reason")
	require.NoError(t, s.repo.Update(ctx, task))
	got := selectionSnapshots(t, s, task)[0]
	require.Equal(t, task.Status, got.Status)
	require.Equal(t, task.BlockedReason, got.BlockedReason)
}
