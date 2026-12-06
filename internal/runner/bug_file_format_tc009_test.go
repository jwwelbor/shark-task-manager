package runner

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
	"github.com/stretchr/testify/require"
)

// The production formatter receives a real checker Result; the diagnostic is
// sized at the writer boundary without replacing the checker or its caller.
func TestTC009_ProductionFormatterBoundsStructuredPathRecordsAndDropsErrorText(t *testing.T) {
	paths := make([]string, 20)
	for index := range paths {
		paths[index] = fmt.Sprintf("path-%02d-%s.go", index, strings.Repeat("x", 40))
	}
	checked := filelength.Result{Baseline: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", CandidateTree: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", ChangedFiles: len(paths), ChangedPaths: paths, InventoryComplete: true}
	result, err := formatBugFileCheck(bugFileCheckResult{}, checked, errors.New("password=formatter-secret Authorization: Bearer token-secret unlabeled-secret"))
	require.Error(t, err)
	require.False(t, result.Passed)
	require.Contains(t, result.Output, "reason=local_check_unavailable")
	require.Contains(t, result.Output, "changed_paths_truncated=true")
	for _, secret := range []string{"formatter-secret", "token-secret", "unlabeled-secret"} {
		require.NotContains(t, result.Output, secret)
	}
	require.LessOrEqual(t, len(result.Output), maxBugFileCheckOutput)
}

func TestTC009_ProductionFormatterMarksOverlongViolationPath(t *testing.T) {
	path := strings.Repeat("nested/", 20) + "oversized.go"
	checked := filelength.Result{
		Baseline: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40),
		ChangedFiles: 1, ChangedPaths: []string{path}, InventoryComplete: true,
	}
	violation := &filelength.LimitExceededError{Path: path, BaselineLines: 0, CandidateLines: 501, Limit: 500}
	result, err := formatBugFileCheck(bugFileCheckResult{}, checked, violation)
	require.Error(t, err)
	require.Contains(t, result.Output, "violation_path_truncated=true")
	require.NotContains(t, result.Output, "violation_path_hex=")
	require.Contains(t, result.Output, "line_counts=baseline:0,candidate:501,limit:500")
	require.Contains(t, result.Output, "changed_path_hex=")
	require.NotContains(t, result.Output, path)
}
