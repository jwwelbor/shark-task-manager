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

func TestTaskHistoryRepository_MixedLayoutChronologicalOrder(t *testing.T) {
	ctx := context.Background()
	db, repo, historyRepo, featureID := newTaskOwnershipDB(t)
	tk1 := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-011", Title: "MixedOrder1"}, FeatureID: featureID, Status: "todo", Priority: 5}
	tk2 := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-012", Title: "MixedOrder2"}, FeatureID: featureID, Status: "todo", Priority: 5}
	tk3 := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-013", Title: "MixedOrder3"}, FeatureID: featureID, Status: "todo", Priority: 5}
	require.NoError(t, repo.Create(ctx, tk1))
	require.NoError(t, repo.Create(ctx, tk2))
	require.NoError(t, repo.Create(ctx, tk3))

	// Cross-task queries must sort chronologically across mixed layouts (RFC3339 'T' > space ' ').
	_, err := db.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES
		('task', ?, 'draft', 'middle', '2026-12-22 12:00:00+00:00'),
		('task', ?, 'middle', 'latest', '2026-12-22 23:59:59+00:00'),
		('task', ?, 'init', 'draft', '2026-12-22T01:00:00Z')`, tk1.ID, tk2.ID, tk3.ID)
	require.NoError(t, err)

	recent, err := historyRepo.ListRecent(ctx, 10)
	require.NoError(t, err)
	require.Len(t, recent, 3)
	require.Equal(t, []string{"latest", "middle", "draft"}, []string{recent[0].NewStatus, recent[1].NewStatus, recent[2].NewStatus})

	filtered, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, []string{"latest", "middle", "draft"}, []string{filtered[0].NewStatus, filtered[1].NewStatus, filtered[2].NewStatus})
}

func TestTaskHistoryRepository_SingleTaskRespectsReconciledIDOrder(t *testing.T) {
	ctx := context.Background()
	db, repo, historyRepo, featureID := newTaskOwnershipDB(t)
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-014", Title: "IDOrder"}, FeatureID: featureID, Status: "completed", Priority: 5}
	require.NoError(t, repo.Create(ctx, tk))

	// Reconciled causal id order: clock-ahead creation (21:09:23.050) before DB-clock
	// transition (21:09:22), and same-second sub-second rows before whole-second N-1 row.
	_, err := db.ExecContext(ctx, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES
		('task', ?, NULL, 'created', '2026-12-22 21:09:23.050+00:00'),
		('task', ?, 'created', 'development', '2026-12-22 21:09:22.100+00:00'),
		('task', ?, 'development', 'blocked', '2026-12-22 21:09:22.300+00:00'),
		('task', ?, 'blocked', 'completed', '2026-12-22 21:09:22')`, tk.ID, tk.ID, tk.ID, tk.ID)
	require.NoError(t, err)

	desc, err := historyRepo.ListByTask(ctx, tk.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"completed", "blocked", "development", "created"}, []string{
		desc[0].NewStatus, desc[1].NewStatus, desc[2].NewStatus, desc[3].NewStatus,
	})

	asc, err := historyRepo.GetHistoryByTaskKey(ctx, tk.Key)
	require.NoError(t, err)
	require.Equal(t, []string{"created", "development", "blocked", "completed"}, []string{
		asc[0].NewStatus, asc[1].NewStatus, asc[2].NewStatus, asc[3].NewStatus,
	})
}

func TestTaskHistoryRepository_ForcedFlagRoundTrip(t *testing.T) {
	ctx := context.Background()
	_, repo, historyRepo, featureID := newTaskOwnershipDB(t)
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-005", Title: "Forced"}, FeatureID: featureID, Status: "todo", Priority: 5}
	require.NoError(t, repo.Create(ctx, tk))

	old := "ready_for_review"
	note := "admin override"
	h := &models.TaskHistory{
		TaskID:    tk.ID,
		OldStatus: &old,
		NewStatus: "in_progress",
		Notes:     &note,
		Forced:    true,
		Timestamp: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
	}
	require.NoError(t, historyRepo.Create(ctx, h))

	got, err := historyRepo.GetByID(ctx, h.ID)
	require.NoError(t, err)
	require.True(t, got.Forced)

	byTask, err := historyRepo.ListByTask(ctx, tk.ID)
	require.NoError(t, err)
	require.Len(t, byTask, 1)
	require.True(t, byTask[0].Forced)

	byKey, err := historyRepo.GetHistoryByTaskKey(ctx, tk.Key)
	require.NoError(t, err)
	require.Len(t, byKey, 1)
	require.True(t, byKey[0].Forced)

	recent, err := historyRepo.ListRecent(ctx, 10)
	require.NoError(t, err)
	require.Len(t, recent, 1)
	require.True(t, recent[0].Forced)

	filtered, err := historyRepo.ListWithFilters(ctx, HistoryFilters{Limit: 10})
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	require.True(t, filtered[0].Forced)
}

func TestTaskRepository_DirectUpdateMethodsWriteEntityHistory(t *testing.T) {
	ctx := context.Background()
	db, repo, _, featureID := newTaskOwnershipDB(t)
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E77-F01-004", Title: "Methods"}, FeatureID: featureID, Status: "todo", Priority: 5}
	require.NoError(t, repo.Create(ctx, tk))

	note := "n"
	require.NoError(t, repo.UpdateStatus(ctx, tk.ID, "in_progress", nil, &note))
	require.NoError(t, repo.UpdateStatusForced(ctx, tk.ID, "completed", nil, &note, &note, nil, true))
	updated, err := repo.UpdateStatusIfCurrent(ctx, tk.ID, "completed", "in_progress")
	require.NoError(t, err)
	require.True(t, updated)
	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	require.NoError(t, repo.UpdateStatusTx(ctx, tx, tk.ID, "completed", nil, &note))
	require.NoError(t, tx.Commit())

	var ehCount, thCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, tk.ID).Scan(&ehCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history WHERE task_id=?`, tk.ID).Scan(&thCount))
	require.Equal(t, 4, ehCount)
	require.Zero(t, thCount)
}
