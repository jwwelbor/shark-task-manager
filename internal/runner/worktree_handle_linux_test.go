package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/stretchr/testify/require"
)

func TestB119CleanupDoesNotHoldRootAcrossGitMove(t *testing.T) {
	parent, linked := b119Repo(t)
	root := filepath.Dir(filepath.Dir(linked))
	binding, err := checkout.Bind(context.Background(), linked)
	require.NoError(t, err)
	held := false
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if len(args) > 1 && args[1] == "move" {
			entries, err := os.ReadDir("/proc/self/fd")
			require.NoError(t, err)
			for _, entry := range entries {
				target, _ := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
				if target == linked {
					held = true
				}
			}
		}
		return worktreeGitCommand(ctx, name, args...)
	}}
	require.NoError(t, creator.RemoveBoundWorktree(context.Background(), parent, root, binding))
	require.False(t, held, "an os.Root handle prevents Git moving the worktree on Windows")
}
