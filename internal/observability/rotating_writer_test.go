package observability

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRotatingFileWriter_RotatesAndCapsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shark.log")

	w, err := newRotatingFileWriter(path, 10, 3)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, w.Close()) })
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	for i := 1; i <= 5; i++ {
		_, err := w.Write([]byte(fmt.Sprintf("entry-%d!\n", i)))
		require.NoError(t, err)
	}

	active, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "entry-5!\n", string(active))

	b1, err := os.ReadFile(path + ".1")
	require.NoError(t, err)
	assert.Equal(t, "entry-4!\n", string(b1))

	b2, err := os.ReadFile(path + ".2")
	require.NoError(t, err)
	assert.Equal(t, "entry-3!\n", string(b2))

	b3, err := os.ReadFile(path + ".3")
	require.NoError(t, err)
	assert.Equal(t, "entry-2!\n", string(b3))

	_, err = os.Stat(path + ".4")
	assert.True(t, os.IsNotExist(err), "backup beyond maxBackups must not exist")
}

func TestRotatingFileWriter_ZeroBackupsTruncates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shark.log")

	w, err := newRotatingFileWriter(path, 10, 0)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, w.Close()) })

	_, err = w.Write([]byte("12345678\n"))
	require.NoError(t, err)
	_, err = w.Write([]byte("abcdef\n"))
	require.NoError(t, err)

	active, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "abcdef\n", string(active))
	_, err = os.Stat(path + ".1")
	assert.True(t, os.IsNotExist(err))
}

func TestRotatingFileWriter_DuplicateCloseReturnsErrClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shark.log")

	w, err := newRotatingFileWriter(path, 1024, 3)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	assert.ErrorIs(t, w.Close(), os.ErrClosed)
	_, err = w.Write([]byte("after-close"))
	assert.ErrorIs(t, err, os.ErrClosed)
}

func TestRotatingFileWriter_ConcurrentWritesRaceSafe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "race.log")

	w, err := newRotatingFileWriter(path, 128, 3)
	require.NoError(t, err)
	defer func() { require.NoError(t, w.Close()) }()

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := strings.Repeat(fmt.Sprintf("%d", id), 20) + "\n"
			for range 25 {
				_, writeErr := w.Write([]byte(payload))
				assert.NoError(t, writeErr)
			}
		}(g)
	}
	wg.Wait()

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.LessOrEqual(t, info.Size(), int64(128))
}

func TestFileJSONLExporter_RotatesAndShutsDownCleanly(t *testing.T) {
	dir := t.TempDir()
	exp := NewFileJSONLExporter(dir)
	exp.maxBytes = 100
	exp.maxBackups = 2
	spans := makeTestSpans(t)

	require.NoError(t, exp.ExportSpans(context.Background(), spans))
	require.NoError(t, exp.ExportSpans(context.Background(), spans))
	require.NoError(t, exp.Shutdown(context.Background()))

	_, err := os.Stat(exp.path + ".1")
	require.NoError(t, err, "expected events.jsonl.1 after rotation")
	_, err = os.Stat(exp.path + ".3")
	assert.True(t, os.IsNotExist(err), "must cap backups at maxBackups=2")

	// ExportSpans after Shutdown reopens lazily without error.
	require.NoError(t, exp.ExportSpans(context.Background(), spans[:1]))
	require.NoError(t, exp.Shutdown(context.Background()))
}

func TestRotatingFileWriter_OversizedReopenAndSingleLargeWrite(t *testing.T) {
	dir := t.TempDir()
	preexisting := filepath.Join(dir, "existing.log")
	require.NoError(t, os.WriteFile(preexisting, []byte(strings.Repeat("x", 30)), 0o600))

	w, err := newRotatingFileWriter(preexisting, 20, 2)
	require.NoError(t, err)
	_, err = w.Write([]byte("new\n"))
	require.NoError(t, err)
	require.NoError(t, w.Close())

	backup, err := os.ReadFile(preexisting + ".1")
	require.NoError(t, err)
	assert.Len(t, backup, 30)
	active, err := os.ReadFile(preexisting)
	require.NoError(t, err)
	assert.Equal(t, "new\n", string(active))

	// A single write larger than maxBytes into an empty file must not emit an empty .1 backup.
	empty := filepath.Join(dir, "single.log")
	w2, err := newRotatingFileWriter(empty, 10, 2)
	require.NoError(t, err)
	_, err = w2.Write([]byte("0123456789abcdef\n"))
	require.NoError(t, err)
	require.NoError(t, w2.Close())
	_, err = os.Stat(empty + ".1")
	assert.True(t, os.IsNotExist(err))
}

func TestResolveWriter_FileReturnsRotatingWriter(t *testing.T) {
	dir := t.TempDir()
	w, closer := resolveWriter("logger.log", dir)
	require.NotNil(t, closer)
	t.Cleanup(func() { assert.NoError(t, closer.Close()) })
	_, ok := w.(*rotatingFileWriter)
	assert.True(t, ok, "expected *rotatingFileWriter from resolveWriter")
}
