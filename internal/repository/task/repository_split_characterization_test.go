package task

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests pin repository behavior that the B115 batch-2 decomposition moved
// into helpers, so a future change to a helper cannot silently alter it.

type splitFixture struct {
	repo *TaskRepository
	db   *dbconn.DB
	feat *models.Feature
}

func newSplitFixture(t *testing.T, notes NoteCreator) *splitFixture {
	t.Helper()
	ctx := context.Background()
	db := dbconn.NewDB(test.NewIsolatedTestDB(t))
	e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E91", Title: "Split Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epic.NewEpicRepository(db).Create(ctx, e))
	f := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F01", Title: "Split Feature"}, EpicID: e.ID, Status: models.FeatureStatusActive}
	require.NoError(t, feature.NewFeatureRepository(db).Create(ctx, f))
	repo := NewTaskRepository(db)
	repo.noteCreator = notes
	return &splitFixture{repo: repo, db: db, feat: f}
}

func (s *splitFixture) task(t *testing.T, key, title, status string, priority int, agent *string) *models.Task {
	t.Helper()
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: key, Title: title}, FeatureID: s.feat.ID, Status: models.TaskStatus(status), Priority: priority, AgentType: agent}
	require.NoError(t, s.repo.Create(context.Background(), tk))
	return tk
}

func TestTaskRepository_FilterCombined_AppliesEachFilterAsConjunction(t *testing.T) {
	s := newSplitFixture(t, nil)
	ctx := context.Background()
	be, fe := "backend", "frontend"
	s.task(t, "T-E91-F01-001", "a", "todo", 1, &be)
	s.task(t, "T-E91-F01-002", "b", "todo", 5, &fe)
	s.task(t, "T-E91-F01-003", "c", "in_progress", 3, &be)

	keys := func(ts []*models.Task, err error) []string {
		require.NoError(t, err)
		out := []string{}
		for _, x := range ts {
			out = append(out, x.Key)
		}
		return out
	}
	todo, epicKey, prio := models.TaskStatus("todo"), "E91", 3

	assert.Len(t, keys(s.repo.FilterCombined(ctx, nil, nil, nil, nil)), 3, "no filters returns every task")
	assert.Equal(t, []string{"T-E91-F01-001", "T-E91-F01-002"}, keys(s.repo.FilterCombined(ctx, &todo, nil, nil, nil)))
	assert.Equal(t, []string{"T-E91-F01-001", "T-E91-F01-003"}, keys(s.repo.FilterCombined(ctx, nil, nil, &be, nil)))
	assert.Equal(t, []string{"T-E91-F01-001", "T-E91-F01-003"}, keys(s.repo.FilterCombined(ctx, nil, nil, nil, &prio)))
	assert.Len(t, keys(s.repo.FilterCombined(ctx, nil, &epicKey, nil, nil)), 3, "epic filter joins through feature")
	assert.Equal(t, []string{"T-E91-F01-001"}, keys(s.repo.FilterCombined(ctx, &todo, &epicKey, &be, &prio)), "all filters AND together")
	other := "E99"
	assert.Empty(t, keys(s.repo.FilterCombined(ctx, nil, &other, nil, nil)))
}

func TestTaskRepository_GetByKey_SluggedKeyFallback(t *testing.T) {
	s := newSplitFixture(t, nil)
	ctx := context.Background()
	created := s.task(t, "T-E91-F01-001", "My Task Name", "todo", 5, nil)
	require.NotNil(t, created.Slug)

	got, err := s.repo.GetByKey(ctx, "T-E91-F01-001-"+*created.Slug)
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID, "numeric key plus matching slug resolves")

	_, err = s.repo.GetByKey(ctx, "T-E91-F01-001-wrong-slug")
	assert.True(t, errors.Is(err, sql.ErrNoRows), "slug mismatch reports not found: %v", err)
}

