package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/note"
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

func (s *reworkResumeStore) CreateNoteWithHistory(_ context.Context, _ models.EntityType, _ int64, _ note.HistoryTxWriter, build note.ResumeRecordBuilder) error {
	n, h, err := build(s.latest)
	if err != nil {
		return err
	}
	n.ID, h.ID = s.latest+1, 99
	s.note, s.history = n, h
	return nil
}

type noHistoryWriter struct{}

func (noHistoryWriter) CreateTx(context.Context, *sql.Tx, *models.EntityHistory) error { return nil }

func newResumeTestService(t *testing.T, store *reworkResumeStore) *ReworkResumeService {
	t.Helper()
	registry := NewEntityRegistry()
	bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 11, Key: "B001"}, Status: "code_review"}
	registry.Register(models.EntityTypeBug, &reworkResumeEntityRepo{entity: bug})
	svc, err := NewReworkResumeService(registry, store, noHistoryWriter{})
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
