package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// GateReworkEntry is one persisted GateResult summary inside the rework window.
type GateReworkEntry struct {
	NoteID   int64
	Role     string
	Blockers map[string]struct{}
}

// GateReworkWindowReader reads the persisted rework window of one gate.
type GateReworkWindowReader interface {
	ReadGateReworkWindow(ctx context.Context, projectRoot string, entityType models.EntityType, entityKey, gate string) ([]GateReworkEntry, error)
}

// ReadGateReworkWindow returns the gate's persisted summaries whose note ID is
// greater than the latest valid human resume marker, ordered by note ID. With
// no marker the window is the whole history and must not be empty; a valid
// marker followed by nothing is an empty window. Malformed or ambiguous
// markers fail closed.
func (r GateResultHistoryReader) ReadGateReworkWindow(ctx context.Context, _ string, entityType models.EntityType, entityKey, gate string) ([]GateReworkEntry, error) {
	if gate == "" {
		return nil, fmt.Errorf("rework blocker history is not configured")
	}
	notes, after, marked, err := r.resumeWindowNotes(ctx, entityType, entityKey)
	if err != nil {
		return nil, err
	}
	window, err := gateWindowEntries(notes, gate, after)
	if err != nil {
		return nil, err
	}
	if len(window) == 0 && !marked {
		return nil, fmt.Errorf("no persisted GateResult blocker history for %s gate %s", entityKey, gate)
	}
	return window, nil
}

// resumeWindowNotes lists the entity's gate notes in note-ID order with the ID
// of the latest valid resume marker; marked reports whether one exists.
func (r GateResultHistoryReader) resumeWindowNotes(ctx context.Context, entityType models.EntityType, entityKey string) ([]*models.EntityNote, int64, bool, error) {
	if r.Notes == nil {
		return nil, 0, false, fmt.Errorf("rework blocker history is not configured")
	}
	notes, err := r.Notes.ListNotes(ctx, entityType, entityKey, []string{"review", "review-finding", "decision"})
	if err != nil {
		return nil, 0, false, fmt.Errorf("read persisted gate notes: %w", err)
	}
	sort.SliceStable(notes, func(i, j int) bool { return noteID(notes[i]) < noteID(notes[j]) })
	after, marked, err := latestResumeMarker(notes, entityType, entityKey)
	return notes, after, marked, err
}

// latestGateSummary returns the newest GateResult summary of any gate after
// the latest valid resume marker; found is false when the window has none.
func (r GateResultHistoryReader) latestGateSummary(ctx context.Context, entityType models.EntityType, entityKey string) (gateSummaryNote, bool, error) {
	notes, after, _, err := r.resumeWindowNotes(ctx, entityType, entityKey)
	if err != nil {
		return gateSummaryNote{}, false, err
	}
	for i := len(notes) - 1; i >= 0 && noteID(notes[i]) > after; i-- {
		metadata, include, err := decodeGateSummary(notes[i])
		if err != nil || include {
			return metadata, include, err
		}
	}
	return gateSummaryNote{}, false, nil
}

func noteID(note *models.EntityNote) int64 {
	if note == nil {
		return 0
	}
	return note.ID
}

func gateWindowEntries(notes []*models.EntityNote, gate string, after int64) ([]GateReworkEntry, error) {
	blockersByRun, err := collectRunBlockers(notes, after)
	if err != nil {
		return nil, err
	}
	window := make([]GateReworkEntry, 0)
	for _, note := range notes {
		if noteID(note) <= after {
			continue
		}
		metadata, include, err := gateSummaryMetadata(note, gate)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		set := blockersByRun[metadata.RunID]
		if set == nil {
			set = make(map[string]struct{})
		}
		window = append(window, GateReworkEntry{NoteID: note.ID, Role: metadata.Role, Blockers: set})
	}
	return window, nil
}

// latestResumeMarker returns the note ID of the latest valid resume marker.
// Any malformed marker fails closed, as does a marker whose authorized
// evidence leaves a GateResult summary between it and the marker unreviewed.
func latestResumeMarker(notes []*models.EntityNote, entityType models.EntityType, entityKey string) (int64, bool, error) {
	var latest int64
	marked := false
	for _, note := range notes {
		marker, ok, err := services.ParseReworkResumeMarker(note, entityType, entityKey)
		if err != nil {
			return 0, false, fmt.Errorf("rework window: %w", err)
		}
		if !ok {
			continue
		}
		if unreviewed := unreviewedSummary(notes, marker.AuthorizesThroughNoteID, note.ID); unreviewed != 0 {
			return 0, false, fmt.Errorf("rework window: resume note %d is ambiguous: GateResult note %d was not reviewed", note.ID, unreviewed)
		}
		latest, marked = note.ID, true
	}
	return latest, marked, nil
}

// unreviewedSummary returns a GateResult summary note strictly between the
// authorized evidence and the marker, or 0 when there is none.
func unreviewedSummary(notes []*models.EntityNote, through, marker int64) int64 {
	for _, note := range notes {
		id := noteID(note)
		if id > through && id < marker && isGateSummaryNote(note) {
			return id
		}
	}
	return 0
}

func isGateSummaryNote(note *models.EntityNote) bool {
	if note.Metadata == nil {
		return false
	}
	var probe struct {
		RecordKind string `json:"record_kind"`
	}
	return json.Unmarshal([]byte(*note.Metadata), &probe) == nil && probe.RecordKind == "gate_summary"
}

// trailingReworks counts the consecutive rework-role summaries at the end of a
// gate's window: the automatic reworks taken since the gate last passed.
func trailingReworks(window []GateReworkEntry) int {
	count := 0
	for i := len(window) - 1; i >= 0; i-- {
		if !isReworkRole(window[i].Role) {
			break
		}
		count++
	}
	return count
}
