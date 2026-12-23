package task

import (
	"context"
	"testing"

	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestDependencySelection_TraversesHeldAliasAndStopsIneligibleBranches(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	manual := dependencySelectionTask(t, s, "002", "legacy_wait", root)
	child := dependencySelectionTask(t, s, "003", "active", manual)
	ineligible := dependencySelectionTask(t, s, "004", "legacy_wait", root)
	stopped := dependencySelectionTask(t, s, "005", "active", ineligible)
	terminal := dependencySelectionTask(t, s, "006", "legacy_done", root)
	terminalChild := dependencySelectionTask(t, s, "007", "active", terminal)
	linkDependency(t, s, ineligible.ID, 999999)
	linkDependency(t, s, root.ID, child.ID) // cycle back to the reopened task
	setSelectionReason(t, s, manual, stringPointer("waiting on customer"))
	setSelectionReason(t, s, ineligible, nil)
	before := selectionSnapshots(t, s, manual, ineligible, stopped, terminal, terminalChild)
	require.Equal(t, models.TaskStatus("legacy_wait"), before[0].Status)
	require.Equal(t, models.TaskStatus("legacy_done"), before[3].Status)

	err := s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, stringPointer("regression fixture"), configuredSelectionPolicy())
	require.NoError(t, err)

	persisted := selectionSnapshots(t, s, root, child)
	require.Equal(t, models.TaskStatus("active"), persisted[0].Status)
	require.Nil(t, persisted[0].BlockedReason)
	rootHistory := singleDependencyHistory(t, s, root.ID)
	require.Equal(t, "active", rootHistory.NewStatus)
	require.Equal(t, "shipped", *rootHistory.OldStatus)
	require.Equal(t, before, selectionSnapshots(t, s, manual, ineligible, stopped, terminal, terminalChild))
	requireNoSelectionHistory(t, s, manual, ineligible, stopped, terminal, terminalChild)
	requireDependencyHold(t, s, child, persisted[1], "dependency_hold", "Prerequisite task T-E91-F01-001 was reopened")
}

func TestDependencySelection_EmptyAndAmbiguousTargets(t *testing.T) {
	for _, tc := range []struct {
		name      string
		primaries []string
	}{
		{name: "empty phase"},
		{name: "no primary"},
		{name: "two primaries", primaries: []string{"awaiting_customer", "dependency_hold"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s, root, dependent := newDependencyReopenFixture(t)
			policy := configuredSelectionPolicy()
			policy.BlockTarget = ""
			var cause *cfgworkflow.AmbiguousSelectionError
			if tc.name == "empty phase" {
				policy.BlockedStatuses = nil
			} else {
				cause = &cfgworkflow.AmbiguousSelectionError{Selection: "blocked phase", Candidates: policy.BlockedStatuses, Primaries: tc.primaries}
				policy.BlockTargetError = &models.DependencyHoldSelectionError{Cause: cause}
			}
			before := selectionSnapshots(t, s, dependent)
			err := s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, stringPointer("regression fixture"), policy)
			if cause == nil {
				require.NoError(t, err)
				require.Equal(t, "active", singleDependencyHistory(t, s, root.ID).NewStatus)
			} else {
				var selection *models.DependencyHoldSelectionError
				require.ErrorAs(t, err, &selection)
				require.ErrorIs(t, err, cause)
				requireDependencyReopenRolledBack(t, s, root, dependent)
			}
			require.Equal(t, before, selectionSnapshots(t, s, dependent))
			requireNoSelectionHistory(t, s, dependent)
		})
	}
}

