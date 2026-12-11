package runner

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Historical pass credit must prove a declared input exists, not just that two
// trees agree it is absent.
func TestSupplementaryPassCreditNeedsTreeEvidenceForDeclaredInput(t *testing.T) {
	f := newCreditFixture(t, nil)
	f.seedPredecessor(func(angles map[string]bugAngle) {
		for name, angle := range angles {
			angle.ReviewedFiles = append(angle.ReviewedFiles, "absent.md")
			angles[name] = angle
		}
	})
	require.NoError(t, f.check(f.packet(nil), f.credit(0)))
	absent := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Inputs = reviewGitPaths{"absent.md"} })
	require.ErrorContains(t, f.check(absent, f.credit(0)), "no tree entry")
}

// A historical pass predecessor has no coverage receipt guarding its packet, so
// last-member-wins decoding could narrow what that review recorded.
func TestSupplementaryPredecessorReaderRejectsDuplicateMembers(t *testing.T) {
	req := tc003AmbiguousLegacyEvidence(t, tc003CoverageFixture(t, true), "bug_review_angles")
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	_, err := readBugPredecessorEvidence(context.Background(), req, parent, req.RunID, req.EvidenceRoot, req.EnvelopeJSON)
	require.ErrorContains(t, err, "duplicate")
}

// QA and measurement readers must not let last-member-wins decoding hide
// carried units or lower a raw severity.
func TestSupplementaryLaterReadersRejectDuplicateMembers(t *testing.T) {
	_, err := rawSeveritiesFromAngles([]byte(`{"a":{"findings":[{"severity":"blocker"}],"findings":[]}}`))
	require.ErrorContains(t, err, "duplicate")
	req := tc003AmbiguousLegacyEvidence(t, tc003CoverageFixture(t, true), "bug_review_angles")
	require.ErrorContains(t, verifyQACoverageOrFreshFallback(context.Background(), req), "duplicate")
}
