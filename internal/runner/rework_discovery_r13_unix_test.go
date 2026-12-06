//go:build !windows

package runner

import (
	"context"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB092_R13_SignaledGitCannotProveAbsence(t *testing.T) {
	isolateGit(t)
	err := exec.Command("sh", "-c", "kill -TERM $$").Run()
	require.Error(t, err)
	require.Error(t, proveNoProjectRepository(context.Background(), t.TempDir(), err))
}
