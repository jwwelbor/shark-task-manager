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

func TestDependencySelectionFindsSameEpicCrossFeatureDependents(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other feature"}, EpicID: s.feat.EpicID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, other))
	legacy := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "Legacy dependent"}, FeatureID: other.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, legacy))
	_, err := s.db.ExecContext(ctx, "UPDATE tasks SET depends_on=? WHERE id=?", fmt.Sprintf(`["%s"]`, root.Key), legacy.ID)
	require.NoError(t, err)
	related := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-002", Title: "Relationship dependent"}, FeatureID: other.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, related))
	linkDependency(t, s, related.ID, root.ID)
	require.NoError(t, s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, stringPointer("regression fixture"), configuredSelectionPolicy()))
	persisted := selectionSnapshots(t, s, legacy, related)
	for i, dependent := range []*models.Task{legacy, related} {
		requireDependencyHold(t, s, dependent, persisted[i], "dependency_hold", "Prerequisite task T-E91-F01-001 was reopened")
	}
}

func TestDependencySelectionCrossFeatureMixedPrerequisitesStopBranch(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other feature"}, EpicID: s.feat.EpicID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, other))
	foreignEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E92", Title: "Foreign"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epic.NewEpicRepository(s.db).Create(ctx, foreignEpic))
	foreignFeature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E92-F01", Title: "Foreign feature"}, EpicID: foreignEpic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, foreignFeature))
	foreign := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E92-F01-001", Title: "Foreign task"}, FeatureID: foreignFeature.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, foreign))
	mixed := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "Mixed"}, FeatureID: other.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, mixed))
	child := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-002", Title: "Child"}, FeatureID: other.ID, Status: "active", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, child))
	linkDependency(t, s, mixed.ID, root.ID)
	linkDependency(t, s, mixed.ID, foreign.ID)
	linkDependency(t, s, child.ID, mixed.ID)
	linkDependency(t, s, foreign.ID, root.ID)
	before := selectionSnapshots(t, s, mixed, child, foreign)
	require.NoError(t, s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, stringPointer("fixture"), configuredSelectionPolicy()))
	require.Equal(t, before, selectionSnapshots(t, s, mixed, child, foreign))
	requireNoSelectionHistory(t, s, mixed, child, foreign)
}

func TestDependencySelectionReleasesSameEpicCrossFeatureDependent(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "active", 5, nil)
	other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other feature"}, EpicID: s.feat.EpicID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(s.db).Create(ctx, other))
	dependent := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "Dependent"}, FeatureID: other.ID, Status: "dependency_hold", Priority: 5}
	require.NoError(t, s.repo.Create(ctx, dependent))
	_, err := s.db.ExecContext(ctx, "UPDATE tasks SET depends_on=? WHERE id=?", fmt.Sprintf(`["%s"]`, root.Key), dependent.ID)
	require.NoError(t, err)
	linkDependency(t, s, dependent.ID, root.ID)
	setSelectionReason(t, s, dependent, stringPointer("Prerequisite task T-E91-F01-001 was reopened"))
	policy := configuredSelectionPolicy()
	mutation, err := s.repo.StatusUpdateRawDetailed(ctx, models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped",
		TerminalStatuses: policy.TerminalStatuses, BlockedStatuses: policy.BlockedStatuses,
		BlockedPhaseConfigured: policy.BlockedPhaseConfigured, UnblockedStatus: "queued",
	})
	require.NoError(t, err)
	require.Equal(t, []string{dependent.Key}, mutation.UnblockedKeys)
	require.Equal(t, []models.TaskDependencyChange{{TaskID: dependent.ID, TaskKey: dependent.Key, FeatureID: dependent.FeatureID, Kind: models.TaskDependencyUnblocked}}, mutation.Changes)
	requireSelectedReleases(t, s, mutation.UnblockedKeys, []*models.Task{dependent}, "queued")
}

func TestDependencySelectionInvalidLegacyPrerequisitesStopBranch(t *testing.T) {
	for _, dependsOn := range []string{`["T-E91-F99-999"]`, `{broken`, `null`} {
		t.Run(dependsOn, func(t *testing.T) {
			ctx := context.Background()
			s := newSplitFixture(t, nil)
			root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
			dependent := dependencySelectionTask(t, s, "002", "active", root)
			child := dependencySelectionTask(t, s, "003", "active", dependent)
			_, err := s.db.ExecContext(ctx, "UPDATE tasks SET depends_on=? WHERE id=?", dependsOn, dependent.ID)
			require.NoError(t, err)
			before := selectionSnapshots(t, s, dependent, child)
			require.NoError(t, s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, stringPointer("fixture"), configuredSelectionPolicy()))
			require.Equal(t, before, selectionSnapshots(t, s, dependent, child))
			requireNoSelectionHistory(t, s, dependent, child)
		})
	}
}

