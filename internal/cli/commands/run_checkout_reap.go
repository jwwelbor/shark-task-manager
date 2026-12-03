package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

func (c *runCheckout) cleanupOwned(ctx context.Context, projectRoot string) error {
	journal, err := gaterun.LockCheckoutRuns(ctx, projectRoot, c.binding)
	if err != nil {
		return fmt.Errorf("keeping checkout %s: %w", c.path, err)
	}
	defer func() { _ = journal.Close() }()
	owner, exists, err := journal.Owner()
	if err != nil {
		return fmt.Errorf("keeping checkout %s: %w", c.path, err)
	}
	if !exists {
		if _, err := os.Lstat(c.path); errors.Is(err, os.ErrNotExist) {
			return nil // A concurrent reaper completed removal before clearing ownership.
		} else if err != nil {
			return fmt.Errorf("keeping checkout %s: inspect unowned checkout: %w", c.path, err)
		}
		return fmt.Errorf("keeping checkout %s: owner record is missing while the checkout still exists", c.path)
	}
	return reapCheckoutOwner(ctx, c.creator, projectRoot, c.binding, journal, owner)
}

type boundWorktreeRemover interface {
	RemoveBoundWorktree(context.Context, string, string, checkout.Binding) error
}

func removeOwnedWorktree(ctx context.Context, creator runner.WorktreeCreator, projectRoot, path string, binding checkout.Binding) error {
	if remover, ok := creator.(boundWorktreeRemover); ok {
		if err := remover.RemoveBoundWorktree(ctx, projectRoot, path, binding); err != nil {
			return fmt.Errorf("keeping checkout %s: %w", path, err)
		}
		return nil
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := verifyCheckoutRegistration(ctx, binding); err != nil {
		return fmt.Errorf("keeping checkout %s: %w", path, err)
	}
	if err := creator.RemoveWorktree(ctx, path); err != nil {
		return fmt.Errorf("failed to remove worktree %s: %w", path, err)
	}
	return nil
}

// reapCreatedCheckout verifies the saved registration and all dependent
// results under the same lock used by acceptance.
func reapCreatedCheckout(ctx context.Context, creator runner.WorktreeCreator, projectRoot, runID string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	binding, err := runCheckoutBinding(projectRoot, runID)
	if err != nil || binding == nil {
		return err
	}
	journal, err := gaterun.LockCheckoutRuns(ctx, projectRoot, *binding)
	if err != nil {
		return err
	}
	defer func() { _ = journal.Close() }()
	owner, err := lookupCheckoutOwner(journal, projectRoot, runID)
	if err != nil || owner.Path == "" {
		return err
	}
	return reapCheckoutOwner(ctx, creator, projectRoot, *binding, journal, owner)
}

func runCheckoutBinding(projectRoot, runID string) (*checkout.Binding, error) {
	dir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return nil, err
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists || identity.EntityType == "bug" {
		return nil, err
	}
	return checkout.Decode(identity.EvidenceRoot)
}

func lookupCheckoutOwner(journal *gaterun.CheckoutRuns, projectRoot, runID string) (gaterun.CheckoutOwner, error) {
	owner, found, err := journal.Owner()
	if err != nil || found {
		return owner, err
	}
	dir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return owner, err
	}
	data, exists, err := gaterun.ReadLegacyCheckoutRecord(dir)
	if err != nil {
		return owner, err
	}
	if !exists {
		return owner, nil
	}
	var prior createdCheckout
	if err := json.Unmarshal(data, &prior); err != nil {
		return owner, fmt.Errorf("decode %s: %w", createdCheckoutFile, err)
	}
	return gaterun.CheckoutOwner{Path: prior.Path, StageRunID: runID}, nil
}

func reapCheckoutOwner(ctx context.Context, creator runner.WorktreeCreator, projectRoot string, binding checkout.Binding, journal *gaterun.CheckoutRuns, owner gaterun.CheckoutOwner) error {
	active, err := journal.CreatorActive()
	if err != nil {
		return fmt.Errorf("keeping checkout %s: %w", owner.Path, err)
	}
	if active {
		return nil
	}
	pending, err := journal.Pending()
	if err != nil {
		return fmt.Errorf("keeping checkout %s: %w", owner.Path, err)
	}
	if pending != "" {
		return nil
	}
	if err := removeOwnedWorktree(ctx, creator, projectRoot, owner.Path, binding); err != nil {
		return err
	}
	return clearCheckoutOwner(projectRoot, owner.StageRunID, journal)
}

func clearCheckoutOwner(projectRoot, runID string, journal *gaterun.CheckoutRuns) error {
	if runID != "" {
		dir, err := gaterun.RunDir(projectRoot, runID)
		if err != nil {
			return err
		}
		if err := gaterun.RemoveLegacyCheckoutRecord(dir); err != nil {
			return err
		}
	}
	return journal.ClearOwner()
}
