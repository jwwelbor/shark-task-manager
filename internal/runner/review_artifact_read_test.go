package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReviewArtifactReadAcceptsBoundedFileAndRejectsReplacement(t *testing.T) {
	root := t.TempDir()
	regular := filepath.Join(root, "result.json")
	require.NoError(t, os.WriteFile(regular, []byte("verified"), 0600))
	data, err := ReviewReadArtifact(regular, 32)
	require.NoError(t, err)
	require.Equal(t, []byte("verified"), data)
	_, err = ReviewReadArtifact(regular, 4)
	require.Error(t, err)

	target := filepath.Join(root, "target.json")
	require.NoError(t, os.WriteFile(target, []byte("unverified"), 0600))
	link := filepath.Join(root, "replacement.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink fixture unavailable: %v", err)
	}
	_, err = ReviewReadArtifact(link, 32)
	require.Error(t, err)
}
