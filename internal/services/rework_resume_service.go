package services

import (
	"context"
	"database/sql"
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

// ReworkResumeStore is leaf persistence inside the service-owned transaction.
type ReworkResumeStore interface {
	LatestNoteIDTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64) (int64, error)
	CreateTx(ctx context.Context, tx *sql.Tx, row *models.EntityNote) error
}

type ReworkResumeTxStarter interface {
	BeginTxContext(context.Context) (*sql.Tx, error)
}

type ReworkResumeStatusReader interface {
	LatestStatusTx(context.Context, *sql.Tx, models.EntityType, int64) (string, error)
}

type ReworkPauseProof struct {
	ThroughNoteID int64
	Status        string
}

// ReworkPauseVerifier derives a current durable stop and returns the entity
// status and latest note ID observed while proving it. The service compares
// both inside its write transaction to reject a stale proof.
type ReworkPauseVerifier interface {
	VerifyPaused(context.Context, models.EntityType, string) (ReworkPauseProof, error)
}

// ReworkResumeService records a human decision to reset an entity's automatic
// rework window (E42-F02). Rework history evaluated after the marker starts
// empty; nothing earlier is deleted.
type ReworkResumeService struct {
	registry *EntityRegistry
	store    ReworkResumeStore
	tx       ReworkResumeTxStarter
	history  note.HistoryTxWriter
	status   ReworkResumeStatusReader
	pause    ReworkPauseVerifier
	now      func() time.Time
}

// NewReworkResumeService wires the resume service. All dependencies are required.
func NewReworkResumeService(registry *EntityRegistry, store ReworkResumeStore, tx ReworkResumeTxStarter, history note.HistoryTxWriter, status ReworkResumeStatusReader, pause ReworkPauseVerifier) (*ReworkResumeService, error) {
	if registry == nil || store == nil || tx == nil || history == nil || status == nil || pause == nil {
		return nil, fmt.Errorf("ReworkResumeService: registry, store, transaction starter, history writer, status reader and pause verifier are required")
	}
	return &ReworkResumeService{registry: registry, store: store, tx: tx, history: history, status: status, pause: pause, now: time.Now}, nil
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
	proof, err := s.pause.VerifyPaused(ctx, entityType, entityKey)
	if err != nil {
		return nil, fmt.Errorf("resume rework requires a current derived pause: %w", err)
	}
	repo, err := s.registry.GetRepository(entityType)
	if err != nil {
		return nil, fmt.Errorf("resume rework: %w", err)
	}
	entity, err := repo.GetByKey(ctx, entityKey)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %s: %w", entityType, entityKey, err)
	}
	if !strings.EqualFold(strings.TrimSpace(entity.GetStatus()), strings.TrimSpace(proof.Status)) {
		return nil, fmt.Errorf("rework pause status changed; reevaluate before resuming")
	}
	return s.writeResume(ctx, entityType, entity, reason, actor, proof)
}

func (s *ReworkResumeService) writeResume(ctx context.Context, entityType models.EntityType, entity models.Entity, reason, actor string, proof ReworkPauseProof) (*ReworkResumeResult, error) {
	tx, err := s.tx.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin rework resume transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	latest, err := s.validateResumeProofTx(ctx, tx, entityType, entity, proof)
	if err != nil {
		return nil, err
	}
	marker := ReworkResumeMarker{
		RecordKind: ReworkResumeRecordKind, MarkerVersion: ReworkResumeMarkerVersion,
		EntityType: string(entityType), EntityKey: entity.GetKey(), Status: entity.GetStatus(), Reason: reason,
	}
	marker.AuthorizesThroughNoteID = latest
	written, audit, err := s.writeResumeRecords(ctx, tx, entityType, entity, marker, actor)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rework resume: %w", err)
	}
	committed = true
	return &ReworkResumeResult{EntityType: entityType, EntityKey: entity.GetKey(), NoteID: written.ID, HistoryID: audit.ID, Marker: marker}, nil
}

func (s *ReworkResumeService) validateResumeProofTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entity models.Entity, proof ReworkPauseProof) (int64, error) {
	latest, err := s.store.LatestNoteIDTx(ctx, tx, entityType, entity.GetID())
	if err != nil {
		return 0, fmt.Errorf("read latest resume evidence: %w", err)
	}
	if latest != proof.ThroughNoteID {
		return 0, fmt.Errorf("rework pause evidence changed; reevaluate before resuming")
	}
	latestStatus, err := s.status.LatestStatusTx(ctx, tx, entityType, entity.GetID())
	if err != nil {
		return 0, fmt.Errorf("read latest entity status: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(latestStatus), strings.TrimSpace(proof.Status)) || !strings.EqualFold(strings.TrimSpace(latestStatus), strings.TrimSpace(entity.GetStatus())) {
		return 0, fmt.Errorf("rework pause status changed; reevaluate before resuming")
	}
	return latest, nil
}

func (s *ReworkResumeService) writeResumeRecords(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entity models.Entity, marker ReworkResumeMarker, actor string) (*models.EntityNote, *models.EntityHistory, error) {
	written, audit, err := s.resumeRecord(entityType, entity.GetID(), marker, actor)
	if err != nil {
		return nil, nil, err
	}
	if err = s.store.CreateTx(ctx, tx, written); err != nil {
		return nil, nil, fmt.Errorf("write resume note: %w", err)
	}
	if err = s.history.CreateTx(ctx, tx, audit); err != nil {
		return nil, nil, fmt.Errorf("write resume history: %w", err)
	}
	return written, audit, nil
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
