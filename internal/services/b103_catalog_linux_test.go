//go:build linux

package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A8: A corrected later catalog cannot reclassify the original failed read.
func TestB103_A8_CatalogFailureIsNotRechecked(t *testing.T) {
	root := t.TempDir()
	valid, _, err := research.ReadCatalogFromConfig(filepath.Join(root, ".sharkconfig.json"), root)
	require.NoError(t, err)
	pipe := filepath.Join(root, "shark-data", "overrides", "research", "recipes.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(pipe), 0700))
	require.NoError(t, syscall.Mkfifo(pipe, 0600))
	next := pipe + ".next"
	require.NoError(t, syscall.Mkfifo(next, 0600))
	faults := make(chan error, 1)
	stop, done := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	go serveCatalogChanges(pipe, next, valid, stop, done, &reads, faults)
	stopWriter := sync.OnceFunc(func() { close(stop); <-done })
	t.Cleanup(stopWriter)
	rig := newResearchRig(researchPasses()["feature"])
	err = rig.pass(context.Background(), root, researchPasses()["feature"])
	stopWriter()
	requireUnmarked(t, err)
	assert.ErrorContains(t, err, "parse research recipe catalog")
	assert.EqualValues(t, 1, reads.Load(), "classification must not load the catalog again")
	select {
	case err := <-faults:
		require.NoError(t, err)
	default:
	}
	rig.requireNoWrite(t)
}

func serveCatalogChanges(pipe, next string, valid []byte, stop <-chan struct{}, done chan<- struct{}, reads *atomic.Int32, faults chan<- error) {
	defer close(done)
	for {
		select {
		case <-stop:
			return
		default:
		}
		fd, err := syscall.Open(pipe, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			if errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.EINTR) {
				time.Sleep(time.Millisecond)
				continue
			}
			faults <- err
			return
		}
		file := os.NewFile(uintptr(fd), pipe)
		count := reads.Add(1)
		var writeErr, renameErr error
		if count == 1 {
			_, writeErr = file.WriteString("version: [")
			if writeErr == nil {
				renameErr = os.Rename(next, pipe)
			}
		} else {
			_, writeErr = file.Write(valid)
		}
		if err := errors.Join(writeErr, renameErr, file.Close()); err != nil {
			faults <- err
			return
		}
	}
}
