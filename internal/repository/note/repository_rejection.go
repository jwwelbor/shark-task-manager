package note

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// RejectionNoteMetadata represents the metadata structure for rejection notes
type RejectionNoteMetadata struct {
	HistoryID    int64  `json:"history_id"`
	FromStatus   string `json:"from_status"`
	ToStatus     string `json:"to_status"`
	DocumentPath string `json:"document_path,omitempty"`
}

// RejectionHistoryEntry represents a single rejection in entity rejection history
type RejectionHistoryEntry struct {
	ID             int64   `json:"id"`
	Timestamp      string  `json:"timestamp"`
	FromStatus     string  `json:"from_status"`
	ToStatus       string  `json:"to_status"`
	RejectedBy     string  `json:"rejected_by"`
	Reason         string  `json:"reason"`
	ReasonDocument *string `json:"reason_document"`
	HistoryID      int64   `json:"history_id"`
}

type noteExecer interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

// CreateRejectionNote creates an entity note with note_type=rejection and metadata linking to history
func (r *EntityNoteRepository) CreateRejectionNote(
	ctx context.Context,
	entityType models.EntityType,
	entityID int64,
	historyID int64,
	fromStatus string,
	toStatus string,
	reason string,
	rejectedBy string,
	documentPath *string,
) (_ *models.EntityNote, retErr error) {
	ctx, span := noteTracer.Start(ctx, "EntityNoteRepository.CreateRejectionNote",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "INSERT"),
			attribute.String("db.table", "entity_notes"),
			attribute.String("db.entity_type", string(entityType)),
			attribute.Int64("db.entity_id", entityID),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()
	return createRejectionNoteWithExec(ctx, r.db, entityType, entityID, historyID, fromStatus, toStatus, reason, rejectedBy, documentPath)
}

// CreateRejectionNoteWithTx creates an entity note with note_type=rejection within a transaction.
// This method satisfies the repository.NoteCreator interface used by TaskRepository.
func (r *EntityNoteRepository) CreateRejectionNoteWithTx(
	ctx context.Context,
	tx *sql.Tx,
	entityType models.EntityType,
	entityID int64,
	historyID int64,
	fromStatus string,
	toStatus string,
	reason string,
	rejectedBy string,
	documentPath *string,
) (*models.EntityNote, error) {
	if tx == nil {
		return nil, fmt.Errorf("create rejection note: transaction is required")
	}
	return createRejectionNoteWithExec(ctx, tx, entityType, entityID, historyID, fromStatus, toStatus, reason, rejectedBy, documentPath)
}

func buildRejectionNote(
	entityType models.EntityType,
	entityID int64,
	historyID int64,
	fromStatus, toStatus, reason, rejectedBy string,
	documentPath *string,
) (*models.EntityNote, error) {
	if entityID == 0 {
		return nil, fmt.Errorf("failed to create rejection note: entity_id must be greater than 0")
	}
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("failed to create rejection note: reason cannot be empty or whitespace-only")
	}
	metadata := RejectionNoteMetadata{
		HistoryID:  historyID,
		FromStatus: fromStatus,
		ToStatus:   toStatus,
	}
	if documentPath != nil && *documentPath != "" {
		metadata.DocumentPath = *documentPath
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("failed to create rejection note: failed to marshal metadata: %w", err)
	}
	metadataStr := string(metadataJSON)
	note := &models.EntityNote{
		EntityType: entityType,
		EntityID:   entityID,
		NoteType:   models.NoteTypeRejection,
		Content:    reason,
		CreatedBy:  &rejectedBy,
		Metadata:   &metadataStr,
	}
	if err := note.Validate(); err != nil {
		return nil, fmt.Errorf("failed to create rejection note: validation failed: %w", err)
	}
	return note, nil
}

func createRejectionNoteWithExec(
	ctx context.Context,
	exec noteExecer,
	entityType models.EntityType,
	entityID int64,
	historyID int64,
	fromStatus, toStatus, reason, rejectedBy string,
	documentPath *string,
) (*models.EntityNote, error) {
	note, err := buildRejectionNote(entityType, entityID, historyID, fromStatus, toStatus, reason, rejectedBy, documentPath)
	if err != nil {
		return nil, err
	}
	query := `
		INSERT INTO entity_notes (
			entity_type, entity_id, note_type, content, created_by, metadata
		)
		VALUES (?, ?, ?, ?, ?, ?)
	`
	result, err := exec.ExecContext(ctx, query, note.EntityType, note.EntityID, note.NoteType, note.Content, note.CreatedBy, note.Metadata)
	if err != nil {
		return nil, fmt.Errorf("failed to create rejection note: failed to insert into database: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to create rejection note: failed to get last insert id: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	note.ID = id
	return note, nil
}

// GetRejectionHistory retrieves rejection history for an entity, ordered by most recent first
func (r *EntityNoteRepository) GetRejectionHistory(ctx context.Context, entityType models.EntityType, entityID int64) ([]*RejectionHistoryEntry, error) {
	if entityID == 0 {
		return nil, fmt.Errorf("failed to get rejection history: entity_id must be greater than 0")
	}

	query := `
		SELECT id, created_at, content, created_by, metadata
		FROM entity_notes
		WHERE entity_type = ? AND entity_id = ? AND note_type = ?
		ORDER BY id DESC
	`
	rows, err := r.db.QueryContext(ctx, query, entityType, entityID, models.NoteTypeRejection)
	if err != nil {
		return nil, fmt.Errorf("failed to query rejection history: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	defer rows.Close()

	var entries []*RejectionHistoryEntry
	for rows.Next() {
		entry, err := scanRejectionHistoryRow(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating rejection history: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	if entries == nil {
		entries = make([]*RejectionHistoryEntry, 0)
	}
	return entries, nil
}

func scanRejectionHistoryRow(rows *sql.Rows) (*RejectionHistoryEntry, error) {
	var id int64
	var createdAt, content string
	var createdBy, metadataStr *string
	if err := rows.Scan(&id, &createdAt, &content, &createdBy, &metadataStr); err != nil {
		return nil, fmt.Errorf("failed to scan rejection history: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	var metadata RejectionNoteMetadata
	if metadataStr != nil && *metadataStr != "" {
		// Ignore error - continue with empty metadata if JSON is invalid
		_ = json.Unmarshal([]byte(*metadataStr), &metadata)
	}
	var rejectedByVal string
	if createdBy != nil {
		rejectedByVal = *createdBy
	}
	entry := &RejectionHistoryEntry{
		ID:         id,
		Timestamp:  createdAt,
		FromStatus: metadata.FromStatus,
		ToStatus:   metadata.ToStatus,
		RejectedBy: rejectedByVal,
		Reason:     content,
		HistoryID:  metadata.HistoryID,
	}
	if metadata.DocumentPath != "" {
		entry.ReasonDocument = &metadata.DocumentPath
	}
	return entry, nil
}
