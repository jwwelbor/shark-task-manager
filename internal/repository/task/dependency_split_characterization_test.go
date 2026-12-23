package task

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestTaskDependencyRead_PreservesLegacyOrderAndDeduplicatesRelationships(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	first := s.task(t, "T-E91-F01-001", "first", "completed", 5, nil)
	second := s.task(t, "T-E91-F01-002", "second", "completed", 5, nil)
	third := s.task(t, "T-E91-F01-003", "third", "completed", 5, nil)
	dependent := s.task(t, "T-E91-F01-004", "dependent", "todo", 5, nil)
	setLegacyDependencies(t, s, dependent.ID, `["T-E91-F01-002","T-E91-F01-001"]`)
	linkDependency(t, s, dependent.ID, second.ID)
	linkDependency(t, s, dependent.ID, third.ID)

	dependencies, err := s.repo.GetTaskDependencies(ctx, dependent.Key)
	require.NoError(t, err)
	var keys []string
	for _, prerequisite := range dependencies {
		keys = append(keys, prerequisite.Key)
	}
	require.Equal(t, []string{second.Key, first.Key, third.Key}, keys)
}

func TestTaskDependencyRecovery_PreservesLegacyFirstKeysAndSingleHistory(t *testing.T) {
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "completed", 5, nil)
	relation := s.task(t, "T-E91-F01-002", "relationship only", "blocked", 5, nil)
	legacy := s.task(t, "T-E91-F01-003", "both edge stores", "blocked", 5, nil)
	setLegacyDependencies(t, s, legacy.ID, `["T-E91-F01-001"]`)
	linkDependency(t, s, relation.ID, root.ID)
	linkDependency(t, s, legacy.ID, root.ID)
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET blocked_reason = 'Auto-blocked: fixture',
		blocked_at = '2026-01-01 00:00:00' WHERE id IN (?, ?)`, relation.ID, legacy.ID)
	require.NoError(t, err)

	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	keys, err := s.repo.AutoUnblockDependents(ctx, tx, root.Key, nil)
	require.NoError(t, err)
	require.Equal(t, []string{legacy.Key, relation.Key}, keys)
	require.NoError(t, tx.Commit())
	for _, task := range []*models.Task{legacy, relation} {
		got, err := s.repo.GetByID(ctx, task.ID)
		require.NoError(t, err)
		require.Equal(t, models.TaskStatus("todo"), got.Status)
		require.Nil(t, got.BlockedReason)
		require.False(t, got.BlockedAt.Valid)
		history := singleDependencyHistory(t, s, task.ID)
		require.Equal(t, "blocked", *history.OldStatus)
		require.Equal(t, "todo", history.NewStatus)
		require.Equal(t, "Auto-unblocked: all dependencies satisfied", *history.Notes)
	}
}

func TestTaskDependencyRecovery_RetainsHoldOnInvalidLegacyPrerequisites(t *testing.T) {
	for _, tc := range []struct {
		name, legacy, wantError, rootStatus string
	}{
		{"missing", `["T-E91-F01-999"]`, "", "completed"},
		{"malformed", `[`, "invalid depends_on JSON for T-E91-F01-002", "todo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := newSplitFixture(t, nil)
			root := s.task(t, "T-E91-F01-001", "root", "todo", 5, nil)
			dependent := s.task(t, "T-E91-F01-002", "dependent", "blocked", 5, nil)
			linkDependency(t, s, dependent.ID, root.ID)
			const marker = "Auto-blocked: fixture"
			_, err := s.db.ExecContext(ctx, `UPDATE tasks SET depends_on = ?, blocked_reason = ?,
				blocked_at = '2026-01-01 00:00:00' WHERE id = ?`, tc.legacy, marker, dependent.ID)
			require.NoError(t, err)
			before, err := s.repo.GetByID(ctx, dependent.ID)
			require.NoError(t, err)

			keys, err := s.repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
				TaskID: root.ID, TaskKey: root.Key, OldStatus: "todo", NewStatus: "completed",
			})
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantError)
			}
			require.Empty(t, keys)
			updatedRoot, err := s.repo.GetByID(ctx, root.ID)
			require.NoError(t, err)
			require.Equal(t, models.TaskStatus(tc.rootStatus), updatedRoot.Status)
			updatedDependent, err := s.repo.GetByID(ctx, dependent.ID)
			require.NoError(t, err)
			require.Equal(t, before, updatedDependent)
			history, err := NewTaskHistoryRepository(s.db).ListByTask(ctx, dependent.ID)
			require.NoError(t, err)
			require.Empty(t, history)
		})
	}
}

func TestTaskDependencyReopen_CallerControlsRollback(t *testing.T) {
	ctx := context.Background()
	s, root, dependent := newDependencyReopenFixture(t)
	tx, err := s.db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	require.NoError(t, s.repo.ReopenTaskWithAutoBlockWithTx(ctx, tx, root.ID, nil, nil))
	var status string
	var reason sql.NullString
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT status, blocked_reason FROM tasks WHERE id = ?", dependent.ID).Scan(&status, &reason))
	require.Equal(t, "blocked", status)
	require.Equal(t, sql.NullString{String: "Prerequisite task T-E91-F01-001 was reopened", Valid: true}, reason)
	require.NoError(t, tx.Rollback())
	requireDependencyReopenRolledBack(t, s, root, dependent)
}

func TestTaskDependencyReopen_OwnedTransactionRollsBackOnDependentHistoryError(t *testing.T) {
	ctx := context.Background()
	s, root, dependent := newDependencyReopenFixture(t)
	_, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_dependency_history
		BEFORE INSERT ON entity_history WHEN NEW.entity_type = 'task' AND NEW.to_status = 'blocked'
		BEGIN SELECT RAISE(ABORT, 'dependent audit rejected'); END`)
	require.NoError(t, err)

	err = s.repo.ReopenTaskWithAutoBlock(ctx, root.ID, nil, nil)
	require.ErrorContains(t, err, "failed to block dependent T-E91-F01-002: failed to create history record:")
	require.ErrorContains(t, err, "dependent audit rejected")
	requireDependencyReopenRolledBack(t, s, root, dependent)
}