func TestTaskRepository_GetRejectionCounts_CountsAndParsesLastRejection(t *testing.T) {
	s := newSplitFixture(t, nil)
	ctx := context.Background()
	rejected := s.task(t, "T-E91-F01-001", "rejected", "todo", 5, nil)
	clean := s.task(t, "T-E91-F01-002", "clean", "todo", 5, nil)
	for _, ts := range []string{"2026-01-02 03:04:05", "2026-02-03 04:05:06"} {
		_, err := s.db.ExecContext(ctx, `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_at) VALUES ('task', ?, 'rejection', 'x', ?)`, rejected.ID, ts)
		require.NoError(t, err)
	}

	counts, last, err := s.repo.GetRejectionCounts(ctx, []int64{rejected.ID, clean.ID, 9999})
	require.NoError(t, err)
	assert.Equal(t, 2, counts[rejected.ID])
	assert.Equal(t, 0, counts[clean.ID])
	assert.Contains(t, counts, int64(9999), "requested IDs with no rows are reported as zero")
	require.NotNil(t, last[rejected.ID])
	assert.Equal(t, "2026-02-03 04:05:06", last[rejected.ID].Format("2006-01-02 15:04:05"), "latest rejection wins")
	assert.Nil(t, last[clean.ID])
}

type recordingNoteCreator struct {
	calls []recordedNote
}

type recordedNote struct {
	historyID                    int64
	from, to, reason, rejectedBy string
}

func (r *recordingNoteCreator) CreateRejectionNoteWithTx(_ context.Context, _ *sql.Tx, _ models.EntityType, _ int64, historyID int64, from, to, reason, rejectedBy string, _ *string) (*models.EntityNote, error) {
	r.calls = append(r.calls, recordedNote{historyID, from, to, reason, rejectedBy})
	return &models.EntityNote{}, nil
}

func TestTaskRepository_StatusWrites_RejectionNoteRules(t *testing.T) {
	rec := &recordingNoteCreator{}
	s := newSplitFixture(t, rec)
	ctx := context.Background()
	tk := s.task(t, "T-E91-F01-001", "t", "in_progress", 5, nil)
	reason, blank, agent := "needs work", "   ", "reviewer"
	run := func(p models.StatusUpdateParams) {
		tx, err := s.db.BeginTxContext(ctx)
		require.NoError(t, err)
		_, err = s.repo.StatusUpdateRawWithTx(ctx, tx, p)
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
	}
	base := models.StatusUpdateParams{TaskID: tk.ID, TaskKey: tk.Key}

	p := base
	p.OldStatus, p.NewStatus, p.RejectionReason = "in_progress", "todo", &blank
	run(p)
	assert.Empty(t, rec.calls, "whitespace-only reason creates no note")

	p = base
	p.OldStatus, p.NewStatus, p.RejectionReason = "todo", "in_progress", &reason
	run(p)
	require.Len(t, rec.calls, 1)
	assert.Equal(t, "system", rec.calls[0].rejectedBy, "no agent attributes the note to system")
	assert.Equal(t, "todo", rec.calls[0].from)
	assert.Equal(t, "in_progress", rec.calls[0].to)

	p.OldStatus, p.NewStatus, p.Agent = "in_progress", "todo", &agent
	run(p)
	require.Len(t, rec.calls, 2)
	assert.Equal(t, "reviewer", rec.calls[1].rejectedBy)
	assert.Greater(t, rec.calls[1].historyID, rec.calls[0].historyID, "note links to its own history row")

	var n int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ?`, tk.ID).Scan(&n))
	assert.Equal(t, 3, n)
}

func TestTaskRepository_StatusWrites_SetFirstTimestampOnce(t *testing.T) {
	s := newSplitFixture(t, nil)
	ctx := context.Background()
	tk := s.task(t, "T-E91-F01-001", "t", "todo", 5, nil)

	require.NoError(t, s.repo.UpdateStatusForced(ctx, tk.ID, "in_progress", nil, nil, nil, nil, true))
	got, err := s.repo.GetByID(ctx, tk.ID)
	require.NoError(t, err)
	require.True(t, got.StartedAt.Valid, "forced move into an execution status stamps started_at")
	first := got.StartedAt.Time

	require.NoError(t, s.repo.UpdateStatusForced(ctx, tk.ID, "todo", nil, nil, nil, nil, true))
	require.NoError(t, s.repo.UpdateStatusForced(ctx, tk.ID, "in_progress", nil, nil, nil, nil, true))
	got, err = s.repo.GetByID(ctx, tk.ID)
	require.NoError(t, err)
	assert.True(t, got.StartedAt.Time.Equal(first), "started_at is not overwritten once set")
}
