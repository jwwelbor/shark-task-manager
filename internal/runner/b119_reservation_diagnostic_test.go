package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB119_ReservationOpenFailureReportsRetainedPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "candidate")
	expected := errors.New("injected open failure")
	_, _, err := reserveOwnedWorktreeWithOpen(path, func(string) (*os.Root, error) { return nil, expected })
	require.ErrorIs(t, err, expected)
	require.ErrorContains(t, err, "reservation may be retained at "+path)
	require.DirExists(t, path)
}

func TestB119_ReservationStatFailureReportsRetainedPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "candidate")
	_, _, err := reserveOwnedWorktreeWithOpen(path, func(path string) (*os.Root, error) {
		root, err := os.OpenRoot(path)
		require.NoError(t, err)
		require.NoError(t, root.Close())
		return root, nil
	})
	require.Error(t, err)
	require.ErrorContains(t, err, "reservation may be retained at "+path)
	require.DirExists(t, path)
}
