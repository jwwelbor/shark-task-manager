package runner

import (
	"context"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestTC007HistoryIndexRetainsMalformedGateSummaryForResume(t *testing.T) {
	metadata := `{"record_kind":"gate_summary","run_id":123}`
	notes := []*models.EntityNote{{ID: 5, NoteType: models.NoteType("review"), Metadata: &metadata}}
	index := &reviewHistoryIndex{summaries: map[string][]reviewIndexedSummary{}}
	index.indexNotes(notes)
	credit := &bugCredit{historyIndex: index}
	require.True(t, credit.hasUnreviewedSummary(notes, 3, 7), "malformed gate summaries cannot be skipped by a resume")
}

// A resume recorded after the accepted review must not enter the replay's
// reason index, or it makes an earlier resume look ambiguous.
func TestReplayWindowIndexIgnoresLaterSameReasonEntries(t *testing.T) {
	f := tc002Fixture(t)
	f.acceptSuccessor(3, 2)
	resume := "Human resumed automatic rework: again"
	acceptedReason := *f.history.items[len(f.history.items)-1].Notes
	status := "development"
	add := func(id int64, reason string) {
		r := reason
		f.history.items = append(f.history.items, &models.EntityHistory{ID: id, FromStatus: &status, ToStatus: status, Notes: &r})
	}
	add(1, resume)
	add(6, resume)
	add(7, acceptedReason)
	index, err := f.credit(3).reviewHistory(context.Background(), gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001"})
	require.NoError(t, err)
	require.Equal(t, []int64{1}, historyIDs(index.byReason[resume]), "later same-reason resume is outside the replay window")
	require.Equal(t, []int64{3}, historyIDs(index.byReason[acceptedReason]), "accepted entry stays visible, later duplicates do not")
}

func historyIDs(entries []*models.EntityHistory) []int64 {
	var ids []int64
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	return ids
}
