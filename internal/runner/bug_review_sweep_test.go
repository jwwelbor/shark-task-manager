package runner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Historical pass credit must prove a declared input exists, not just that two
// trees agree it is absent.
func TestTC002PassCreditNeedsTreeEvidenceForDeclaredInput(t *testing.T) {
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
func TestTC003PredecessorReaderRejectsDuplicateMembers(t *testing.T) {
	req := tc003AmbiguousLegacyEvidence(t, tc003CoverageFixture(t, true), "bug_review_angles")
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	_, err := readBugPredecessorEvidence(context.Background(), req, parent, req.RunID, req.EvidenceRoot, req.EnvelopeJSON)
	require.ErrorContains(t, err, "duplicate")
}

// A packet that omits an angle or nulls its file list still owes the operator
// every unmet path and angle.
func TestTC005IncompleteAnglePacketsNameEveryGap(t *testing.T) {
	scope, angles, packet := tc003Packets(t)
	scope.ChangedFiles = reviewGitPaths{"a.go", "z.go"}
	decisions, err := json.Marshal(packet)
	require.NoError(t, err)
	index, err := validateBugReviewDecisions(decisions, scope, "FAIL")
	require.NoError(t, err)
	check := func() error {
		data, err := json.Marshal(angles)
		require.NoError(t, err)
		return validateBugReviewAngles(data, scope, index, "FAIL")
	}
	angles["b"].(map[string]any)["reviewed_files"] = nil
	err = check()
	require.ErrorContains(t, err, "angle b: reviewed_files missing")
	require.ErrorContains(t, err, `angle b: coverage incomplete: missing "a.go"`)
	require.ErrorContains(t, err, `angle b: coverage incomplete: missing "z.go"`)
	delete(angles, "c")
	err = check()
	require.ErrorContains(t, err, "six angle results are required")
	require.ErrorContains(t, err, `angle c: coverage incomplete: missing "a.go"`)
	require.ErrorContains(t, err, `angle c: coverage incomplete: missing "z.go"`)
}
