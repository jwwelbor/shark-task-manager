package task

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/stretchr/testify/require"
)

func TestMixedEpicDependencyCompletionOrdersDoNotExpandCascade(t *testing.T) {
	for _, foreignFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("foreign_first=%t", foreignFirst), func(t *testing.T) { b115MixedCompletionOrder(t, foreignFirst) })
	}
}
func b115MixedCompletionOrder(t *testing.T, foreignFirst bool) {
	t.Helper()
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	local := s.task(t, "T-E91-F01-001", "local", "shipped", 5, nil)
	mixed := s.task(t, "T-E91-F01-002", "mixed", "active", 5, nil)
	child := s.task(t, "T-E91-F01-003", "child", "active", 5, nil)
	manual := s.task(t, "T-E91-F01-004", "manual", "dependency_hold", 5, nil)
	setSelectionReason(t, s, manual, stringPointer("Manual hold"))
	foreignEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E92", Title: "Foreign"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epic.NewEpicRepository(s.db).Create(ctx, foreignEpic))
	foreignFeature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E92-F01", Title: "Foreign"}, EpicID: foreignEpic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, foreignFeature))
	foreign := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E92-F01-001", Title: "Foreign"}, FeatureID: foreignFeature.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, foreign))
	for _, dependent := range []*models.Task{mixed, manual} {
		linkDependency(t, s, dependent.ID, local.ID)
		linkDependency(t, s, dependent.ID, foreign.ID)
	}
	linkDependency(t, s, child.ID, mixed.ID)
	before := selectionSnapshots(t, s, mixed, child, manual)
	b115MixedTransition(t, s, local, "shipped", "active")
	require.Equal(t, before, selectionSnapshots(t, s, mixed, child, manual))
	requireNoSelectionHistory(t, s, mixed, child, manual)
	order := []*models.Task{local, foreign}
	if foreignFirst {
		order = []*models.Task{foreign, local}
	}
	for _, root := range order {
		b115MixedTransition(t, s, root, "active", "shipped")
		require.Equal(t, before, selectionSnapshots(t, s, mixed, child, manual))
		requireNoSelectionHistory(t, s, mixed, child, manual)
	}
}
func b115MixedTransition(t *testing.T, s *splitFixture, root *models.Task, from, to string) {
	t.Helper()
	policy := configuredSelectionPolicy()
	result, err := s.repo.StatusUpdateRawDetailed(context.Background(), models.StatusUpdateParams{TaskID: root.ID, TaskKey: root.Key, OldStatus: from, NewStatus: models.TaskStatus(to), Guarded: true, TerminalStatuses: policy.TerminalStatuses, BlockedStatuses: policy.BlockedStatuses, BlockedPhaseConfigured: policy.BlockedPhaseConfigured, DependencyBlockTarget: policy.BlockTarget, UnblockedStatus: "queued"})
	require.NoError(t, err)
	require.Empty(t, result.Changes)
	require.Empty(t, result.UnblockedKeys)
}
