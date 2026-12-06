//go:build unix

package runner

// TC-C21: a special file in a sub-repository fails the identity.

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB092_C21_SpecialFileInSubRepositoryIsAnError(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	tracked := filepath.Join(nestedRepo(t, root, "nested"), "source.txt")
	require.NoError(t, os.Remove(tracked))
	require.NoError(t, syscall.Mkfifo(tracked, 0o600))

	_, err := limitedDigest(t, root, root, defaultCandidateLimits)

	assert.ErrorContains(t, err, "unsupported file type")
}
