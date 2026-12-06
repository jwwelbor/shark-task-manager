package filelength

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestEncodedChangedPathsPreservesBytesAndAppliesOutputBound(t *testing.T) {
	paths := []string{"APİ_KEY.go", "second.go"}
	encoded, truncated := EncodedChangedPaths(paths)
	if truncated || len(encoded) != 2 || encoded[0] != hex.EncodeToString([]byte(paths[0])) {
		t.Fatalf("encoded paths = %v, truncated=%v", encoded, truncated)
	}
	long := []string{strings.Repeat("x", maxChangedPathOutput)}
	encoded, truncated = EncodedChangedPaths(long)
	if !truncated || len(encoded) != 0 {
		t.Fatalf("over-budget path records = %v, truncated=%v", encoded, truncated)
	}
}
