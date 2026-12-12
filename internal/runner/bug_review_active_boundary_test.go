package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestActiveResumeBoundaryJoinsNoteAndHistoryIDs(t *testing.T) {
	f := tc002Fixture(t)
	marker := services.ReworkResumeMarker{RecordKind: services.ReworkResumeRecordKind, MarkerVersion: 1, EntityType: "bug", EntityKey: "B001", Status: "development", Reason: "resume", AuthorizesThroughNoteID: 1}
	data, err := json.Marshal(marker)
	require.NoError(t, err)
	metadata, status, reason := string(data), "development", "Human resumed automatic rework: resume"
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 30, NoteType: models.NoteTypeDecision, Content: reason, Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 8, FromStatus: &status, ToStatus: status, Notes: &reason})
	req := tc001CoverageFixture(t)
	lower, err := f.credit(0).activeReviewResumeBoundary(req, f.notes.items, f.history.items)
	require.NoError(t, err)
	require.EqualValues(t, 8, lower)
	f.history.items = f.history.items[:1]
	_, err = f.credit(0).activeReviewResumeBoundary(req, f.notes.items, f.history.items)
	require.ErrorContains(t, err, "unbound")
}

// A resume audit whose marker note is gone, or no longer classified as one,
// must not leave the pre-resume predecessor creditable (AC-002).
func TestTC002ResumeAuditWithoutMarkerEarnsNoCarry(t *testing.T) {
	status, reason := "development", "Human resumed automatic rework: resume"
	ambiguous := `{"record_kind":"human_rework_resume","record_kind":"other","marker_version":1,"entity_type":"bug","entity_key":"B001","status":"development","reason":"resume","authorizes_through_note_id":1}`
	for name, metadata := range map[string]*string{"missing note": nil, "ambiguously classified note": &ambiguous} {
		orphaned := func(t *testing.T) *creditFixture {
			f := tc002Fixture(t)
			if metadata != nil {
				f.notes.items = append(f.notes.items, &models.EntityNote{ID: 3, NoteType: models.NoteTypeDecision, Content: reason, Metadata: metadata})
			}
			f.history.items = append(f.history.items, &models.EntityHistory{ID: 3, FromStatus: &status, ToStatus: status, Notes: &reason})
			return f
		}
		t.Run(name+"/admission", func(t *testing.T) {
			f := orphaned(t)
			packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
			require.ErrorContains(t, f.check(packet, f.credit(0)), "resume audit has no marker")
		})
		t.Run(name+"/review fold", func(t *testing.T) {
			f := orphaned(t)
			_, err := f.credit(0).activeFindingHistory(context.Background(), f.replayReq())
			require.ErrorContains(t, err, "resume audit has no marker")
		})
	}
}

// Two markers sharing one audit means an audit is missing, so neither is proof.
func TestTC002ResumeMarkersSharingOneAuditEarnNoCarry(t *testing.T) {
	f := tc002Fixture(t)
	f.addResumes(t, 1, 0) // audit predates the predecessor, so only the join can refuse
	second := *f.notes.items[len(f.notes.items)-1]
	second.ID = 4
	f.notes.items = append(f.notes.items, &second)
	f.notes.items[0].ID = 5 // the predecessor's summary follows both resume notes
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.ErrorContains(t, f.check(packet, f.credit(0)), "share one audit")
	_, err := f.credit(0).activeFindingHistory(context.Background(), f.replayReq())
	require.ErrorContains(t, err, "share one audit")
}
