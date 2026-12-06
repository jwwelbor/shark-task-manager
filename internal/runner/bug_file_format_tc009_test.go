package runner

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
	"github.com/stretchr/testify/require"
)

// The production formatter receives a real checker Result; the diagnostic is
// sized at the writer boundary without replacing the checker or its caller.
func TestTC009_ProductionFormatterOutputBoundary(t *testing.T) {
	checked := filelength.Result{Baseline: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40), ChangedFiles: 1, ChangedPaths: []string{"path with space.go"}}
	header := fmt.Sprintf("check-file-length failed baseline=%s candidate_tree=%s changed_files=1\n", checked.Baseline, checked.CandidateTree)
	path := "changed_path_hex=7061746820776974682073706163652e676f\n"
	for _, size := range []int{4096, 4097} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			diagnostic := strings.Repeat("x", size-len(header)-len(path)-1)
			result, err := formatBugFileCheck(bugFileCheckResult{}, checked, fmt.Errorf("%s", diagnostic))
			require.Error(t, err)
			require.False(t, result.Passed)
			require.Contains(t, result.Output, path)
			require.Equal(t, size == 4097, strings.Contains(result.Output, "[output truncated]"))
			if size == 4096 {
				require.True(t, strings.HasSuffix(result.Output, diagnostic))
			}
			require.LessOrEqual(t, len(result.Output), 4096)
		})
	}
}
