package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/note"
)

// ErrResumeReasonRequired reports a resume without a nonblank reason.
var ErrResumeReasonRequired = errors.New("a nonblank --reason is required to resume automatic rework")

// ReworkResumeStore writes a resume note and its status-history audit row
// atomically, binding the note to the latest note ID read in the same write.
type ReworkResumeStore interface {
	CreateNoteWithHistory(ctx context.Context, entityType models.EntityType, entityID int64, history note.HistoryTxWriter, build note.ResumeRecordBuilder) error
}

// ReworkResumeService records a human decision to reset an entity's automatic
// rework window (E42-F02). Rework history evaluated after the marker starts
// empty; nothing earlier is deleted.
type ReworkResumeService struct {
	registry *EntityRegistry
	store    ReworkResumeStore
	history  note.HistoryTxWriter
	now      func() time.Time
}

// NewReworkResumeService wires the resume service. All dependencies are required.
func NewReworkResumeService(registry *EntityRegistry, store ReworkResumeStore, history note.HistoryTxWriter) (*ReworkResumeService, error) {
	if registry == nil || store == nil || history == nil {
		return nil, fmt.Errorf("ReworkResumeService: registry, store and history writer are required")
	}
	return &ReworkResumeService{registry: registry, store: store, history: history, now: time.Now}, nil
}

// ReworkResumeResult is the recorded resume decision.
type ReworkResumeResult struct {
	EntityType models.EntityType  `json:"entity_type"`
	EntityKey  string             `json:"entity_key"`
	NoteID     int64              `json:"note_id"`
	HistoryID  int64              `json:"history_id"`
	Marker     ReworkResumeMarker `json:"marker"`
}

// Resume writes the reserved resume marker and the status-history audit for
// the entity at its current status. The reason is trimmed and must not be blank.
func (s *ReworkResumeService) Resume(ctx context.Context, entityType models.EntityType, entityKey, reason, actor string) (*ReworkResumeResult, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, ErrResumeReasonRequired
	}
	repo, err := s.registry.GetRepository(entityType)
	if err != nil {
		return nil, fmt.Errorf("resume rework: %w", err)
	}
	entity, err := repo.GetByKey(ctx, entityKey)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %s: %w", entityType, entityKey, err)
	}
	marker := ReworkResumeMarker{
		RecordKind: ReworkResumeRecordKind, MarkerVersion: ReworkResumeMarkerVersion,
		EntityType: string(entityType), EntityKey: entity.GetKey(), Status: entity.GetStatus(), Reason: reason,
	}
	var written *models.EntityNote
	var audit *models.EntityHistory
	err = s.store.CreateNoteWithHistory(ctx, entityType, entity.GetID(), s.history, func(latest int64) (*models.EntityNote, *models.EntityHistory, error) {
		marker.AuthorizesThroughNoteID = latest
		written, audit, err = s.resumeRecord(entityType, entity.GetID(), marker, actor)
		return written, audit, err
	})
	if err != nil {
		return nil, fmt.Errorf("record rework resume for %s: %w", entityKey, err)
	}
	return &ReworkResumeResult{EntityType: entityType, EntityKey: entity.GetKey(), NoteID: written.ID, HistoryID: audit.ID, Marker: marker}, nil
}

func (s *ReworkResumeService) resumeRecord(entityType models.EntityType, entityID int64, marker ReworkResumeMarker, actor string) (*models.EntityNote, *models.EntityHistory, error) {
	metadata, err := json.Marshal(marker)
	if err != nil {
		return nil, nil, fmt.Errorf("encode resume marker: %w", err)
	}
	text := string(metadata)
	content := "Human resumed automatic rework: " + marker.Reason
	var by *string
	if actor = strings.TrimSpace(actor); actor != "" {
		by = &actor
	}
	status := marker.Status
	n := &models.EntityNote{EntityType: entityType, EntityID: entityID, NoteType: models.NoteTypeDecision, Content: content, CreatedBy: by, Metadata: &text}
	h := &models.EntityHistory{EntityType: entityType, EntityID: entityID, FromStatus: &status, ToStatus: status, ChangedBy: by, Notes: &content, ChangedAt: s.now().UTC()}
	return n, h, nil
}
