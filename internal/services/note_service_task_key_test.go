package services

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// B129: help text advertises the short task key (E##-F##-###) for note
// commands, so every note path must resolve it like the other task commands.

// strictTaskKeyRepo matches keys exactly, as the task repository does: the
// canonical key, or the canonical key plus its case-sensitive slug.
type strictTaskKeyRepo struct{ mockNoteEntityRepo }

func strictTaskByKey(_ context.Context, key string) (models.Entity, error) {
	if key != "T-E07-F45-001" && key != "T-E07-F45-001-some-task" {
		return nil, fmt.Errorf("no row for %q: %w", key, sql.ErrNoRows)
	}
	return &models.Task{BaseEntity: models.BaseEntity{ID: 3, Key: "T-E07-F45-001"}}, nil
}

func (r *strictTaskKeyRepo) GetByKeyTx(ctx context.Context, _ *sql.Tx, key string) (models.Entity, error) {
	return r.GetByKey(ctx, key)
}

func (r *strictTaskKeyRepo) GetByIDTx(ctx context.Context, _ *sql.Tx, id int64) (models.Entity, error) {
	return r.GetByID(ctx, id)
}

func (r *strictTaskKeyRepo) UpdateStatusTx(context.Context, *sql.Tx, int64, string) error { return nil }

func (r *strictTaskKeyRepo) UpdateStatusIfCurrentTx(context.Context, *sql.Tx, int64, string, string) (bool, error) {
	return true, nil
}

type txNoteRepo struct{ mockNoteEntityNoteRepo }

func (r *txNoteRepo) CreateWithTx(ctx context.Context, _ *sql.Tx, note *models.EntityNote) error {
	return r.Create(ctx, note)
}

func (r *txNoteRepo) CreateForSessionWithTx(context.Context, *sql.Tx, *models.EntityNote, string, string, time.Duration) error {
	return nil
}

func (r *txNoteRepo) GetByEntityWithTx(ctx context.Context, _ *sql.Tx, et models.EntityType, id int64) ([]*models.EntityNote, error) {
	return r.GetByEntity(ctx, et, id)
}

func (r *txNoteRepo) GetByEntityAndTypeWithTx(ctx context.Context, _ *sql.Tx, et models.EntityType, id int64, types []string) ([]*models.EntityNote, error) {
	return r.GetByEntityAndType(ctx, et, id, types)
}

func newTaskKeyNoteService(t *testing.T) *NoteService {
	t.Helper()
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeTask, &strictTaskKeyRepo{mockNoteEntityRepo{getByKeyFunc: strictTaskByKey}})
	svc, err := NewNoteService(&txNoteRepo{}, registry)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

var resolvableTaskKeys = []string{
	"E07-F45-001",
	"e07-f45-001",
	"T-E07-F45-001",
	"t-e07-f45-001",
	"T-E07-F45-001-some-task",
	"E07-F45-001-some-task",
}

func TestB129_NotePathsResolveTaskKeyForms(t *testing.T) {
	ctx := context.Background()
	for _, key := range resolvableTaskKeys {
		t.Run(key, func(t *testing.T) {
			svc := newTaskKeyNoteService(t)
			note, err := svc.AddNote(ctx, models.EntityTypeTask, key, "comment", "c", "")
			if err != nil || note.EntityID != 3 {
				t.Errorf("AddNote: note %+v, err %v", note, err)
			}
			if _, err := svc.ListNotes(ctx, models.EntityTypeTask, key, nil); err != nil {
				t.Errorf("ListNotes: %v", err)
			}
			if _, _, err := svc.AddNoteWithMetadataWithTx(ctx, &sql.Tx{}, models.EntityTypeTask, key, "comment", "c", "", ""); err != nil {
				t.Errorf("AddNoteWithMetadataWithTx: %v", err)
			}
			if _, err := svc.ListNotesWithTx(ctx, &sql.Tx{}, models.EntityTypeTask, key, nil); err != nil {
				t.Errorf("ListNotesWithTx: %v", err)
			}
		})
	}
}

func TestB129_UnknownTaskKeyReportsCallerKey(t *testing.T) {
	for _, key := range []string{"E07-F45-999", "not-a-key"} {
		_, err := newTaskKeyNoteService(t).AddNote(context.Background(), models.EntityTypeTask, key, "comment", "c", "")
		if err == nil || !strings.Contains(err.Error(), "task not found: "+key+":") {
			t.Errorf("AddNote(%q) error = %v", key, err)
		}
	}
}

func TestB129_NonTaskKeyIsNotRewritten(t *testing.T) {
	if got := noteLookupKey(models.EntityTypeFeature, "e07-f45"); got != "e07-f45" {
		t.Errorf("feature key rewritten to %q", got)
	}
}
