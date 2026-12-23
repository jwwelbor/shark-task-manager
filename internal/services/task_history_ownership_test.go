package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func newHistoryOwnershipFixture(t *testing.T, wireHistoryRepo, wireNoteRepo, wireAggregate bool) (*dbconn.DB, *repository.TaskRepository, *EntityService, *TaskService, *models.Task) {
	t.Helper()
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := dbconn.NewDB(raw)

	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	noteRepo := repository.NewEntityNoteRepository(db)
	historyRepo := repository.NewEntityHistoryRepository(db)

	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E55", Title: "Ownership Epic"}, Status: models.EpicStatus("active"), Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E55-F01", Title: "Ownership Feature"}, EpicID: epic.ID, Status: models.FeatureStatus("active")}
	require.NoError(t, featureRepo.Create(ctx, feature))
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E55-F01-001", Title: "Ownership Task"}, FeatureID: feature.ID, Status: models.TaskStatus("development"), Priority: 5}
	require.NoError(t, taskRepo.Create(ctx, tk))

	wfSvc := workflow.NewService(".")
	config.ClearWorkflowCache()
	entitySvc := NewEntityService(wfSvc)
	if wireHistoryRepo {
		entitySvc.SetHistoryRepo(historyRepo)
	}
	if wireNoteRepo {
		entitySvc.SetNoteRepo(noteRepo)
	}
	taskSvc := NewTaskService(taskRepo, entitySvc, nil)
	if wireAggregate {
		taskSvc.SetAggregateMutationCoordinator(NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wfSvc))
	}
	return db, taskRepo, entitySvc, taskSvc, tk
}

type historyOwnershipCase struct {
	name          string
	startStatus   string
	targetStatus  string
	opts          TransitionOptions
	tx            bool
	wantNotes     string
	wantRejection string
	wantForced    int
	wantNoteCount int
}

func wiredHistoryOwnershipCases() []historyOwnershipCase {
	return []historyOwnershipCase{
		{
			name: "nontx_forward_with_reason", startStatus: "draft", targetStatus: "development",
			opts:      TransitionOptions{Reason: "starting work", Agent: "dev"},
			wantNotes: "starting work",
		},
		{
			name: "nontx_backward_with_reason", startStatus: "development", targetStatus: "draft",
			opts:          TransitionOptions{Reason: "needs fixes", Agent: "reviewer", DocumentPath: "docs/review.md"},
			wantRejection: "needs fixes", wantNoteCount: 1,
		},
		{
			name: "nontx_forced_with_reason", startStatus: "draft", targetStatus: "completed",
			opts:      TransitionOptions{Force: true, Reason: "hotfix override", Agent: "lead", DocumentPath: "docs/hotfix.md"},
			wantNotes: "hotfix override", wantForced: 1, wantNoteCount: 1,
		},
		{
			name: "tx_backward_with_reason", startStatus: "development", targetStatus: "draft",
			opts:          TransitionOptions{Reason: "tx rework", Agent: "reviewer", DocumentPath: "docs/tx-review.md"},
			tx:            true,
			wantRejection: "tx rework", wantNoteCount: 1,
		},
		{
			name: "tx_forced_with_reason", startStatus: "draft", targetStatus: "completed",
			opts:      TransitionOptions{Force: true, Reason: "tx override", Agent: "lead", DocumentPath: "docs/tx-override.md"},
			tx:        true,
			wantNotes: "tx override", wantForced: 1, wantNoteCount: 1,
		},
		{
			name: "tx_forward_with_reason_preserves_existing_note_behavior", startStatus: "draft", targetStatus: "development",
			opts:          TransitionOptions{Reason: "tx start note", Agent: "dev"},
			tx:            true,
			wantNotes:     "tx start note",
			wantNoteCount: 1,
		},
	}
}

func TestTaskHistoryOwnership_WiredEntityService_TC_F02_001(t *testing.T) {
	for _, tc := range wiredHistoryOwnershipCases() {
		t.Run(tc.name, func(t *testing.T) {
			assertWiredHistoryOwnership(t, tc)
		})
	}
}

func assertWiredHistoryOwnership(t *testing.T, tc historyOwnershipCase) {
	t.Helper()
	ctx := context.Background()
	db, _, entitySvc, taskSvc, tk := newHistoryOwnershipFixture(t, true, true, tc.tx)
	require.True(t, entitySvc.HasHistoryRepo())
	_, err := db.ExecContext(ctx, `UPDATE tasks SET status = ? WHERE id = ?`, tc.startStatus, tk.ID)
	require.NoError(t, err)

	_, err = taskSvc.TransitionStatus(ctx, tk.Key, tc.targetStatus, tc.opts)
	require.NoError(t, err)

	assertHistoryRowCounts(t, ctx, db, tk.ID, 1)
	ehID := assertEntityHistoryRow(t, ctx, db, tk.ID, tc)
	assertRejectionNoteLinked(t, ctx, db, tk.ID, ehID, tc.wantNoteCount, tc.opts.DocumentPath)
}

