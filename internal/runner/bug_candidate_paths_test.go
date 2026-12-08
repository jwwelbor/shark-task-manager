package runner

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCandidatePathsRequireExplicitCanonicalNonRuntimePaths(t *testing.T) {
	paths, err := parseCandidatePaths([]byte(`["src/a.go","other path.go"]`), ".shark/")
	require.NoError(t, err)
	require.Equal(t, []string{"src/a.go", "other path.go"}, paths)
	raw, err := parseCandidatePaths([]byte(`["raw-\udcff"]`), ".shark/")
	require.NoError(t, err)
	require.Equal(t, "raw-\xff", raw[0])
	for _, input := range []string{`null`, `[]`, `["../outside"]`, `["."]`, `["src/a.go","src/a.go"]`, `[".shark/runs/a"]`, `["x"] {}`, `[3]`} {
		_, err := parseCandidatePaths([]byte(input), ".shark/")
		require.Error(t, err, input)
	}
}
