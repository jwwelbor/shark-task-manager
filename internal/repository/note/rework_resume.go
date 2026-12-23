package note

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// HistoryTxWriter writes one status-history row inside a caller's transaction.
type HistoryTxWriter interface {
	CreateTx(ctx context.Context, tx *sql.Tx, history *models.EntityHistory) error
}

// LatestNoteIDTx reads the transaction snapshot used to bind a resume marker
// to the exact history whose pause was evaluated.
func (r *EntityNoteRepository) LatestNoteIDTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64) (int64, error) {
	var latest int64
	query := `SELECT COALESCE(MAX(id), 0) FROM entity_notes WHERE entity_type = ? AND entity_id = ?`
	if err := tx.QueryRowContext(ctx, query, entityType, entityID).Scan(&latest); err != nil {
		return 0, fmt.Errorf("read latest note id: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	return latest, nil
}

// CreateTx inserts one validated note using the caller's transaction.
func (r *EntityNoteRepository) CreateTx(ctx context.Context, tx *sql.Tx, row *models.EntityNote) error {
	return insertNoteTx(ctx, tx, row)
}

func insertNoteTx(ctx context.Context, tx *sql.Tx, note *models.EntityNote) error {
	if err := note.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_by, metadata) VALUES (?, ?, ?, ?, ?, ?)`,
		note.EntityType, note.EntityID, note.NoteType, note.Content, note.CreatedBy, note.Metadata)
	if err != nil {
		return fmt.Errorf("failed to create entity note: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	note.ID = id
	return nil
}
