package commands

import (
	"bytes"
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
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
	project := t.TempDir()
	wt := bindWorktree(t, project, "budget")
	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	creator := &deadlineCheckingCreator{}
	c := &runCheckout{creator: creator, path: wt, entityType: "feature", binding: binding}
	require.NoError(t, c.publishOwner(context.Background(), project))
	c.cleanup(&bytes.Buffer{}, project, nil)
	require.True(t, creator.hasDeadline, "teardown must bound worktree operations")
}
