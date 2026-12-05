package runner

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB119RollbackHasIndependentBoundedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var bounded, alive bool
	creator := &GitWorktreeCreator{cmdFactory: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		_, bounded = ctx.Deadline()
		alive = ctx.Err() == nil
		return exec.CommandContext(ctx, "git", "--version")
	}}
	reason := errors.New("move failed")
	require.ErrorIs(t, creator.restoreWorktree(ctx, t.TempDir(), "original", "quarantine", reason), reason)
	require.True(t, alive, "rollback must outlive the canceled operation")
	require.True(t, bounded, "rollback must have its own deadline")
}
