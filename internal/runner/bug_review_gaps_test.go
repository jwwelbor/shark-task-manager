package runner

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// One malformed field must not hide the path obligations that are still known.
func TestTC005MalformedAngleFieldKeepsEveryKnowableGap(t *testing.T) {
	cases := []struct {
		name, want string
		corrupt    func(*bugAngle)
	}{
		{"first angle version", "angle a: angle and decision review contract versions differ", func(a *bugAngle) { a.ReviewContractVersion = 3 }},
		{"unsupported version", "angle a: angle and decision review contract versions differ", func(a *bugAngle) { a.ReviewContractVersion = 9 }},
		{"candidate", "angle a: candidate mismatch", func(a *bugAngle) { a.CandidateIdentity.Commit = "other" }},
	}
	scope := bugCandidateScope{ChangedFiles: reviewGitPaths{"one.go", "two.go"}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			angles := map[string]bugAngle{}
			for _, name := range reviewAngleNames {
				angles[name] = bugAngle{ReviewedFiles: scope.ChangedFiles, Findings: []bugAngleFinding{}}
			}
			broken := angles["a"]
			broken.ReviewedFiles = reviewGitPaths{"one.go"}
			c.corrupt(&broken)
			angles["a"] = broken
			other := angles["f"]
			other.ReviewedFiles = reviewGitPaths{"two.go"}
			angles["f"] = other
			data, err := json.Marshal(angles)
			require.NoError(t, err)

			err = validateBugReviewAngles(data, scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS")

			require.ErrorContains(t, err, c.want)
			require.ErrorContains(t, err, `angle a: coverage incomplete: missing "two.go"`)
			require.ErrorContains(t, err, `angle f: coverage incomplete: missing "one.go"`)
		})
	}
}

func TestTC005UnreadableSuccessorDeltaKeepsEveryKnowableGap(t *testing.T) {
	scope := bugCandidateScope{ChangedFiles: reviewGitPaths{"one.go", "two.go"}, SuccessorDelta: json.RawMessage(`{"unknown":1}`)}
	angle := bugAngle{ReviewedFiles: reviewGitPaths{"one.go"}, CarriedUnits: []bugCarriedUnit{{Path: "two.go"}}}

	err := checkBugAngleCoverage("a", angle, scope, nil)

	require.ErrorContains(t, err, "decode predecessor comparison")
	require.ErrorContains(t, err, `coverage incomplete: missing "two.go"`)
}

// A mistyped non-path member of one angle must not hide the path gaps of the
// others or of that angle itself.
func TestGapEnumerationSurvivesNonPathAngleFieldErrors(t *testing.T) {
	scope := bugCandidateScope{ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	packet := []byte(`{"a":{"cross_file_fresh":"yes","reviewed_files":[]},"b":"not an object","c":{"reviewed_files":["leaf-a.md"]}}`)
	err := validateBugReviewAnglesWith(packet, scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", nil)
	require.Error(t, err)
	for _, want := range []string{"angle a: unreadable packet", "angle b: unreadable packet", `angle a: coverage incomplete: missing "leaf-a.md"`, `angle b: coverage incomplete: missing "leaf-b.md"`, `angle c: coverage incomplete: missing "leaf-b.md"`} {
		require.Contains(t, err.Error(), want)
	}
}
