package task

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

func newTaskOwnershipDB(t *testing.T) (*dbconn.DB, *TaskRepository, *TaskHistoryRepository, int64) {
	t.Helper()
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := dbconn.NewDB(raw)
	res, err := raw.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E77', 'E77', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = raw.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E77-F01', 'F01', 'active')`, epicID)
	require.NoError(t, err)
	featureID, err := res.LastInsertId()
	require.NoError(t, err)
	return db, NewTaskRepository(db), NewTaskHistoryRepository(db), featureID
}

func TestTaskRepository_SkipHistoryAndDirectMethods_TC_F02_003(t *testing.T) {
	ctx := context.Background()
	db, repo, _, featureID := newTaskOwnershipDB(t)
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-001", Title: "Direct"}, FeatureID: featureID, Status: "todo", Priority: 5}
	require.NoError(t, repo.Create(ctx, tk))

	// Explicit SkipHistory: true writes 0 rows in both tables.
	_, err := repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: tk.ID, TaskKey: tk.Key, OldStatus: "todo", NewStatus: "in_progress", SkipHistory: true,
	})
	require.NoError(t, err)
	var ehCount, thCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, tk.ID).Scan(&ehCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history WHERE task_id=?`, tk.ID).Scan(&thCount))
	require.Zero(t, ehCount)
	require.Zero(t, thCount)

	// Stale guarded update writes 0 rows.
	_, err = repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: tk.ID, TaskKey: tk.Key, OldStatus: "todo", NewStatus: "completed", Guarded: true,
	})
	require.ErrorIs(t, err, ErrGuardedUpdateStale)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, tk.ID).Scan(&ehCount))
	require.Zero(t, ehCount)

	// Direct StatusUpdateRaw (default SkipHistory: false) persists notes/rejectionReason/force verbatim to entity_history.
	notes := "explicit note"
	reason := "explicit reason"
	agent := "direct-agent"
	_, err = repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: tk.ID, TaskKey: tk.Key, OldStatus: "in_progress", NewStatus: "completed",
		Agent: &agent, Notes: &notes, RejectionReason: &reason, Force: true,
	})
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history WHERE task_id=?`, tk.ID).Scan(&thCount))
	require.Zero(t, thCount)

	var gotNotes, gotReason, gotBy string
	var gotForced int
	var gotChangedAt string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT notes, rejection_reason, changed_by, forced, CAST(changed_at AS TEXT) FROM entity_history WHERE entity_type='task' AND entity_id=?`, tk.ID).
		Scan(&gotNotes, &gotReason, &gotBy, &gotForced, &gotChangedAt))
	require.Equal(t, notes, gotNotes)
	require.Equal(t, reason, gotReason)
	require.Equal(t, agent, gotBy)
	require.Equal(t, 1, gotForced)
	_, err = time.Parse(dbconn.TimeFormat, gotChangedAt)
	require.NoError(t, err, "changed_at must use canonical dbconn.FormatTime layout: %s", gotChangedAt)
}

func seedMixedHistoryIsolationRows(
	t *testing.T,
	ctx context.Context,
	db *dbconn.DB,
	historyRepo *TaskHistoryRepository,
	taskID int64,
) (*models.TaskHistory, string) {
	t.Helper()
	// Seed noise row for another entity_type with the same entity_id.
	_, err := db.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, rejection_reason, changed_at)
		VALUES ('bug', ?, 'reported', 'closed', 'bug-agent', 'bug noise', 'bug rej', '2026-06-01 12:00:00+00:00')`, taskID)
	require.NoError(t, err)

	// Seed task rows with mixed timestamp formats (CURRENT_TIMESTAMP-like, +0000 UTC, canonical dbconn.FormatTime).
	_, err = db.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, changed_at) VALUES
		('task', ?, 'todo', 'in_progress', 'a1', 'bare', '2026-06-01 10:00:00'),
		('task', ?, 'in_progress', 'ready_for_review', 'a1', 'legacy-utc', '2026-06-01 12:00:00 +0000 UTC')`, taskID, taskID)
	require.NoError(t, err)

	rej := "missing tests"
	old := "ready_for_review"
	agent := "reviewer"
	h := &models.TaskHistory{
		TaskID: taskID, OldStatus: &old, NewStatus: "in_progress", Agent: &agent, RejectionReason: &rej,
		Timestamp: time.Date(2026, 6, 1, 14, 0, 0, 0, time.UTC),
	}
	require.NoError(t, historyRepo.Create(ctx, h))
	require.Positive(t, h.ID)
	return h, rej
}

func TestTaskHistoryRepository_EntityHistoryIsolationAndSince_TC_F02_007(t *testing.T) {
	ctx := context.Background()
	db, repo, historyRepo, featureID := newTaskOwnershipDB(t)
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-002", Title: "History"}, FeatureID: featureID, Status: "todo", Priority: 5}
	require.NoError(t, repo.Create(ctx, tk))

	h, rej := seedMixedHistoryIsolationRows(t, ctx, db, historyRepo, tk.ID)

	var thCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history`).Scan(&thCount))
	require.Zero(t, thCount)

	byTask, err := historyRepo.ListByTask(ctx, tk.ID)
	require.NoError(t, err)
	require.Len(t, byTask, 3)

	recent, err := historyRepo.ListRecent(ctx, 10)
	require.NoError(t, err)
	require.Len(t, recent, 3)

	byKey, err := historyRepo.GetHistoryByTaskKey(ctx, tk.Key)
	require.NoError(t, err)
	require.Len(t, byKey, 3)

	got, err := historyRepo.GetByID(ctx, h.ID)
	require.NoError(t, err)
	require.Equal(t, rej, *got.RejectionReason)

	rejs, err := historyRepo.GetRejectionHistoryForTask(ctx, tk.ID)
	require.NoError(t, err)
	require.Len(t, rejs, 1)
	require.Equal(t, rej, *rejs[0].RejectionReason)

	since := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	filtered, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Since: &since, Limit: 10})
	require.NoError(t, err)
	require.Len(t, filtered, 2, "must include legacy +0000 UTC boundary row and canonical row, excluding earlier bare row and bug noise")
}