func setLegacyDependencies(t *testing.T, s *splitFixture, taskID int64, dependencies string) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(), "UPDATE tasks SET depends_on = ? WHERE id = ?", dependencies, taskID)
	require.NoError(t, err)
}

func linkDependency(t *testing.T, s *splitFixture, dependentID, prerequisiteID int64) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(), `INSERT INTO entity_relationships
		(from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		VALUES ('task', ?, 'task', ?, 'depends_on')`, dependentID, prerequisiteID)
	require.NoError(t, err)
}

func singleDependencyHistory(t *testing.T, s *splitFixture, taskID int64) *models.TaskHistory {
	t.Helper()
	history, err := NewTaskHistoryRepository(s.db).ListByTask(context.Background(), taskID)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.NotNil(t, history[0].OldStatus)
	require.NotNil(t, history[0].Notes)
	return history[0]
}

func newDependencyReopenFixture(t *testing.T) (*splitFixture, *models.Task, *models.Task) {
	t.Helper()
	ctx := context.Background()
	s := newSplitFixture(t, nil)
	root := s.task(t, "T-E91-F01-001", "root", "completed", 5, nil)
	dependent := s.task(t, "T-E91-F01-002", "dependent", "todo", 5, nil)
	linkDependency(t, s, dependent.ID, root.ID)
	_, err := s.db.ExecContext(ctx, "UPDATE tasks SET completed_at = '2026-01-01 00:00:00' WHERE id = ?", root.ID)
	require.NoError(t, err)
	root, err = s.repo.GetByID(ctx, root.ID)
	require.NoError(t, err)
	return s, root, dependent
}

func requireDependencyReopenRolledBack(t *testing.T, s *splitFixture, root, dependent *models.Task) {
	t.Helper()
	ctx := context.Background()
	for _, before := range []*models.Task{root, dependent} {
		got, err := s.repo.GetByID(ctx, before.ID)
		require.NoError(t, err)
		require.Equal(t, before.Status, got.Status)
		require.Equal(t, before.CompletedAt, got.CompletedAt)
		require.False(t, got.BlockedAt.Valid)
		require.Nil(t, got.BlockedReason)
		history, err := NewTaskHistoryRepository(s.db).ListByTask(ctx, before.ID)
		require.NoError(t, err)
		require.Empty(t, history)
	}
}
