package task

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/stretchr/testify/require"
)

func TestBatchDependenciesReleaseOnceAfterAllRootsComplete(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	a := s.task(t, "T-E91-F01-001", "A", "active", 5, nil)
	b := s.task(t, "T-E91-F01-002", "B", "active", 5, nil)
	other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other"}, EpicID: s.feat.EpicID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, other))
	dependent := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "Dependent"}, FeatureID: other.ID, Status: "dependency_hold", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, dependent))
	linkDependency(t, s, dependent.ID, a.ID)
	linkDependency(t, s, dependent.ID, b.ID)
	setSelectionReason(t, s, dependent, stringPointer("Prerequisite task T-E91-F01-001 was reopened"))
	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, "UPDATE tasks SET status='shipped' WHERE id IN (?,?)", a.ID, b.ID)
	require.NoError(t, err)
	policy := configuredSelectionPolicy()
	policy.UnblockedStatus = "queued"
	result, err := s.repo.ApplyTaskDependencyTransitionsWithTx(ctx, tx, []models.TaskStatusTransition{
		{TaskID: b.ID, TaskKey: b.Key, FeatureID: b.FeatureID, From: "active", To: "shipped"},
		{TaskID: a.ID, TaskKey: a.Key, FeatureID: a.FeatureID, From: "active", To: "shipped"},
	}, []string{a.Key, b.Key}, policy)
	require.NoError(t, err)
	require.Equal(t, []string{dependent.Key}, result.UnblockedKeys)
	require.Equal(t, []models.TaskDependencyChange{{TaskID: dependent.ID, TaskKey: dependent.Key, FeatureID: other.ID, Kind: models.TaskDependencyUnblocked}}, result.Changes)
	require.NoError(t, tx.Commit())
	requireSelectedReleases(t, s, result.UnblockedKeys, []*models.Task{dependent}, "queued")
}

func TestBatchDependenciesProtectExplicitTargetsAndDeduplicateHolds(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	a := s.task(t, "T-E91-F01-001", "A", "shipped", 5, nil)
	b := s.task(t, "T-E91-F01-002", "B", "shipped", 5, nil)
	protected := dependencySelectionTask(t, s, "003", "active", a)
	other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other"}, EpicID: s.feat.EpicID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, other))
	dependent := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "Dependent"}, FeatureID: other.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, dependent))
	linkDependency(t, s, dependent.ID, a.ID)
	linkDependency(t, s, dependent.ID, b.ID)
	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, "UPDATE tasks SET status='completed' WHERE id IN (?,?,?)", a.ID, b.ID, protected.ID)
	require.NoError(t, err)
	result, err := s.repo.ApplyTaskDependencyTransitionsWithTx(ctx, tx, []models.TaskStatusTransition{
		{TaskID: b.ID, TaskKey: b.Key, FeatureID: b.FeatureID, From: "shipped", To: "completed"},
		{TaskID: a.ID, TaskKey: a.Key, FeatureID: a.FeatureID, From: "shipped", To: "completed"},
		{TaskID: protected.ID, TaskKey: protected.Key, FeatureID: protected.FeatureID, From: "active", To: "completed"},
	}, []string{a.Key, b.Key, protected.Key}, configuredSelectionPolicy())
	require.NoError(t, err)
	require.Empty(t, result.UnblockedKeys)
	require.Equal(t, []models.TaskDependencyChange{{TaskID: dependent.ID, TaskKey: dependent.Key, FeatureID: other.ID, Kind: models.TaskDependencyBlocked}}, result.Changes)
	require.NoError(t, tx.Commit())
	persisted := selectionSnapshots(t, s, protected, dependent)
	require.Equal(t, models.TaskStatus("completed"), persisted[0].Status)
	requireNoSelectionHistory(t, s, protected)
	requireDependencyHold(t, s, dependent, persisted[1], "dependency_hold", "Prerequisite task T-E91-F01-001 was reopened")
}

func TestBatchRegressionTraversesProtectedNonterminalChild(t *testing.T) {
	for _, old := range []string{"active", "shipped", "legacy_done"} {
		t.Run(old, func(t *testing.T) { checkProtectedBatchTraversal(t, old) })
	}
}