func TestDependencySelection_AmbiguityDoesNotAffectAlreadyHeldDependent(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "shipped", 5, nil)
	dependent := dependencySelectionTask(t, s, "002", "legacy_wait", root)
	setSelectionReason(t, s, dependent, nil)
	before := selectionSnapshots(t, s, dependent)
	policy := configuredSelectionPolicy()
	policy.BlockTarget = ""
	policy.BlockTargetError = &models.DependencyHoldSelectionError{Cause: &cfgworkflow.AmbiguousSelectionError{
		Selection: "blocked phase", Candidates: []string{"awaiting_customer", "dependency_hold"},
	}}

	err := s.repo.ReopenTaskWithAutoBlockWithPolicy(ctx, root.ID, nil, stringPointer("regression fixture"), policy)
	require.NoError(t, err)
	require.Equal(t, "active", singleDependencyHistory(t, s, root.ID).NewStatus)
	require.Equal(t, before, selectionSnapshots(t, s, dependent))
	requireNoSelectionHistory(t, s, dependent)
}

func TestDependencySelection_ExistingReleaseRequiresPhaseAndHistoricalMarker(t *testing.T) {
	for _, tc := range []struct {
		name          string
		policy        models.TaskDependencyStatusPolicy
		releaseStatus string
	}{
		{"legacy defaults", models.TaskDependencyStatusPolicy{}, "completed"},
		{"configured phase", configuredSelectionPolicy(), "shipped"},
		{"configured empty", models.TaskDependencyStatusPolicy{BlockedPhaseConfigured: true}, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) { verifyHistoricalHoldSelection(t, tc.policy, tc.releaseStatus) })
	}
}

func verifyHistoricalHoldSelection(t *testing.T, policy models.TaskDependencyStatusPolicy, releaseStatus string) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "active", 5, nil)
	alias := dependencySelectionTask(t, s, "002", "legacy_wait", root)
	secondary := dependencySelectionTask(t, s, "003", "awaiting_customer", root)
	literal := dependencySelectionTask(t, s, "004", "blocked", root)
	manual := dependencySelectionTask(t, s, "005", "legacy_wait", root)
	reasonless := dependencySelectionTask(t, s, "006", "awaiting_customer", root)
	setSelectionReason(t, s, alias, stringPointer("Auto-blocked: historical"))
	setSelectionReason(t, s, secondary, stringPointer("Prerequisite task T-E91-F01-001 was reopened"))
	setSelectionReason(t, s, literal, stringPointer("Auto-blocked: historical"))
	setSelectionReason(t, s, manual, stringPointer("manual reason mentions Auto-blocked: here"))
	setSelectionReason(t, s, reasonless, nil)

	params := models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: models.TaskStatus(releaseStatus),
		BlockedPhaseConfigured: policy.BlockedPhaseConfigured, BlockedStatuses: policy.BlockedStatuses,
		TerminalStatuses: policy.TerminalStatuses,
	}
	released, held := []*models.Task{literal}, []*models.Task{alias, secondary, manual, reasonless}
	target := "todo"
	switch {
	case len(policy.BlockedStatuses) != 0:
		params.UnblockedStatus = "queued"
		released, held = []*models.Task{alias, secondary}, []*models.Task{literal, manual, reasonless}
		target = "queued"
	case policy.BlockedPhaseConfigured:
		released, held = nil, append(held, literal)
	}
	before := selectionSnapshots(t, s, held...)
	keys, err := s.repo.StatusUpdateRaw(ctx, params)
	require.NoError(t, err)
	requireSelectedReleases(t, s, keys, released, target)
	require.Equal(t, before, selectionSnapshots(t, s, held...))
	requireNoSelectionHistory(t, s, held...)
}

func TestDependencySelection_FreshManualHoldClearsOnlyReservedMarker(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "active", 5, nil)
	manual := dependencySelectionTask(t, s, "002", "active", root)
	setSelectionReason(t, s, manual, stringPointer("Auto-blocked: stale marker"))
	reason := "waiting for a customer response"
	before := selectionSnapshots(t, s, manual)[0]

	_, err := s.repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: manual.ID, TaskKey: manual.Key, OldStatus: "active", NewStatus: "awaiting_customer",
		BlockedStatuses: configuredSelectionPolicy().BlockedStatuses, BlockedPhaseConfigured: true,
		BlockedAt: before.BlockedAt, RejectionReason: &reason,
	})
	require.NoError(t, err)
	held := selectionSnapshots(t, s, manual)[0]
	require.Equal(t, models.TaskStatus("awaiting_customer"), held.Status)
	require.Nil(t, held.BlockedReason)
	require.Equal(t, before.BlockedAt, held.BlockedAt)
	hist := NewTaskHistoryRepository(s.db)
	history, err := hist.ListByTask(ctx, manual.ID)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, &reason, history[0].RejectionReason)

	keys, err := s.repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped",
		TerminalStatuses: []string{"shipped"}, BlockedStatuses: configuredSelectionPolicy().BlockedStatuses,
		BlockedPhaseConfigured: true,
	})
	require.NoError(t, err)
	require.Empty(t, keys)
	require.Equal(t, held, selectionSnapshots(t, s, manual)[0])
	after, err := hist.ListByTask(ctx, manual.ID)
	require.NoError(t, err)
	require.Equal(t, history, after)
}

