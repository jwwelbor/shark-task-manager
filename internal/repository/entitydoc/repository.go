package entitydoc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
)

// EntityDocumentRepository handles polymorphic document linking operations
// for any entity type via the entity_documents table.
type EntityDocumentRepository struct {
	db *dbconn.DB
}

var (
	ErrInvalidEntityType      = errors.New("invalid entity type")
	ErrInvalidEntityID        = errors.New("entity_id must be positive")
	ErrUnlinkBegin            = errors.New("begin association removal transaction:")
	ErrUnlinkDelete           = errors.New("delete entity association:")
	ErrUnlinkVerify           = errors.New("verify entity association removal:")
	ErrUnlinkCommit           = errors.New("commit association removal transaction:")
	ErrUnlinkRollback         = errors.New("rollback association removal transaction:")
	ErrUnlinkAssociationStays = errors.New("entity association remains after delete")
)

// NewEntityDocumentRepository creates a new EntityDocumentRepository
func NewEntityDocumentRepository(db *dbconn.DB) *EntityDocumentRepository {
	return &EntityDocumentRepository{db: db}
}

// validateEntityType checks that the entity type is valid
func validateEntityType(entityType models.EntityType) error {
	if !models.ValidEntityTypes[entityType] {
		return fmt.Errorf("%w: %q", ErrInvalidEntityType, entityType)
	}
	return nil
}

// validateEntityID checks that the entity ID is positive
func validateEntityID(entityID int64) error {
	if entityID <= 0 {
		return fmt.Errorf("%w, got %d", ErrInvalidEntityID, entityID)
	}
	return nil
}

// Link creates an association between an entity and a document.
// If linkType is empty, the SQL column default ("general") is used via COALESCE(NULLIF).
// The method is idempotent: duplicate links are silently ignored via INSERT OR IGNORE.
func (r *EntityDocumentRepository) Link(ctx context.Context, entityType models.EntityType, entityID int64, documentID int64, linkType string) error {
	if err := validateEntityType(entityType); err != nil {
		return err
	}
	if err := validateEntityID(entityID); err != nil {
		return err
	}

	query := `
		INSERT OR IGNORE INTO entity_documents (entity_type, entity_id, document_id, link_type)
		VALUES (?, ?, ?, COALESCE(NULLIF(?, ''), 'general'))
	`

	_, err := r.db.ExecContext(ctx, query, entityType, entityID, documentID, linkType)
	if err != nil {
		return fmt.Errorf("failed to link document: %w", err)
	}

	return nil
}

// Unlink removes the association between an entity and a document.
// If no link exists, the method is a no-op (returns nil error).
// The document itself is NOT deleted.
func (r *EntityDocumentRepository) Unlink(ctx context.Context, entityType models.EntityType, entityID int64, documentID int64) (resultErr error) {
	if err := validateEntityType(entityType); err != nil {
		return err
	}
	if err := validateEntityID(entityID); err != nil {
		return err
	}

	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("%w %w", ErrUnlinkBegin, err)
	}
	defer preserveAssociationRollbackError(tx, &resultErr)

	if err := deleteAndVerifyAssociation(ctx, tx, entityType, entityID, documentID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w %w", ErrUnlinkCommit, err)
	}
	return nil
}

func preserveAssociationRollbackError(tx *sql.Tx, resultErr *error) {
	if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
		*resultErr = errors.Join(*resultErr, fmt.Errorf("%w %w", ErrUnlinkRollback, rollbackErr))
	}
}

func deleteAndVerifyAssociation(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID, documentID int64) error {
	deleteQuery := `
		DELETE FROM entity_documents
		WHERE entity_type = ? AND entity_id = ? AND document_id = ?
	`

	_, err := tx.ExecContext(ctx, deleteQuery, entityType, entityID, documentID)
	if err != nil {
		return fmt.Errorf("%w %w", ErrUnlinkDelete, err)
	}

	var remains bool
	verifyQuery := `
		SELECT EXISTS (
			SELECT 1 FROM entity_documents
			WHERE entity_type = ? AND entity_id = ? AND document_id = ?
		)
	`
	if err := tx.QueryRowContext(ctx, verifyQuery, entityType, entityID, documentID).Scan(&remains); err != nil {
		return fmt.Errorf("%w %w", ErrUnlinkVerify, err)
	}
	if remains {
		return fmt.Errorf("%w (type=%s, entity_id=%d, document_id=%d)", ErrUnlinkAssociationStays, entityType, entityID, documentID)
	}
	return nil
}

// BulkDoc holds a document's key fields alongside the entity it is linked to,
// used for bulk loading all entity-document associations in one query.
type BulkDoc struct {
	EntityType string
	EntityID   int64
	Title      string
	FilePath   string
}

// ListAll returns every entity-document link in one query, suitable for bulk
// assembly of hierarchy responses without N+1 sub-queries.
func (r *EntityDocumentRepository) ListAll(ctx context.Context) ([]*BulkDoc, error) {
	query := `
		SELECT ed.entity_type, ed.entity_id, d.title, d.file_path
		FROM documents d
		INNER JOIN entity_documents ed ON d.id = ed.document_id
		ORDER BY ed.entity_type, ed.entity_id, ed.created_at ASC
	`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list all entity documents: %w", err)
	}
	defer rows.Close()

	docs := make([]*BulkDoc, 0)
	for rows.Next() {
		d := &BulkDoc{}
		if err := rows.Scan(&d.EntityType, &d.EntityID, &d.Title, &d.FilePath); err != nil {
			return nil, fmt.Errorf("failed to scan bulk entity document: %w", err)
		}
		docs = append(docs, d)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating entity documents: %w", err)
	}

	return docs, nil
}

// ListForEntity returns all documents linked to a specific entity,
// ordered by link creation time (most recently linked first).
// Returns an empty non-nil slice if no documents are linked.
func (r *EntityDocumentRepository) ListForEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.Document, error) {
	if err := validateEntityType(entityType); err != nil {
		return nil, err
	}
	if err := validateEntityID(entityID); err != nil {
		return nil, err
	}

	query := `
		SELECT d.id, d.title, d.file_path, ed.created_at
		FROM documents d
		INNER JOIN entity_documents ed ON d.id = ed.document_id
		WHERE ed.entity_type = ? AND ed.entity_id = ?
		ORDER BY ed.created_at DESC
	`

	rows, err := r.db.QueryContext(ctx, query, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("failed to list documents for entity: %w", err)
	}
	defer rows.Close()

	docs := make([]*models.Document, 0)
	for rows.Next() {
		doc := &models.Document{}
		err := rows.Scan(&doc.ID, &doc.Title, &doc.FilePath, &doc.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("failed to scan document: %w", err)
		}
		docs = append(docs, doc)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating documents: %w", err)
	}

	return docs, nil
}