func checkProtectedBatchTraversal(t *testing.T, old string) {
	t.Helper()
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	intermediary := s.task(t, "T-E91-F01-002", "intermediary", old, 5, nil)
	linkDependency(t, s, intermediary.ID, root.ID)
	other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other"}, EpicID: s.feat.EpicID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, other))
	dependent := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "Dependent"}, FeatureID: other.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, dependent))
	linkDependency(t, s, dependent.ID, intermediary.ID)
	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec(`UPDATE tasks SET status='completed' WHERE id IN (?,?)`, root.ID, intermediary.ID)
	require.NoError(t, err)
	policy := configuredSelectionPolicy()
	policy.TerminalStatuses = append(policy.TerminalStatuses, "legacy_done")
	result, err := s.repo.ApplyTaskDependencyTransitionsWithTx(ctx, tx, []models.TaskStatusTransition{
		{TaskID: root.ID, TaskKey: root.Key, FeatureID: root.FeatureID, From: "shipped", To: "completed"},
		{TaskID: intermediary.ID, TaskKey: intermediary.Key, FeatureID: intermediary.FeatureID, From: models.TaskStatus(old), To: "completed"},
	}, []string{root.Key, intermediary.Key}, policy)
	require.NoError(t, err)
	require.Equal(t, []models.TaskDependencyChange{{TaskID: dependent.ID, TaskKey: dependent.Key, FeatureID: other.ID, Kind: models.TaskDependencyBlocked}}, result.Changes)
	require.NoError(t, tx.Commit())
	persisted := selectionSnapshots(t, s, intermediary, dependent)
	require.Equal(t, models.TaskStatus("completed"), persisted[0].Status)
	requireNoSelectionHistory(t, s, intermediary)
	requireDependencyHold(t, s, dependent, persisted[1], "dependency_hold", "Prerequisite task T-E91-F01-001 was reopened")
}

func TestFeatureBatchRejectsMixedDestinations(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	first := s.task(t, "T-E91-F01-001", "first", "shipped", 5, nil)
	second := s.task(t, "T-E91-F01-002", "second", "shipped", 5, nil)
	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = s.repo.ApplyTaskDependencyTransitionsWithTx(ctx, tx, []models.TaskStatusTransition{
		{TaskID: first.ID, TaskKey: first.Key, FeatureID: first.FeatureID, From: "active", To: "shipped"},
		{TaskID: second.ID, TaskKey: second.Key, FeatureID: second.FeatureID, From: "shipped", To: "active"},
	}, nil, configuredSelectionPolicy())
	require.ErrorContains(t, err, "mixed destination statuses")
}

func TestBatchRecoveryRechecksWhenReleasedPrerequisiteBecomesTerminal(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	a := s.task(t, "T-E91-F01-001", "A", "shipped", 5, nil)
	b := s.task(t, "T-E91-F01-002", "B", "shipped", 5, nil)
	x := s.task(t, "T-E91-F01-003", "X", "dependency_hold", 5, nil)
	y := s.task(t, "T-E91-F01-004", "Y", "dependency_hold", 5, nil)
	linkDependency(t, s, x.ID, b.ID)
	linkDependency(t, s, y.ID, a.ID)
	linkDependency(t, s, y.ID, b.ID)
	linkDependency(t, s, y.ID, x.ID)
	setSelectionReason(t, s, x, stringPointer("Auto-blocked: waiting"))
	setSelectionReason(t, s, y, stringPointer("Auto-blocked: waiting"))
	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	graph, err := loadDependencyGraph(ctx, tx, a.Key)
	require.NoError(t, err)
	// Fix the observed edge order: X is released before Y is reconsidered on B.
	graph.relationshipChildren[b.ID] = []*models.Task{graph.byID[x.ID], graph.byID[y.ID]}
	policy := models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped"}, BlockedPhaseConfigured: true, BlockedStatuses: []string{"dependency_hold"}, UnblockedStatus: "shipped"}
	checked := map[string]bool{}
	first, err := s.repo.autoUnblockFromGraph(ctx, tx, graph, a.Key, policy, nil, checked)
	require.NoError(t, err)
	require.Empty(t, first.UnblockedKeys)
	second, err := s.repo.autoUnblockFromGraph(ctx, tx, graph, b.Key, policy, nil, checked)
	require.NoError(t, err)
	require.Equal(t, []string{x.Key, y.Key}, second.UnblockedKeys)
	require.NoError(t, tx.Commit())
	requireSelectedReleases(t, s, second.UnblockedKeys, []*models.Task{x, y}, "shipped")
}