func configuredSelectionPolicy() models.TaskDependencyStatusPolicy {
	return models.TaskDependencyStatusPolicy{
		TerminalStatuses:       []string{"shipped", "legacy_done"},
		BlockedStatuses:        []string{"awaiting_customer", "dependency_hold", "legacy_wait"},
		BlockedPhaseConfigured: true, BlockTarget: "dependency_hold", ReopenStatus: "active",
	}
}

func dependencySelectionTask(t *testing.T, s *splitFixture, suffix, status string, prerequisite *models.Task) *models.Task {
	t.Helper()
	dependent := s.task(t, "T-E91-F01-"+suffix, "dependent", status, 5, nil)
	linkDependency(t, s, dependent.ID, prerequisite.ID)
	return dependent
}

func stringPointer(value string) *string { return &value }

func setSelectionReason(t *testing.T, s *splitFixture, task *models.Task, reason *string) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(), `UPDATE tasks
		SET blocked_reason = ?, blocked_at = '2026-01-01 00:00:00' WHERE id = ?`, reason, task.ID)
	require.NoError(t, err)
}

func selectionSnapshots(t *testing.T, s *splitFixture, tasks ...*models.Task) []*models.Task {
	t.Helper()
	var snapshots []*models.Task
	for _, task := range tasks {
		got, err := s.repo.GetByID(context.Background(), task.ID)
		require.NoError(t, err)
		snapshots = append(snapshots, got)
	}
	return snapshots
}

func requireNoSelectionHistory(t *testing.T, s *splitFixture, tasks ...*models.Task) {
	t.Helper()
	for _, task := range tasks {
		history, err := NewTaskHistoryRepository(s.db).ListByTask(context.Background(), task.ID)
		require.NoError(t, err)
		require.Empty(t, history, task.Key)
	}
}

func requireDependencyHold(t *testing.T, s *splitFixture, task, persisted *models.Task, target, marker string) {
	t.Helper()
	require.Equal(t, models.TaskStatus(target), persisted.Status)
	require.Equal(t, &marker, persisted.BlockedReason)
	require.True(t, persisted.BlockedAt.Valid)
	history := singleDependencyHistory(t, s, task.ID)
	require.Equal(t, "active", *history.OldStatus)
	require.Equal(t, target, history.NewStatus)
	require.Equal(t, marker, *history.Notes)
	var forced bool
	require.NoError(t, s.db.QueryRowContext(context.Background(), "SELECT forced FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", task.ID).Scan(&forced))
	require.False(t, forced)
}

func requireSelectedReleases(t *testing.T, s *splitFixture, keys []string, released []*models.Task, target string) {
	t.Helper()
	var expected []string
	for _, task := range released {
		expected = append(expected, task.Key)
	}
	require.ElementsMatch(t, expected, keys)
	for _, task := range released {
		got := selectionSnapshots(t, s, task)[0]
		require.Equal(t, models.TaskStatus(target), got.Status)
		require.Nil(t, got.BlockedReason)
		require.False(t, got.BlockedAt.Valid)
		history := singleDependencyHistory(t, s, task.ID)
		require.Equal(t, string(task.Status), *history.OldStatus)
		require.Equal(t, target, history.NewStatus)
	}
}
