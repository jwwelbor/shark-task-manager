package note

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// HistoryTxWriter writes one status-history row inside a caller's transaction.
type HistoryTxWriter interface {
	CreateTx(ctx context.Context, tx *sql.Tx, history *models.EntityHistory) error
}

// ResumeRecordBuilder builds the note and history row of one resume record
// from the entity's latest note ID, read inside the writing transaction.
type ResumeRecordBuilder func(latestNoteID int64) (*models.EntityNote, *models.EntityHistory, error)

// CreateNoteWithHistory reads the entity's latest note ID, then inserts the
// built note and history row in one transaction, so the recorded evidence
// bound and both rows commit together or not at all.
func (r *EntityNoteRepository) CreateNoteWithHistory(ctx context.Context, entityType models.EntityType, entityID int64, history HistoryTxWriter, build ResumeRecordBuilder) (err error) {
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("begin note and history transaction: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // The returned error already reports the failed write.
		}
	}()
	var latest int64
	query := `SELECT COALESCE(MAX(id), 0) FROM entity_notes WHERE entity_type = ? AND entity_id = ?`
	if err = tx.QueryRowContext(ctx, query, entityType, entityID).Scan(&latest); err != nil {
		return fmt.Errorf("read latest note id: %w", err)
	}
	note, row, err := build(latest)
	if err != nil {
		return err
	}
	if err = insertNoteTx(ctx, tx, note); err != nil {
		return err
	}
	if err = history.CreateTx(ctx, tx, row); err != nil {
		return fmt.Errorf("write status history: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit note and history: %w", err)
	}
	return nil
}

func insertNoteTx(ctx context.Context, tx *sql.Tx, note *models.EntityNote) error {
	if err := note.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_by, metadata) VALUES (?, ?, ?, ?, ?, ?)`,
		note.EntityType, note.EntityID, note.NoteType, note.Content, note.CreatedBy, note.Metadata)
	if err != nil {
		return fmt.Errorf("failed to create entity note: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}
	note.ID = id
	return nil
}
