package note

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// CreateWithTx creates a new entity note inside tx.
func (r *EntityNoteRepository) CreateWithTx(ctx context.Context, tx *sql.Tx, note *models.EntityNote) error {
	if tx == nil {
		return fmt.Errorf("create entity note: transaction is required")
	}
	return r.insertWithExec(ctx, tx, note, "", "", 0)
}

// CreateForSessionWithTx inserts a worker-derived note inside tx only while its
// entity lease is live under sessionID.
func (r *EntityNoteRepository) CreateForSessionWithTx(ctx context.Context, tx *sql.Tx, note *models.EntityNote, entityKey, sessionID string, ttl time.Duration) error {
	if tx == nil {
		return fmt.Errorf("create session entity note: transaction is required")
	}
	if strings.TrimSpace(sessionID) == "" {
		return models.ErrClaimMissingSession
	}
	return r.insertWithExec(ctx, tx, note, entityKey, sessionID, ttl)
}

// GetByEntityWithTx retrieves all notes for a specific entity inside tx,
// ordered by created_at ASC.
func (r *EntityNoteRepository) GetByEntityWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64) ([]*models.EntityNote, error) {
	if tx == nil {
		return nil, fmt.Errorf("get entity notes: transaction is required")
	}
	return r.getByEntityWithExec(ctx, tx, entityType, entityID)
}

// GetByEntityAndTypeWithTx retrieves notes for an entity filtered by note
// type(s) inside tx.
func (r *EntityNoteRepository) GetByEntityAndTypeWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64, noteTypes []string) ([]*models.EntityNote, error) {
	if tx == nil {
		return nil, fmt.Errorf("get entity notes by type: transaction is required")
	}
	return r.getByEntityAndTypeWithExec(ctx, tx, entityType, entityID, noteTypes)
}

func (r *EntityNoteRepository) insertWithExec(ctx context.Context, exec dbconn.QueryExecutor, note *models.EntityNote, entityKey, sessionID string, ttl time.Duration) (retErr error) {
	ctx, span := noteTracer.Start(ctx, "EntityNoteRepository.Create",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "INSERT"),
			attribute.String("db.table", "entity_notes"),
			attribute.String("db.entity_type", string(note.EntityType)),
			attribute.Int64("db.entity_id", note.EntityID),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	if err := note.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	query := `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_by, metadata)
        SELECT ?, ?, ?, ?, ?, ?`
	args := []any{note.EntityType, note.EntityID, note.NoteType, note.Content, note.CreatedBy, note.Metadata}
	if sessionID != "" {
		query += ` WHERE EXISTS (SELECT 1 FROM entity_claims
            WHERE entity_type = ? AND entity_key = ? AND session_id = ?
            AND (? <= 0 OR unixepoch(CURRENT_TIMESTAMP) - unixepoch(last_heartbeat) <= ?))`
		args = append(args, note.EntityType, entityKey, sessionID, ttl.Seconds(), ttl.Seconds())
	}
	result, err := exec.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to create entity note: %w: %w", repoerr.ErrDatabaseFailure, err)
	}

	if sessionID != "" {
		n, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("check session-qualified note insert: %w: %w", repoerr.ErrDatabaseFailure, err)
		}
		if n != 1 {
			return fmt.Errorf("no live claim for note on %s/%s under the supplied session", note.EntityType, entityKey)
		}
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w: %w", repoerr.ErrDatabaseFailure, err)
	}

	note.ID = id
	return nil
}

func (r *EntityNoteRepository) getByEntityWithExec(ctx context.Context, exec dbconn.QueryExecutor, entityType models.EntityType, entityID int64) ([]*models.EntityNote, error) {
	query := `
		SELECT id, entity_type, entity_id, note_type, content, created_by, metadata, created_at
		FROM entity_notes
		WHERE entity_type = ? AND entity_id = ?
		ORDER BY created_at ASC
	`
	rows, err := exec.QueryContext(ctx, query, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("failed to query entity notes: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	defer rows.Close()
	return scanEntityNoteRows(rows)
}

func (r *EntityNoteRepository) getByEntityAndTypeWithExec(ctx context.Context, exec dbconn.QueryExecutor, entityType models.EntityType, entityID int64, noteTypes []string) ([]*models.EntityNote, error) {
	if len(noteTypes) == 0 {
		return r.getByEntityWithExec(ctx, exec, entityType, entityID)
	}
	placeholders := make([]string, len(noteTypes))
	args := make([]interface{}, len(noteTypes)+2)
	args[0] = entityType
	args[1] = entityID
	for i, noteType := range noteTypes {
		placeholders[i] = "?"
		args[i+2] = noteType
	}
	query := fmt.Sprintf(`
		SELECT id, entity_type, entity_id, note_type, content, created_by, metadata, created_at
		FROM entity_notes
		WHERE entity_type = ? AND entity_id = ? AND note_type IN (%s)
		ORDER BY created_at ASC
	`, strings.Join(placeholders, ","))
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query entity notes by type: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	defer rows.Close()
	return scanEntityNoteRows(rows)
}

func scanEntityNoteRows(rows *sql.Rows) ([]*models.EntityNote, error) {
	var notes []*models.EntityNote
	for rows.Next() {
		note := &models.EntityNote{}
		if err := rows.Scan(
			&note.ID, &note.EntityType, &note.EntityID, &note.NoteType,
			&note.Content, &note.CreatedBy, &note.Metadata, &note.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan entity note: %w: %w", repoerr.ErrDatabaseFailure, err)
		}
		notes = append(notes, note)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating entity notes: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	return notes, nil
}
