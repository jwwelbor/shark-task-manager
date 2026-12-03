package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
)

func (g *GitWorktreeCreator) quarantineSubmoduleWorktree(ctx context.Context, project, path, private string, original, relocated checkout.Binding, opened *os.Root, moveErr error) error {
	eligible, err := original.HasMovableSubmoduleRegistration(ctx)
	if err != nil || !eligible {
		return errors.Join(moveErr, err)
	}
	if err := fileops.RenameExclusive(path, private); err != nil {
		return errors.Join(moveErr, err)
	}
	if err := verifyMovedWorktree(relocated.Root, opened); err != nil {
		if restoreErr := fileops.RenameExclusive(private, path); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("checkout retained at %s after restoration failed: %w", private, restoreErr))
		}
		return err
	}
	return g.repairAndRemoveWorktree(ctx, project, path, private, relocated)
}

func verifyMovedWorktree(path string, original *os.Root) error {
	before, err := original.Stat(".")
	if err != nil {
		return err
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		return fmt.Errorf("%w: checkout changed at removal boundary", checkout.ErrMismatch)
	}
	return nil
}

func (g *GitWorktreeCreator) recoverQuarantinedWorktree(ctx context.Context, project, path, private string, relocated checkout.Binding) error {
	if err := prepareWorktreeQuarantine(filepath.Dir(private)); err != nil {
		return err
	}
	if err := verifyQuarantinedWorktree(ctx, relocated, nil); err == nil {
		return g.removeQuarantinedWorktree(ctx, project, private, relocated, nil)
	}
	return g.repairAndRemoveWorktree(ctx, project, path, private, relocated)
}

func (g *GitWorktreeCreator) repairAndRemoveWorktree(ctx context.Context, project, path, private string, relocated checkout.Binding) error {
	if err := relocated.VerifyRelocatedWorktree(ctx, path, private); err != nil {
		return err
	}
	if err := g.worktreeCommand(ctx, project, "repair", private); err != nil {
		return err
	}
	return g.removeQuarantinedWorktree(ctx, project, private, relocated, nil)
}
