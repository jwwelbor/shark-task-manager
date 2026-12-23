// Package note provides the EntityNoteRepository for storing entity notes
// (comments, decisions, rejections, etc.) for epics, features, and tasks.
package note

import (
	"context"
	"database/sql"
	"errors"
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

// noteTracer is the package-level OpenTelemetry tracer for note repository operations.
// Per-package tracers improve observability by attributing spans to the correct sub-package.
var noteTracer = repoutil.NewTracer("internal/repository/note")

// EntityNoteRepository handles CRUD operations for entity notes (epics, features, tasks)
type EntityNoteRepository struct {
	db *dbconn.DB
}

// NewEntityNoteRepository creates a new EntityNoteRepository
func NewEntityNoteRepository(db *dbconn.DB) *EntityNoteRepository {
	return &EntityNoteRepository{db: db}
}

// Create creates a new entity note
func (r *EntityNoteRepository) Create(ctx context.Context, note *models.EntityNote) error {
	return r.insertWithExec(ctx, r.db, note, "", "", 0)
}

// CreateForSession inserts a worker-derived note only while its entity lease is live.
func (r *EntityNoteRepository) CreateForSession(ctx context.Context, note *models.EntityNote, entityKey, sessionID string, ttl time.Duration) error {
	if strings.TrimSpace(sessionID) == "" {
		return models.ErrClaimMissingSession
	}
	return r.insertWithExec(ctx, r.db, note, entityKey, sessionID, ttl)
}

// GetByID retrieves an entity note by its ID
func (r *EntityNoteRepository) GetByID(ctx context.Context, id int64) (_ *models.EntityNote, retErr error) {
	ctx, span := noteTracer.Start(ctx, "EntityNoteRepository.GetByID",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "entity_notes"),
			attribute.Int64("db.id", id),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `
		SELECT id, entity_type, entity_id, note_type, content, created_by, metadata, created_at
		FROM entity_notes
		WHERE id = ?
	`

	note := &models.EntityNote{}
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&note.ID,
		&note.EntityType,
		&note.EntityID,
		&note.NoteType,
		&note.Content,
		&note.CreatedBy,
		&note.Metadata,
		&note.CreatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("entity note not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get entity note: %w: %w", repoerr.ErrDatabaseFailure, err)
	}

	return note, nil
}

// GetByEntity retrieves all notes for a specific entity, ordered by created_at ASC
func (r *EntityNoteRepository) GetByEntity(ctx context.Context, entityType models.EntityType, entityID int64) (_ []*models.EntityNote, retErr error) {
	ctx, span := noteTracer.Start(ctx, "EntityNoteRepository.GetByEntity",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.table", "entity_notes"),
			attribute.String("db.entity_type", string(entityType)),
			attribute.Int64("db.entity_id", entityID),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	return r.getByEntityWithExec(ctx, r.db, entityType, entityID)
}

// GetByEntityAndType retrieves notes for an entity filtered by note type(s)
func (r *EntityNoteRepository) GetByEntityAndType(ctx context.Context, entityType models.EntityType, entityID int64, noteTypes []string) ([]*models.EntityNote, error) {
	return r.getByEntityAndTypeWithExec(ctx, r.db, entityType, entityID, noteTypes)
}

// Delete deletes an entity note by ID
func (r *EntityNoteRepository) Delete(ctx context.Context, id int64) (retErr error) {
	ctx, span := noteTracer.Start(ctx, "EntityNoteRepository.Delete",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "DELETE"),
			attribute.String("db.table", "entity_notes"),
			attribute.Int64("db.id", id),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	query := `DELETE FROM entity_notes WHERE id = ?`

	result, err := r.db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete entity note: %w: %w", repoerr.ErrDatabaseFailure, err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w: %w", repoerr.ErrDatabaseFailure, err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("entity note not found with id %d: %w", id, repoerr.ErrNotFound)
	}

	return nil
}
