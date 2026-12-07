package runner

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRemoveDispatchPreviewReportsFilesystemFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "preview")
	require.NoError(t, os.Mkdir(path, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(path, "child"), []byte("keep"), 0600))
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	removeDispatchPreview(path)
	require.True(t, strings.Contains(logs.String(), "run.review_preview.cleanup_failed"), logs.String())
	require.DirExists(t, path)
}

func TestRemoveDispatchPreviewAcceptsAlreadyRemovedPath(t *testing.T) {
	removeDispatchPreview(filepath.Join(t.TempDir(), "preview"))
}
