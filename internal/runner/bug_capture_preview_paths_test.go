package runner

import (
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
