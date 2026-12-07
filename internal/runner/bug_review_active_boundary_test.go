package runner

import (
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
