package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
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

// gateNote persists a GateResult sidecar with the given open blockers and
// returns the gate-summary note that points at it.
func gateNote(t *testing.T, root string, id int64, role string, blockers ...string) *models.EntityNote {
	t.Helper()
	runID := fmt.Sprintf("window-run-%d", id)
	dir, err := gaterun.RunDir(root, runID)
	if err != nil {
		t.Fatal(err)
	}
	findings := make([]string, 0, len(blockers))
	for _, b := range blockers {
		findings = append(findings, fmt.Sprintf(`{"severity":"blocker","class_key":%q,"class_statement":"open","fingerprint":%q,"disposition":"open"}`, b, b))
	}
	envelope := fmt.Sprintf(`{"kind":"final","recommended_outcome":"fail","evidence":[{"kind":"test","pointer":"p","summary":"s"}],"gate_result":{"schema_version":1,"summary":"s","findings":[%s]}}`, strings.Join(findings, ","))
	if _, err := gaterun.CreateResult(dir, []byte(envelope)); err != nil {
		t.Fatal(err)
	}
	return windowNote(id, models.NoteType("review"), fmt.Sprintf(`{"record_kind":"gate_summary","gate":"review","run_id":%q,"role":%q}`, runID, role))
}

func resumeNote(id, through int64, key string) *models.EntityNote {
	return windowNote(id, models.NoteTypeDecision, fmt.Sprintf(`{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":%q,"status":"development","reason":"reviewed","authorizes_through_note_id":%d}`, key, through))
}

func readWindow(t *testing.T, root string, notes windowNotes) ([]GateReworkEntry, error) {
	t.Helper()
	return GateResultHistoryReader{Notes: notes}.ReadGateReworkWindow(context.Background(), root, models.EntityTypeBug, "B001", "review")
}

// TestTC005WindowStartsAfterLatestMarkerInNoteIDOrder pins that a resume marker
// starts a new window and that order comes from note ID, never list position.
func TestTC005WindowStartsAfterLatestMarkerInNoteIDOrder(t *testing.T) {
	root := t.TempDir()
	notes := windowNotes{
		gateNote(t, root, 7, "route_rework", "a"),
		resumeNote(4, 3, "B001"),
		gateNote(t, root, 3, "route_rework", "a", "b", "c"),
		gateNote(t, root, 5, "route_rework", "a", "b"),
	}
	window, err := readWindow(t, root, notes)
	if err != nil {
		t.Fatal(err)
	}
	if len(window) != 2 || window[0].NoteID != 5 || window[1].NoteID != 7 {
		t.Fatalf("window = %+v, want notes 5 then 7 after marker 4", window)
	}
	if trailingReworks(window) != 2 {
		t.Fatalf("trailing reworks = %d, want 2", trailingReworks(window))
	}
}

func TestTC005MarkerFollowedByNothingIsAnEmptyWindow(t *testing.T) {
	root := t.TempDir()
	window, err := readWindow(t, root, windowNotes{gateNote(t, root, 1, "route_rework", "a"), resumeNote(2, 1, "B001")})
	if err != nil || len(window) != 0 {
		t.Fatalf("window = %+v err = %v, want empty window", window, err)
	}
	if _, err := readWindow(t, root, windowNotes{}); err == nil {
		t.Fatal("no marker and no history must fail closed")
	}
}

func TestTC005MalformedOrAmbiguousMarkersFailClosed(t *testing.T) {
	root := t.TempDir()
	gate := gateNote(t, root, 1, "route_rework", "a")
	for name, marker := range map[string]*models.EntityNote{
		"undecodable":         windowNote(2, models.NoteTypeDecision, `{"record_kind":"human_rework_resume","marker_version":"one"}`),
		"unknown version":     windowNote(2, models.NoteTypeDecision, `{"record_kind":"human_rework_resume","marker_version":2,"entity_type":"bug","entity_key":"B001","status":"development","reason":"r","authorizes_through_note_id":1}`),
		"other entity":        resumeNote(2, 1, "B002"),
		"blank reason":        windowNote(2, models.NoteTypeDecision, `{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":"B001","status":"development","reason":" ","authorizes_through_note_id":1}`),
		"not a decision note": windowNote(2, models.NoteTypeComment, `{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":"B001","status":"development","reason":"r","authorizes_through_note_id":1}`),
		"future evidence":     resumeNote(2, 2, "B001"),
		"unreviewed summary":  resumeNote(2, 0, "B001"),
	} {
		t.Run(name, func(t *testing.T) {
			if window, err := readWindow(t, root, windowNotes{gate, marker}); err == nil {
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
