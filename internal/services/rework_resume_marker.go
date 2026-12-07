package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ReworkResumeRecordKind is the reserved note metadata kind written only by
// the human rework resume command (E42-F02). Generic note writes cannot claim
// it, so a marker in the notes table is always a human resume decision.
const ReworkResumeRecordKind = "human_rework_resume"

// ReworkResumeMarkerVersion is the only marker schema version readers accept.
const ReworkResumeMarkerVersion = 1

// ErrReservedNoteMetadata reports an attempt to forge a reserved note record.
var ErrReservedNoteMetadata = errors.New("note metadata record_kind is reserved")

// ReworkResumeMarker is the metadata of one human rework resume decision. It
// binds the reset to one entity, the status it was taken at, and the last
// note ID whose evidence the human reviewed.
type ReworkResumeMarker struct {
	RecordKind              string `json:"record_kind"`
	MarkerVersion           int    `json:"marker_version"`
	EntityType              string `json:"entity_type"`
	EntityKey               string `json:"entity_key"`
	Status                  string `json:"status"`
	Reason                  string `json:"reason"`
	AuthorizesThroughNoteID int64  `json:"authorizes_through_note_id"`
}

// claimsReworkResume reports whether metadata names the reserved record kind.
// Metadata that is not a JSON object is left to the caller's own validation.
func claimsReworkResume(metadata string) bool {
	var probe struct {
		RecordKind string `json:"record_kind"`
	}
	if err := json.Unmarshal([]byte(metadata), &probe); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(probe.RecordKind), ReworkResumeRecordKind)
}

// ParseReworkResumeMarker returns the marker a note carries for the entity.
// A note that does not claim the reserved kind returns ok=false. A note that
// claims it but is malformed, bound to another entity, or authorizes evidence
// it could not have seen returns an error so the caller fails closed.
func ParseReworkResumeMarker(note *models.EntityNote, entityType models.EntityType, entityKey string) (ReworkResumeMarker, bool, error) {
	if note == nil || note.Metadata == nil || !claimsReworkResume(*note.Metadata) {
		return ReworkResumeMarker{}, false, nil
	}
	var marker ReworkResumeMarker
	if err := json.Unmarshal([]byte(*note.Metadata), &marker); err != nil {
		return ReworkResumeMarker{}, true, fmt.Errorf("rework resume note %d is malformed: %w", note.ID, err)
	}
	if err := marker.validate(note, entityType, entityKey); err != nil {
		return ReworkResumeMarker{}, true, fmt.Errorf("rework resume note %d is invalid: %w", note.ID, err)
	}
	return marker, true, nil
}

func (m ReworkResumeMarker) validate(note *models.EntityNote, entityType models.EntityType, entityKey string) error {
	switch {
	case note.NoteType != models.NoteTypeDecision:
		return fmt.Errorf("note type %q is not a decision", note.NoteType)
	case m.RecordKind != ReworkResumeRecordKind:
		return fmt.Errorf("record kind %q is not canonical", m.RecordKind)
	case m.MarkerVersion != ReworkResumeMarkerVersion:
		return fmt.Errorf("marker version %d is not supported", m.MarkerVersion)
	case m.EntityType != string(entityType) || !strings.EqualFold(m.EntityKey, entityKey):
		return fmt.Errorf("marker is bound to %s %q, not %s %q", m.EntityType, m.EntityKey, entityType, entityKey)
	case strings.TrimSpace(m.Reason) == "" || strings.TrimSpace(m.Status) == "":
		return fmt.Errorf("marker has no reason or status")
	case m.AuthorizesThroughNoteID < 0 || m.AuthorizesThroughNoteID >= note.ID:
		return fmt.Errorf("marker authorizes note %d, which does not precede it", m.AuthorizesThroughNoteID)
	}
	return nil
}
