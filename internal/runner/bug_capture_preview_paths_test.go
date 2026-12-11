package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC007DispatchPreviewRejectsUnrepresentableGitBytes(t *testing.T) {
	dir := t.TempDir()
	preview := &ReviewPreview{Units: []ReviewPreviewUnit{{Path: string([]byte{'x', 0xff})}, {Path: "x\ufffd"}}}
	path, err := writeDispatchPreview(dir, preview)
	require.ErrorContains(t, err, "UTF-8")
	require.Empty(t, path)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestTC007DispatchPreviewPreservesDistinctUnicodePathAndRejectsByteInput(t *testing.T) {
	dir := t.TempDir()
	preview := &ReviewPreview{Units: []ReviewPreviewUnit{{Path: "x\ufffd"}}, CarryUnits: map[string][]bugCarriedUnit{
		"a": {{Inputs: reviewGitPaths{string([]byte{'x', 0xff})}}},
	}}
	_, err := writeDispatchPreview(dir, preview)
	require.ErrorContains(t, err, "UTF-8")
	preview.CarryUnits = nil
	path, err := writeDispatchPreview(dir, preview)
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(data), "x\ufffd")
}

// Delta paths come from the predecessor comparison and may lie outside the
// manifest, so the guard has to belong to the type, not to the unit lists.
func TestTC007PreviewEncodingRejectsUnrepresentableBytesInEveryPathList(t *testing.T) {
	bad := string([]byte{'x', 0xff})
	cases := map[string]ReviewPreview{
		"unit":          {Units: []ReviewPreviewUnit{{Path: bad}}},
		"carry path":    {CarryUnits: map[string][]bugCarriedUnit{"a": {{Path: reviewGitPath(bad)}}}},
		"carry input":   {CarryUnits: map[string][]bugCarriedUnit{"a": {{Inputs: reviewGitPaths{bad}}}}},
		"fresh":         tc007Assignment(reviewAngleAssignment{FreshPaths: []string{bad}}),
		"delta":         tc007Assignment(reviewAngleAssignment{DeltaPaths: []string{bad}}),
		"base context":  tc007Assignment(reviewAngleAssignment{BaseContext: []string{bad}}),
		"delta context": tc007Assignment(reviewAngleAssignment{DeltaContext: []string{bad}}),
		"base diff":     tc007Assignment(reviewAngleAssignment{BaseDiffPath: bad}),
		"delta diff":    tc007Assignment(reviewAngleAssignment{DeltaDiffPath: bad}),
	}
	for name, preview := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := json.Marshal(&preview)
			require.ErrorContains(t, err, "UTF-8")
			var out bytes.Buffer
			require.ErrorContains(t, json.NewEncoder(&out).Encode(preview), "UTF-8")
			require.Empty(t, out.String())
		})
	}
}

func tc007Assignment(assignment reviewAngleAssignment) ReviewPreview {
	return ReviewPreview{Assignments: &reviewAssignments{Angles: map[string]reviewAngleAssignment{"a": assignment}}}
}
