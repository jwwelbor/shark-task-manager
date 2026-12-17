package commands

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type deadlineCheckingCreator struct{ hasDeadline bool }

func (*deadlineCheckingCreator) CreateWorktree(context.Context, string, string, string) error {
	return nil
}
func (c *deadlineCheckingCreator) RemoveWorktree(ctx context.Context, _ string) error {
	_, c.hasDeadline = ctx.Deadline()
	return context.DeadlineExceeded
}

func TestB119CleanupUsesBoundedContext(t *testing.T) {
	wt := t.TempDir()
	creator := &deadlineCheckingCreator{}
	w := &sessionWorktree{creator: creator, path: wt, entityType: "feature"}
	w.cleanup(&bytes.Buffer{})
	require.True(t, creator.hasDeadline, "teardown must bound worktree operations")
}