func assertOptionalStringEqual(t *testing.T, want string, got *string) {
	t.Helper()
	if want == "" {
		require.Nil(t, got)
		return
	}
	require.NotNil(t, got)
	require.Equal(t, want, *got)
}

func assertEntityHistoryRow(t *testing.T, ctx context.Context, db *dbconn.DB, taskID int64, tc historyOwnershipCase) int64 {
	t.Helper()
	var ehID int64
	var notes, rejection *string
	var forced int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id, notes, rejection_reason, forced FROM entity_history WHERE entity_type = 'task' AND entity_id = ?`, taskID).
		Scan(&ehID, &notes, &rejection, &forced))
	require.Positive(t, ehID)
	require.Equal(t, tc.wantForced, forced)
	assertOptionalStringEqual(t, tc.wantNotes, notes)
	assertOptionalStringEqual(t, tc.wantRejection, rejection)
	return ehID
}

func assertRejectionNoteLinked(t *testing.T, ctx context.Context, db *dbconn.DB, taskID, ehID int64, wantNoteCount int, wantDocPath string) {
	t.Helper()
	var noteCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_notes WHERE entity_type = 'task' AND entity_id = ? AND note_type = 'rejection'`, taskID).Scan(&noteCount))
	require.Equal(t, wantNoteCount, noteCount)
	if wantNoteCount != 1 {
		return
	}
	var linkedHistoryID int64
	var docPath *string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT CAST(COALESCE(json_extract(metadata, '$.history_id'), 0) AS INTEGER), json_extract(metadata, '$.document_path') FROM entity_notes WHERE entity_type = 'task' AND entity_id = ? AND note_type = 'rejection'`, taskID).
		Scan(&linkedHistoryID, &docPath))
	require.Equal(t, ehID, linkedHistoryID)
	if wantDocPath != "" {
		require.NotNil(t, docPath)
		require.Equal(t, wantDocPath, *docPath)
	}
}

func assertHistoryRowCounts(t *testing.T, ctx context.Context, db *dbconn.DB, taskID int64, wantEH int) {
	t.Helper()
	var ehCount, thCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ?`, taskID).Scan(&ehCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history WHERE task_id = ?`, taskID).Scan(&thCount))
	require.Equal(t, wantEH, ehCount)
	require.Zero(t, thCount)
}

func TestTaskHistoryOwnership_FallbacksAndAdapters_TC_F02_002(t *testing.T) {
	t.Run("unwired_history_repo_writes_exactly_one_row_verbatim", func(t *testing.T) {
		ctx := context.Background()
		db, _, entitySvc, taskSvc, tk := newHistoryOwnershipFixture(t, false, false, false)
		require.False(t, entitySvc.HasHistoryRepo())

		_, err := taskSvc.TransitionStatus(ctx, tk.Key, "completed", TransitionOptions{Reason: "ready"})
		require.NoError(t, err)

		assertHistoryRowCounts(t, ctx, db, tk.ID, 1)
		var notes, rejection *string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT notes, rejection_reason FROM entity_history WHERE entity_type = 'task' AND entity_id = ?`, tk.ID).Scan(&notes, &rejection))
		require.Nil(t, notes)
		require.NotNil(t, rejection)
		require.Equal(t, "ready", *rejection)
	})

	for _, wireHistory := range []bool{false, true} {
		name := "opts_nil_history_repo_false"
		if wireHistory {
			name = "opts_nil_history_repo_true"
		}
		t.Run(name, func(t *testing.T) {
			assertOptsNilHistoryOwnership(t, wireHistory)
		})
	}

	t.Run("new_task_repository_adapter_inside_and_outside_entity_service", assertAdapterHistoryOwnership)
}

func assertOptsNilHistoryOwnership(t *testing.T, wireHistory bool) {
	t.Helper()
	ctx := context.Background()
	db, taskRepo, entitySvc, _, tk := newHistoryOwnershipFixture(t, wireHistory, false, false)
	adapter := &taskEntityRepoAdapter{repo: taskRepo}
	_, err := entitySvc.TransitionStatus(ctx, adapter, models.EntityTypeTask, tk.Key, "completed", TransitionOptions{}, DefaultTransitionFeatures(), nil)
	require.NoError(t, err)
	assertHistoryRowCounts(t, ctx, db, tk.ID, 1)
}

