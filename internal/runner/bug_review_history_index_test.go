package runner

import (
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
