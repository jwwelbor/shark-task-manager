package runner

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// windowNotes is a NoteReader that returns its notes in the given order, which
// tests scramble to prove the window is ordered by note ID alone.
type windowNotes []*models.EntityNote

func (n windowNotes) ListNotes(context.Context, models.EntityType, string, []string) ([]*models.EntityNote, error) {
	return n, nil
}

func windowNote(id int64, noteType models.NoteType, metadata string) *models.EntityNote {
	return &models.EntityNote{ID: id, NoteType: noteType, Metadata: &metadata}
}

// gateNotes builds a persisted gate_summary note plus its review-finding notes
// entirely from entity_notes metadata (with no .shark/runs/ sidecar on disk).
// Note IDs allocate id*10 for the summary and id*10+1.. for its findings so
// multiple runs stay uniquely ordered by note ID.
func gateNotes(id int64, role string, blockers ...string) []*models.EntityNote {
	runID := fmt.Sprintf("window-run-%d", id)
	notes := []*models.EntityNote{
		windowNote(id*10, models.NoteType("review"), fmt.Sprintf(`{"record_kind":"gate_summary","gate":"review","run_id":%q,"role":%q}`, runID, role)),
	}
	for i, b := range blockers {
		notes = append(notes, windowNote(id*10+int64(i+1), models.NoteType("review-finding"),
			fmt.Sprintf(`{"record_kind":"finding","gate":"review","run_id":%q,"severity":"blocker","class_key":%q,"fingerprint":%q,"disposition":"open"}`, runID, b, b)))
	}
	return notes
}

func resumeNote(id, through int64, key string) *models.EntityNote {
	return windowNote(id, models.NoteTypeDecision, fmt.Sprintf(`{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":%q,"status":"development","reason":"reviewed","authorizes_through_note_id":%d}`, key, through))
}

func readWindow(t *testing.T, notes windowNotes) ([]GateReworkEntry, error) {
	t.Helper()
	return GateResultHistoryReader{Notes: notes}.ReadGateReworkWindow(context.Background(), "", models.EntityTypeBug, "B001", "review")
}

// TestTC005WindowStartsAfterLatestMarkerInNoteIDOrder pins that a resume marker
// starts a new window and that order comes from note ID, never list position.
func TestTC005WindowStartsAfterLatestMarkerInNoteIDOrder(t *testing.T) {
	var notes windowNotes
	notes = append(notes, gateNotes(7, "route_rework", "a")...)
	notes = append(notes, resumeNote(40, 39, "B001"))
	notes = append(notes, gateNotes(3, "route_rework", "a", "b", "c")...)
	notes = append(notes, gateNotes(5, "route_rework", "a", "b")...)

	window, err := readWindow(t, notes)
	if err != nil {
		t.Fatal(err)
	}
	if len(window) != 2 || window[0].NoteID != 50 || window[1].NoteID != 70 {
		t.Fatalf("window = %+v, want notes 50 then 70 after marker 40", window)
	}
	if trailingReworks(window) != 2 {
		t.Fatalf("trailing reworks = %d, want 2", trailingReworks(window))
	}
}

func TestTC005MarkerFollowedByNothingIsAnEmptyWindow(t *testing.T) {
	notes := append(gateNotes(1, "route_rework", "a"), resumeNote(20, 19, "B001"))
	window, err := readWindow(t, notes)
	if err != nil || len(window) != 0 {
		t.Fatalf("window = %+v err = %v, want empty window", window, err)
	}
	if _, err := readWindow(t, windowNotes{}); err == nil {
		t.Fatal("no marker and no history must fail closed")
	}
}

func TestTC005MalformedOrAmbiguousMarkersFailClosed(t *testing.T) {
	gate := gateNotes(1, "route_rework", "a")
	for name, marker := range map[string]*models.EntityNote{
		"undecodable":         windowNote(20, models.NoteTypeDecision, `{"record_kind":"human_rework_resume","marker_version":"one"}`),
		"unknown version":     windowNote(20, models.NoteTypeDecision, `{"record_kind":"human_rework_resume","marker_version":2,"entity_type":"bug","entity_key":"B001","status":"development","reason":"r","authorizes_through_note_id":10}`),
		"other entity":        resumeNote(20, 19, "B002"),
		"blank reason":        windowNote(20, models.NoteTypeDecision, `{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":"B001","status":"development","reason":" ","authorizes_through_note_id":10}`),
		"not a decision note": windowNote(20, models.NoteTypeComment, `{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":"B001","status":"development","reason":"r","authorizes_through_note_id":10}`),
		"future evidence":     resumeNote(20, 20, "B001"),
		"unreviewed summary":  resumeNote(20, 0, "B001"),
	} {
		t.Run(name, func(t *testing.T) {
			notes := append(append(windowNotes{}, gate...), marker)
			if window, err := readWindow(t, notes); err == nil {
				t.Fatalf("marker %s accepted, window = %+v", name, window)
			}
		})
	}
}

func TestTC004TrailingReworksStopAtTheLastSuccess(t *testing.T) {
	window := []GateReworkEntry{{Role: "route_rework"}, {Role: "success"}, {Role: "kickback_rework"}, {Role: "route_rework"}}
	if got := trailingReworks(window); got != 2 {
		t.Fatalf("trailing reworks = %d, want 2 after the last success", got)
	}
}

func TestTD264_WindowExcludesNonBlockersWithoutSidecarDir(t *testing.T) {
	notes := append(gateNotes(1, "route_rework", "blocker-a"),
		windowNote(18, models.NoteType("review-finding"), `{"record_kind":"finding","gate":"review","run_id":"window-run-1","severity":"non-blocker","class_key":"nb","fingerprint":"nb-1","disposition":"open"}`),
		windowNote(19, models.NoteType("review-finding"), `{"record_kind":"finding","gate":"review","run_id":"window-run-1","severity":"blocker","class_key":"fixed","fingerprint":"b-fixed","disposition":"fixed"}`),
	)
	window, err := readWindow(t, notes)
	if err != nil {
		t.Fatal(err)
	}
	if len(window) != 1 || len(window[0].Blockers) != 1 {
		t.Fatalf("window = %+v, want single blocker", window)
	}
	if _, ok := window[0].Blockers["blocker-a"]; !ok {
		t.Fatalf("window[0].Blockers = %#v, want blocker-a", window[0].Blockers)
	}
}