func assertAdapterHistoryOwnership(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, taskRepo, entitySvc, _, tk := newHistoryOwnershipFixture(t, true, false, false)
	adapter := NewTaskRepositoryAdapter(taskRepo)

	// Inside EntityService with historyRepo != nil -> 1 row.
	_, err := entitySvc.TransitionStatus(ctx, adapter, models.EntityTypeTask, tk.Key, "completed", TransitionOptions{}, DefaultTransitionFeatures(), nil)
	require.NoError(t, err)
	assertHistoryRowCounts(t, ctx, db, tk.ID, 1)

	// Direct call outside EntityService -> 1 more row (total 2).
	require.NoError(t, adapter.UpdateStatus(ctx, tk.ID, "completed"))
	assertHistoryRowCounts(t, ctx, db, tk.ID, 2)

	// Conditional call inside EntityService with historyRepo != nil -> 1 more row (total 3).
	_, err = entitySvc.TransitionStatus(ctx, adapter, models.EntityTypeTask, tk.Key, "development", TransitionOptions{Force: true, Reason: "reopen"}, DefaultTransitionFeatures(), nil)
	require.NoError(t, err)
	assertHistoryRowCounts(t, ctx, db, tk.ID, 3)
}

func TestTaskRepositoryAdapter_TransitionStatusWithTx_MaxOpenConns1(t *testing.T) {
	ctx := context.Background()
	db, taskRepo, entitySvc, _, tk := newHistoryOwnershipFixture(t, true, true, false)
	db.SetMaxOpenConns(1)
	adapter := NewTaskRepositoryAdapter(taskRepo)

	t.Run("commits inside tx without deadlock and writes single history row", func(t *testing.T) {
		tx, err := db.BeginTxContext(ctx)
		require.NoError(t, err)
		opts := TransitionOptions{Force: true, Reason: "tx adapter commit", Agent: "test-agent"}
		_, err = entitySvc.TransitionStatusWithTx(ctx, tx, adapter, models.EntityTypeTask, tk.Key, "completed", opts, DefaultTransitionFeatures(), nil)
		require.NoError(t, err)
		require.NoError(t, tx.Commit())

		got, err := taskRepo.GetByID(ctx, tk.ID)
		require.NoError(t, err)
		require.Equal(t, models.TaskStatus("completed"), got.Status)
		assertHistoryRowCounts(t, ctx, db, tk.ID, 1)
	})

	t.Run("rollback reverts status history and note atomically", func(t *testing.T) {
		tx, err := db.BeginTxContext(ctx)
		require.NoError(t, err)
		opts := TransitionOptions{Force: true, Reason: "tx adapter rollback", Agent: "test-agent"}
		_, err = entitySvc.TransitionStatusWithTx(ctx, tx, adapter, models.EntityTypeTask, tk.Key, "development", opts, DefaultTransitionFeatures(), nil)
		require.NoError(t, err)
		require.NoError(t, tx.Rollback())

		got, err := taskRepo.GetByID(ctx, tk.ID)
		require.NoError(t, err)
		require.Equal(t, models.TaskStatus("completed"), got.Status)
		assertHistoryRowCounts(t, ctx, db, tk.ID, 1)
		var noteCount int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=?`, tk.ID).Scan(&noteCount))
		require.Equal(t, 1, noteCount)
	})
}

func TestTaskEntityRepoAdapter_RecordPostHistoryNoteHandled(t *testing.T) {
	ctx := context.Background()
	db, taskRepo, entitySvc, _, tk := newHistoryOwnershipFixture(t, true, true, false)
	svc := NewTaskService(taskRepo, entitySvc, nil)
	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	// Even if a caller passes CreateRejectionNotes: true on a tx transition,
	// handled=true prevents a second rejection note.
	adapter := svc.makeTaskEntityAdapter(TransitionOptions{Force: true, Reason: "single note", Agent: "agent"})
	adapter.tx = tx
	features := DefaultTransitionFeatures()
	features.CreateRejectionNotes = true
	_, err = entitySvc.TransitionStatusWithTx(ctx, tx, adapter, models.EntityTypeTask, tk.Key, "completed",
		TransitionOptions{Force: true, Reason: "single note", Agent: "agent"}, features, nil)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	var noteCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=? AND note_type='rejection'`, tk.ID).Scan(&noteCount))
	require.Equal(t, 1, noteCount)
}
