package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteEntityFile_ForceAtomicReplacesExistingWithoutPreDelete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o644))

	sawExistingAtRename := false
	w := NewEntityFileWriter()
	w.ioHooks = &fileWriterIOHooks{
		rename: func(src, dst string) error {
			got, err := os.ReadFile(dst)
			require.NoError(t, err, "original file must still exist when staged rename runs")
			assert.Equal(t, "original", string(got))
			sawExistingAtRename = true
			return os.Rename(src, dst)
		},
	}

	res, err := w.WriteEntityFile(WriteOptions{
		Content:        []byte("replacement"),
		ProjectRoot:    dir,
		FilePath:       "doc.md",
		Force:          true,
		UseAtomicWrite: true,
		EntityType:     "tech_debt",
	})
	require.NoError(t, err)
	assert.True(t, sawExistingAtRename)
	assert.True(t, res.Written)
	assert.False(t, res.Linked)
	assert.NotNil(t, res.CreatedFileInfo)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "replacement", string(got))
}

func TestWriteEntityFile_ForceAtomicPreservesExistingOnStagedError(t *testing.T) {
	injected := errors.New("injected failure")
	for _, tc := range []struct {
		name  string
		hooks *fileWriterIOHooks
	}{
		{"write failure", &fileWriterIOHooks{write: func(*os.File, []byte) (int, error) { return 0, injected }}},
		{"sync failure", &fileWriterIOHooks{sync: func(*os.File) error { return injected }}},
		{"rename failure", &fileWriterIOHooks{rename: func(string, string) error { return injected }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "doc.md")
			require.NoError(t, os.WriteFile(path, []byte("original"), 0o644))

			w := NewEntityFileWriter()
			w.ioHooks = tc.hooks

			res, err := w.WriteEntityFile(WriteOptions{
				Content:        []byte("replacement"),
				ProjectRoot:    dir,
				FilePath:       "doc.md",
				Force:          true,
				UseAtomicWrite: true,
				EntityType:     "tech_debt",
			})
			require.ErrorIs(t, err, injected)
			assert.Nil(t, res)

			got, readErr := os.ReadFile(path)
			require.NoError(t, readErr, "existing file must be preserved on %s", tc.name)
			assert.Equal(t, "original", string(got))

			entries, listErr := os.ReadDir(dir)
			require.NoError(t, listErr)
			require.Len(t, entries, 1, "staged temp file must be cleaned up on %s", tc.name)
		})
	}
}
