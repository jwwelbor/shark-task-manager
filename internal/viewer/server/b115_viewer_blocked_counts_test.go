package server

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115DependencyHoldUpdatesViewerBlockedCounts(t *testing.T) {
	f := b115MetadataRaceFixture(t, false)
	// A manual reason counts even on a nonblocked status; automatic recovery
	// must leave it alone throughout the regression/completion cycle.
	_, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,blocked_reason) VALUES (?,'T-E01-F01-003','Manual','todo',5,'general','Manual hold')`, f.featureID)
	require.NoError(t, err)
	b115AssertViewerBlockedCounts(t, f, 1)
	_, err = f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "todo", services.TransitionOptions{Force: true, Reason: "regression"})
	require.NoError(t, err)
	b115AssertViewerBlockedCounts(t, f, 2)
	_, err = f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "completed", services.TransitionOptions{Force: true, Reason: "recovery"})
	require.NoError(t, err)
	b115AssertViewerBlockedCounts(t, f, 1)
	var reason string
	require.NoError(t, f.db.QueryRow(`SELECT blocked_reason FROM tasks WHERE key='T-E01-F01-003'`).Scan(&reason))
	require.Equal(t, "Manual hold", reason)
}
func b115AssertViewerBlockedCounts(t *testing.T, f *progressCoherencyFixture, want int) {
	t.Helper()
	summary, err := f.services.ViewerService.Summary(context.Background())
	require.NoError(t, err)
	require.Equal(t, want, summary.Tasks.BlockedCount)
	hierarchy, err := f.services.ViewerService.Hierarchy(context.Background(), services.HierarchyOptions{})
	require.NoError(t, err)
	require.Len(t, hierarchy.Epics, 1)
	require.Len(t, hierarchy.Epics[0].Features, 1)
	require.Equal(t, want, hierarchy.Epics[0].Features[0].BlockedCount)
}