func TestDependencySelectionDanglingRelationshipPreventsRelease(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "active", 5, nil)
	blocked := dependencySelectionTask(t, s, "002", "dependency_hold", root)
	eligible := dependencySelectionTask(t, s, "003", "dependency_hold", root)
	linkDependency(t, s, blocked.ID, 999999)
	for _, task := range []*models.Task{blocked, eligible} {
		setSelectionReason(t, s, task, stringPointer("Prerequisite task T-E91-F01-001 was reopened"))
	}
	before := selectionSnapshots(t, s, blocked)
	policy := configuredSelectionPolicy()
	keys, err := s.repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped",
		TerminalStatuses: policy.TerminalStatuses, BlockedStatuses: policy.BlockedStatuses,
		BlockedPhaseConfigured: policy.BlockedPhaseConfigured, UnblockedStatus: "queued",
	})
	require.NoError(t, err)
	require.Equal(t, []string{eligible.Key}, keys)
	require.Equal(t, before, selectionSnapshots(t, s, blocked))
	requireNoSelectionHistory(t, s, blocked)
	requireSelectedReleases(t, s, keys, []*models.Task{eligible}, "queued")
}

func TestDependencySelectionInvalidLegacyPrerequisitesPreventRelease(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		wantError   bool
	}{
		{"missing", `["T-E91-F99-999"]`, false},
		{"malformed", `{broken`, true},
		{"null", `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) { verifyInvalidLegacyRelease(t, tc.value, tc.wantError) })
	}
}

func verifyInvalidLegacyRelease(t *testing.T, value string, wantError bool) {
	t.Helper()
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "active", 5, nil)
	dependent := dependencySelectionTask(t, s, "002", "dependency_hold", root)
	_, err := s.db.ExecContext(ctx, "UPDATE tasks SET depends_on=? WHERE id=?", value, dependent.ID)
	require.NoError(t, err)
	setSelectionReason(t, s, dependent, stringPointer("Prerequisite task T-E91-F01-001 was reopened"))
	before := selectionSnapshots(t, s, dependent)
	policy := configuredSelectionPolicy()
	keys, err := s.repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped",
		TerminalStatuses: policy.TerminalStatuses, BlockedStatuses: policy.BlockedStatuses,
		BlockedPhaseConfigured: policy.BlockedPhaseConfigured, UnblockedStatus: "queued",
	})
	if wantError {
		require.ErrorContains(t, err, "invalid depends_on JSON")
	} else {
		require.NoError(t, err)
	}
	require.Empty(t, keys)
	require.Equal(t, before, selectionSnapshots(t, s, dependent))
	requireNoSelectionHistory(t, s, dependent)
}

func TestDependencyRegressionRejectsStaleOrdinarySource(t *testing.T) {
	for _, transactionOwned := range []bool{false, true} {
		t.Run(fmt.Sprintf("caller_transaction=%t", transactionOwned), func(t *testing.T) {
			verifyStaleDependencyRegression(t, transactionOwned)
		})
	}
}

func verifyStaleDependencyRegression(t *testing.T, transactionOwned bool) {
	t.Helper()
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	dependent := dependencySelectionTask(t, s, "002", "active", root)
	policy := configuredSelectionPolicy()
	params := models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "shipped", NewStatus: "active", Guarded: true,
		Notes:            stringPointer("fixture regression"),
		TerminalStatuses: policy.TerminalStatuses, BlockedStatuses: policy.BlockedStatuses,
		BlockedPhaseConfigured: policy.BlockedPhaseConfigured, DependencyBlockTarget: policy.BlockTarget,
	}
	update := func(p models.StatusUpdateParams) error {
		if !transactionOwned {
			_, err := s.repo.StatusUpdateRaw(ctx, p)
			return err
		}
		tx, err := s.db.BeginTxContext(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := s.repo.StatusUpdateRawWithTx(ctx, tx, p); err != nil {
			return err
		}
		return tx.Commit()
	}
	require.NoError(t, update(params))
	params.NewStatus = "queued"
	require.ErrorIs(t, update(params), models.ErrGuardedUpdateStale)
	rootHistory := singleDependencyHistory(t, s, root.ID)
	require.Equal(t, "shipped", *rootHistory.OldStatus)
	require.Equal(t, "active", rootHistory.NewStatus)
	held := selectionSnapshots(t, s, dependent)[0]
	requireDependencyHold(t, s, dependent, held, "dependency_hold", "Prerequisite task T-E91-F01-001 was reopened")
	params.OldStatus = "active"
	require.NoError(t, update(params))
	require.Equal(t, selectionSnapshots(t, s, dependent)[0], held)
	var rootCount, dependentCount int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id=?", root.ID).Scan(&rootCount))
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id=?", dependent.ID).Scan(&dependentCount))
	require.Equal(t, 2, rootCount)
	require.Equal(t, 1, dependentCount)
}

func TestTaskStatusWriteExactObservedSourceRejectsCaseOnlyRace(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "SHIPPED", 5, nil)
	params := models.StatusUpdateParams{TaskID: root.ID, TaskKey: root.Key, OldStatus: "shipped", NewStatus: "active", Guarded: true, ExactSourceStatus: true, TerminalStatuses: []string{"shipped"}}
	_, err := s.repo.StatusUpdateRaw(ctx, params)
	require.ErrorIs(t, err, models.ErrGuardedUpdateStale)
	require.Equal(t, models.TaskStatus("SHIPPED"), selectionSnapshots(t, s, root)[0].Status)
	requireNoSelectionHistory(t, s, root)
	params.ExactSourceStatus = false
	_, err = s.repo.StatusUpdateRaw(ctx, params)
	require.NoError(t, err)
}
