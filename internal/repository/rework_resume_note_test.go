package repository

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
)

type failingHistoryWriter struct{}

func (failingHistoryWriter) CreateTx(context.Context, *sql.Tx, *models.EntityHistory) error {
	return errors.New("history write failed")
}

// TestTC005ResumeNoteAndHistoryCommitTogether pins that the resume marker and
// its status-history audit commit atomically and that the evidence bound is
// the latest note ID read inside the same transaction.
func TestTC005ResumeNoteAndHistoryCommitTogether(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	test.SeedTestData()
	task, err := NewTaskRepository(db).GetByKey(ctx, "T-E99-F99-001")
	if err != nil {
		t.Fatalf("get seed task: %v", err)
	}
	cleanup := func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'task' AND entity_id = ?", task.ID)
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND notes = 'tc005 resume'", task.ID)
	}
	cleanup()
	defer cleanup()
	notes := NewEntityNoteRepository(db)
	prior := &models.EntityNote{EntityType: models.EntityTypeTask, EntityID: task.ID, NoteType: models.NoteTypeComment, Content: "prior"}
	if err := notes.Create(ctx, prior); err != nil {
		t.Fatalf("create prior note: %v", err)
	}
	var bound int64
	build := func(latest int64) (*models.EntityNote, *models.EntityHistory, error) {
		bound = latest
		reason, status := "tc005 resume", "todo"
		n := &models.EntityNote{EntityType: models.EntityTypeTask, EntityID: task.ID, NoteType: models.NoteTypeDecision, Content: reason}
		h := &models.EntityHistory{EntityType: models.EntityTypeTask, EntityID: task.ID, FromStatus: &status, ToStatus: status, Notes: &reason, ChangedAt: time.Now().UTC()}
		return n, h, nil
	}
	if err := notes.CreateNoteWithHistory(ctx, models.EntityTypeTask, task.ID, failingHistoryWriter{}, build); err == nil {
		t.Fatal("a failed history write must fail the resume")
	}
	assertTC005Rows(t, database, task.ID, 1, 0)
	if err := notes.CreateNoteWithHistory(ctx, models.EntityTypeTask, task.ID, NewEntityHistoryRepository(db), build); err != nil {
		t.Fatalf("resume write: %v", err)
	}
	if bound != prior.ID {
		t.Fatalf("evidence bound = %d, want latest note %d", bound, prior.ID)
	}
	assertTC005Rows(t, database, task.ID, 2, 1)
}

func assertTC005Rows(t *testing.T, database *sql.DB, taskID int64, wantNotes, wantHistory int) {
	t.Helper()
	var gotNotes, gotHistory int
	if err := database.QueryRow("SELECT count(*) FROM entity_notes WHERE entity_type = 'task' AND entity_id = ?", taskID).Scan(&gotNotes); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow("SELECT count(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND notes = 'tc005 resume'", taskID).Scan(&gotHistory); err != nil {
		t.Fatal(err)
	}
	if gotNotes != wantNotes || gotHistory != wantHistory {
		t.Fatalf("notes=%d history=%d, want notes=%d history=%d", gotNotes, gotHistory, wantNotes, wantHistory)
	}
}
