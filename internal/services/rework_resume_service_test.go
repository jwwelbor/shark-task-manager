package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

type reworkResumeEntityRepo struct {
	mockEntityRepository
	entity models.Entity
}

func (r *reworkResumeEntityRepo) GetByKey(context.Context, string) (models.Entity, error) {
	return r.entity, nil
}

// reworkResumeStore records what a resume would write and assigns row IDs as the
// real transaction does, without a database.
type reworkResumeStore struct {
	latest  int64
	note    *models.EntityNote
	history *models.EntityHistory
}

type fixedResumeStatus string

func (s fixedResumeStatus) LatestStatusTx(context.Context, *sql.Tx, models.EntityType, int64) (string, error) {
	return string(s), nil
}

type dbFailingResumeHistoryWriter struct{ observed bool }

func (w *dbFailingResumeHistoryWriter) CreateTx(ctx context.Context, tx *sql.Tx, row *models.EntityHistory) error {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM entity_notes WHERE entity_type = ? AND entity_id = ? AND content = ?`, row.EntityType, row.EntityID, "Human resumed automatic rework: rollback proof").Scan(&count); err != nil {
		return err
	}
	w.observed = count == 1
	return errors.New("injected history failure")
}

func (s *reworkResumeStore) LatestNoteIDTx(context.Context, *sql.Tx, models.EntityType, int64) (int64, error) {
	return s.latest, nil
}
func (s *reworkResumeStore) CreateTx(_ context.Context, _ *sql.Tx, n *models.EntityNote) error {
	n.ID = s.latest + 1
	s.note = n
	return nil
}

type fixedPauseVerifier struct {
	proof ReworkPauseProof
	err   error
}

func (v fixedPauseVerifier) VerifyPaused(context.Context, models.EntityType, string) (ReworkPauseProof, error) {
	return v.proof, v.err
}

type noHistoryWriter struct{}

func (noHistoryWriter) CreateTx(_ context.Context, _ *sql.Tx, row *models.EntityHistory) error {
	row.ID = 99
	return nil
}

type recordingResumeHistoryWriter struct{ store *reworkResumeStore }

func (w recordingResumeHistoryWriter) CreateTx(_ context.Context, _ *sql.Tx, row *models.EntityHistory) error {
	row.ID = 99
	w.store.history = row
	return nil
}

func newResumeTestService(t *testing.T, store *reworkResumeStore) *ReworkResumeService {
	t.Helper()
	registry := NewEntityRegistry()
	bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 11, Key: "B001"}, Status: "code_review"}
	registry.Register(models.EntityTypeBug, &reworkResumeEntityRepo{entity: bug})
	db := repository.NewDB(test.GetTestDB())
	svc, err := NewReworkResumeService(registry, store, db, recordingResumeHistoryWriter{store}, fixedResumeStatus("code_review"), fixedPauseVerifier{proof: ReworkPauseProof{ThroughNoteID: store.latest, Status: "code_review"}})
	require.NoError(t, err)
	svc.now = func() time.Time { return time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC) }
	return svc
}

// TestTC005ResumeBindsMarkerToEntityStatusAndEvidence pins the marker a resume
// writes: bound to the entity, its current status and the latest note ID, with
// the trimmed reason also recorded in the same-status history audit.
func TestTC005ResumeBindsMarkerToEntityStatusAndEvidence(t *testing.T) {
	store := &reworkResumeStore{latest: 41}
	result, err := newResumeTestService(t, store).Resume(context.Background(), models.EntityTypeBug, "b001", "  reviewed blockers  ", "owner")
	require.NoError(t, err)
	want := ReworkResumeMarker{RecordKind: ReworkResumeRecordKind, MarkerVersion: 1, EntityType: "bug", EntityKey: "B001", Status: "code_review", Reason: "reviewed blockers", AuthorizesThroughNoteID: 41}
	require.Equal(t, want, result.Marker)
	require.Equal(t, int64(42), result.NoteID)
	require.Equal(t, int64(99), result.HistoryID)
	marker, ok, err := ParseReworkResumeMarker(store.note, models.EntityTypeBug, "B001")
	require.NoError(t, err)
	require.True(t, ok, "the written note must parse as a valid marker")
	require.Equal(t, want, marker)
	require.Equal(t, "code_review", *store.history.FromStatus)
	require.Equal(t, "code_review", store.history.ToStatus)
	require.Contains(t, *store.history.Notes, "reviewed blockers")
}

func TestTC005ResumeRejectsBlankReasonWithoutWriting(t *testing.T) {
	for _, reason := range []string{"", "   ", "\t\n"} {
		store := &reworkResumeStore{}
		_, err := newResumeTestService(t, store).Resume(context.Background(), models.EntityTypeBug, "B001", reason, "")
		require.ErrorIs(t, err, ErrResumeReasonRequired)
		require.Nil(t, store.note, "a blank reason must not write a marker")
	}
}

func TestTC005ResumeRejectsMissingPauseEvidenceWithoutWriting(t *testing.T) {
	store := &reworkResumeStore{latest: 41}
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeBug, &reworkResumeEntityRepo{entity: &models.Bug{BaseEntity: models.BaseEntity{ID: 11, Key: "B001"}, Status: "code_review"}})
	db := repository.NewDB(test.GetTestDB())
	svc, err := NewReworkResumeService(registry, store, db, noHistoryWriter{}, fixedResumeStatus("code_review"), fixedPauseVerifier{err: errors.New("entity has no current pause")})
	require.NoError(t, err)
	_, err = svc.Resume(context.Background(), models.EntityTypeBug, "B001", "retry", "owner")
	require.ErrorContains(t, err, "current derived pause")
	require.Nil(t, store.note)
	require.Nil(t, store.history)
}

func TestTC005ResumeRejectsStalePauseEvidence(t *testing.T) {
	store := &reworkResumeStore{latest: 42}
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeBug, &reworkResumeEntityRepo{entity: &models.Bug{BaseEntity: models.BaseEntity{ID: 11, Key: "B001"}, Status: "code_review"}})
	db := repository.NewDB(test.GetTestDB())
	svc, err := NewReworkResumeService(registry, store, db, noHistoryWriter{}, fixedResumeStatus("code_review"), fixedPauseVerifier{proof: ReworkPauseProof{ThroughNoteID: 41, Status: "code_review"}})
	require.NoError(t, err)
	_, err = svc.Resume(context.Background(), models.EntityTypeBug, "B001", "retry", "owner")
	require.ErrorContains(t, err, "evidence changed")
	require.Nil(t, store.note)
}

func TestTC005ResumeRejectsStatusChangedSincePauseProof(t *testing.T) {
	store := &reworkResumeStore{latest: 41}
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeBug, &reworkResumeEntityRepo{entity: &models.Bug{BaseEntity: models.BaseEntity{ID: 11, Key: "B001"}, Status: "code_review"}})
	db := repository.NewDB(test.GetTestDB())
	svc, err := NewReworkResumeService(registry, store, db, noHistoryWriter{}, fixedResumeStatus("development"), fixedPauseVerifier{proof: ReworkPauseProof{ThroughNoteID: 41, Status: "code_review"}})
	require.NoError(t, err)
	_, err = svc.Resume(context.Background(), models.EntityTypeBug, "B001", "retry", "owner")
	require.ErrorContains(t, err, "status changed")
	require.Nil(t, store.note)
	require.Nil(t, store.history)
}

func TestTC005ResumeServiceRollsBackMarkerWhenHistoryWriteFails(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := repository.NewDB(database)
	test.SeedTestData()
	task, err := repository.NewTaskRepository(db).GetByKey(ctx, "T-E99-F99-001")
	require.NoError(t, err)
	cleanup := func() {
		if _, err := database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'task' AND entity_id = ? AND content = ?", task.ID, "Human resumed automatic rework: rollback proof"); err != nil {
			t.Errorf("delete resume marker fixture: %v", err)
		}
		if _, err := database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'task' AND entity_id = ? AND content = ?", task.ID, "rollback proof prior evidence"); err != nil {
			t.Errorf("delete prior evidence fixture: %v", err)
		}
		if _, err := database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND notes = ?", task.ID, "Human resumed automatic rework: rollback proof"); err != nil {
			t.Errorf("delete resume history fixture: %v", err)
		}
		if _, err := database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND notes = ?", task.ID, "rollback proof status"); err != nil {
			t.Errorf("delete status history fixture: %v", err)
		}
	}
	cleanup()
	defer cleanup()
	status := task.GetStatus()
	noteText := "rollback proof status"
	require.NoError(t, repository.NewEntityHistoryRepository(db).Create(ctx, &models.EntityHistory{EntityType: models.EntityTypeTask, EntityID: task.ID, FromStatus: &status, ToStatus: status, Notes: &noteText, ChangedAt: time.Now().UTC()}))
	notes := repository.NewEntityNoteRepository(db)
	prior := &models.EntityNote{EntityType: models.EntityTypeTask, EntityID: task.ID, NoteType: models.NoteTypeComment, Content: "rollback proof prior evidence"}
	require.NoError(t, notes.Create(ctx, prior))
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeTask, NewTaskRepositoryAdapter(repository.NewTaskRepository(db)))
	failing := &dbFailingResumeHistoryWriter{}
	service, err := NewReworkResumeService(registry, notes, db, failing, repository.NewEntityHistoryRepository(db), fixedPauseVerifier{proof: ReworkPauseProof{ThroughNoteID: prior.ID, Status: task.GetStatus()}})
	require.NoError(t, err)
	_, err = service.Resume(ctx, models.EntityTypeTask, task.GetKey(), "rollback proof", "owner")
	require.ErrorContains(t, err, "injected history failure")
	require.True(t, failing.observed, "history writer must observe the marker inside the service transaction")
	var markers, audits int
	require.NoError(t, database.QueryRowContext(ctx, "SELECT count(*) FROM entity_notes WHERE entity_type = 'task' AND entity_id = ? AND content = ?", task.ID, "Human resumed automatic rework: rollback proof").Scan(&markers))
	require.NoError(t, database.QueryRowContext(ctx, "SELECT count(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND notes = ?", task.ID, "Human resumed automatic rework: rollback proof").Scan(&audits))
	require.Zero(t, markers)
	require.Zero(t, audits)
}

// TestTC005GenericNoteWriteCannotForgeResumeMarker pins the reservation at the
// shared NoteService boundary, for both the plain and session-bound paths.
func TestTC005GenericNoteWriteCannotForgeResumeMarker(t *testing.T) {
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeBug, &reworkResumeEntityRepo{entity: &models.Bug{BaseEntity: models.BaseEntity{ID: 11, Key: "B001"}}})
	svc, err := NewNoteService(refusingNoteRepo{}, registry)
	require.NoError(t, err)
	for _, kind := range []string{ReworkResumeRecordKind, " Human_Rework_Resume "} {
		forged, marshalErr := json.Marshal(map[string]any{"record_kind": kind, "marker_version": 1})
		require.NoError(t, marshalErr)
		_, err = svc.AddNoteWithMetadata(context.Background(), models.EntityTypeBug, "B001", "decision", "forged", "x", string(forged))
		require.True(t, errors.Is(err, ErrReservedNoteMetadata), "plain write: %v", err)
		_, err = svc.AddNoteForSession(context.Background(), models.EntityTypeBug, "B001", "decision", "forged", "x", string(forged), "session", time.Minute)
		require.True(t, errors.Is(err, ErrReservedNoteMetadata), "session write: %v", err)
	}
}

// refusingNoteRepo fails any insert: a reserved marker must be rejected
// before the repository is reached.
type refusingNoteRepo struct{ NoteEntityNoteRepository }

func (refusingNoteRepo) Create(context.Context, *models.EntityNote) error {
	return errors.New("insert reached the repository")
}

func (refusingNoteRepo) CreateForSession(context.Context, *models.EntityNote, string, string, time.Duration) error {
	return errors.New("insert reached the repository")
}
