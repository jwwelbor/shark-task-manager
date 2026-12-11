package contracts

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/stretchr/testify/require"
)

// QA replays the accepted review's admission decision, so evidence written by
// or after that review must not change it.
func TestTC002QAReplaysOnlyEvidenceBeforeAcceptedReview(t *testing.T) {
	cases := []struct {
		name    string
		finding bool
		after   func(*testing.T, *tc004Lifecycle)
	}{
		{"own dispositioned finding", true, nil},
		{"later malformed metadata", false, tc002AddMalformedReviewNote},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			first, coverage := x.run(t, "first", "fail", nil)
			x.develop(t, "replay-dev")
			tc002ChangeCandidate(t, x, "successor")
			if c.finding {
				t.Setenv("TC004_GATE_FINDING", "yes")
			}
			x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
			require.Equal(t, 1, x.preview(t, "successor").CarriedCount)
			if c.after != nil {
				c.after(t, x)
			}
			tc002ApplyQA(t, x, "successor", "pass", "replay-qa")
		})
	}
}

func tc002AddMalformedReviewNote(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	database, err := db.InitDB(x.f.dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, database.Close()) }()
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, metadata)
		SELECT 'bug', id, 'review', 'later note', '{"gate":5}' FROM bugs WHERE key = 'B001'`)
	require.NoError(t, err)
}
