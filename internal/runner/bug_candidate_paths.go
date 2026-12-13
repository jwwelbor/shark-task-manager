package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// parseCandidatePaths accepts only the explicit parent-provided selection. When
// runtimePrefix is non-empty it also rejects paths overlapping the runtime dir.
func parseCandidatePaths(data []byte, runtimePrefix string) ([]string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var paths reviewGitPaths
	if err := decoder.Decode(&paths); err != nil || len(paths) == 0 {
		return nil, fmt.Errorf("candidate paths must be a nonempty JSON string array")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("candidate paths have trailing data")
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if !validReviewGitPath(path) || (runtimePrefix != "" && selectionOverlapsRuntime(path, runtimePrefix)) || seen[path] {
			return nil, fmt.Errorf("candidate path %q is invalid, repeated, or overlaps runtime", path)
		}
		seen[path] = true
	}
	return []string(paths), nil
}
