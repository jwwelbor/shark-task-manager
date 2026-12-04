package runner

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB119_FailedGitCreationCleansEmptyReservation(t *testing.T) {
	parent, _ := b119Repo(t)
	path := filepath.Join(t.TempDir(), "candidate")
	out, err := exec.Command("git", "-C", parent, "branch", "--show-current").Output()
	require.NoError(t, err)
	branch := strings.TrimSpace(string(out))
	require.NotEmpty(t, branch)
	_, err = NewGitWorktreeCreator().CreateOwnedWorktree(context.Background(), parent, path, branch)
	require.Error(t, err)
	require.NoDirExists(t, path)
}
