package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// NoteTxRepository is the optional transaction-aware capability on
// NoteEntityNoteRepository used inside caller-owned transactions.
type NoteTxRepository interface {
	CreateWithTx(ctx context.Context, tx *sql.Tx, note *models.EntityNote) error
	CreateForSessionWithTx(ctx context.Context, tx *sql.Tx, note *models.EntityNote, entityKey, sessionID string, ttl time.Duration) error
	GetByEntityWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64) ([]*models.EntityNote, error)
	GetByEntityAndTypeWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64, noteTypes []string) ([]*models.EntityNote, error)
}

// AddNoteForSessionWithTx inserts a session-qualified note inside tx without
// touching *sql.DB, returning a post-commit callback for FTS5 indexing.
func (s *NoteService) AddNoteForSessionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, noteType, content, createdBy, metadata, sessionID string, ttl time.Duration) (*models.EntityNote, func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("create session note: transaction is required")
	}
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil, models.ErrClaimMissingSession
	}
	txRepo, ok := s.noteRepo.(NoteTxRepository)
	if !ok {
		return nil, nil, fmt.Errorf("create session note: note repository does not support transactions")
	}
	normalizedKey := strings.ToUpper(strings.TrimSpace(entityKey))
	return s.addNoteTx(ctx, tx, entityType, normalizedKey, noteType, content, createdBy, metadata, func(ctx context.Context, canonicalKey string, note *models.EntityNote) error {
		return txRepo.CreateForSessionWithTx(ctx, tx, note, canonicalKey, sessionID, ttl)
	})
}

// AddNoteWithMetadataWithTx inserts a note inside tx without touching *sql.DB,
// returning a post-commit callback for FTS5 indexing.
func (s *NoteService) AddNoteWithMetadataWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, noteType, content, createdBy, metadata string) (*models.EntityNote, func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("create note: transaction is required")
	}
	txRepo, ok := s.noteRepo.(NoteTxRepository)
	if !ok {
		return nil, nil, fmt.Errorf("create note: note repository does not support transactions")
	}
	return s.addNoteTx(ctx, tx, entityType, entityKey, noteType, content, createdBy, metadata, func(ctx context.Context, _ string, note *models.EntityNote) error {
		return txRepo.CreateWithTx(ctx, tx, note)
	})
}

// ListNotesWithTx reads notes for an entity inside tx without touching *sql.DB.
func (s *NoteService) ListNotesWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string, noteTypes []string) ([]*models.EntityNote, error) {
	if tx == nil {
		return nil, fmt.Errorf("list notes: transaction is required")
	}
	txRepo, ok := s.noteRepo.(NoteTxRepository)
	if !ok {
		return nil, fmt.Errorf("list notes: note repository does not support transactions")
	}
	entityID, err := s.resolveEntityIDTx(ctx, tx, entityType, entityKey)
	if err != nil {
		return nil, err
	}
	if len(noteTypes) > 0 {
		return txRepo.GetByEntityAndTypeWithTx(ctx, tx, entityType, entityID, noteTypes)
	}
	return txRepo.GetByEntityWithTx(ctx, tx, entityType, entityID)
}

func (s *NoteService) addNoteTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, noteType, content, createdBy, metadata string, insert func(context.Context, string, *models.EntityNote) error) (*models.EntityNote, func(), error) {
	if err := models.ValidateNoteType(noteType); err != nil {
		return nil, nil, fmt.Errorf("invalid note type: %w", err)
	}
	metadata = strings.TrimSpace(metadata)
	var metadataPtr *string
	if metadata != "" {
		var obj map[string]interface{}
		if err := json.Unmarshal([]byte(metadata), &obj); err != nil {
			return nil, nil, fmt.Errorf("invalid note metadata: must be a JSON object: %w", err)
		}
		if claimsReworkResume(metadata) {
			return nil, nil, fmt.Errorf("invalid note metadata: %w: %q is written only by the rework resume command", ErrReservedNoteMetadata, ReworkResumeRecordKind)
		}
		metadataPtr = &metadata
	}

	entityID, canonicalKey, err := s.resolveEntityIdentityTx(ctx, tx, entityType, entityKey)
	if err != nil {
		return nil, nil, err
	}

	var createdByPtr *string
	if createdBy != "" {
		createdByPtr = &createdBy
	}
	note := &models.EntityNote{
		EntityType: entityType,
		EntityID:   entityID,
		NoteType:   models.NoteType(noteType),
		Content:    content,
		CreatedBy:  createdByPtr,
		Metadata:   metadataPtr,
	}
	if err := insert(ctx, canonicalKey, note); err != nil {
		return nil, nil, fmt.Errorf("failed to create note: %w", err)
	}
	postCommit := func() {
		_ = indexEntityIfConfigured(ctx, s.searchIndexer, entityType, entityID)
	}
	return note, postCommit, nil
}

func (s *NoteService) resolveEntityIDTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, key string) (int64, error) {
	id, _, err := s.resolveEntityIdentityTx(ctx, tx, entityType, key)
	return id, err
}

func (s *NoteService) resolveEntityIdentityTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, key string) (int64, string, error) {
	repo, err := s.registry.GetRepository(entityType)
	if err != nil {
		return 0, "", fmt.Errorf("failed to resolve entity for note operation: %w", err)
	}
	repo = wrapEntityRepoWithTx(repo, tx)
	entity, err := repo.GetByKey(ctx, noteLookupKey(entityType, key))
	if err != nil {
		return 0, "", fmt.Errorf("%s not found: %s: %w", entityType, key, err)
	}
	if entity == nil {
		return 0, "", fmt.Errorf("%s not found: %s", entityType, key)
	}
	canonical := strings.ToUpper(strings.TrimSpace(entity.GetKey()))
	if canonical == "" {
		canonical = strings.ToUpper(strings.TrimSpace(key))
	}
	return entity.GetID(), canonical, nil
}
