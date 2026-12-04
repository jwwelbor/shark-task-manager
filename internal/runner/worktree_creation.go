package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// CreateOwnedWorktree captures the one registration created by Git, then
// binds that registration before the caller can publish ownership.
func (g *GitWorktreeCreator) CreateOwnedWorktree(ctx context.Context, project, path, branch string) (checkout.Binding, error) {
	common, err := worktreeCommonDir(ctx, project)
	if err != nil {
		return checkout.Binding{}, err
	}
	before, err := worktreeRegistrations(common)
	if err != nil {
		return checkout.Binding{}, err
	}
	selected, identity, err := reserveOwnedWorktree(path)
	if err != nil {
		return checkout.Binding{}, err
	}
	defer func() {
		if selected != nil {
			_ = selected.Close()
		}
	}()
	rollback := func(binding checkout.Binding, cause error) error {
		reservation := selected
		selected = nil
		return g.rollbackOwnedCreationWithReservation(ctx, project, path, reservation, binding, cause)
	}
	if err := g.CreateWorktree(ctx, project, path, branch); err != nil {
		reservation := selected
		selected = nil
		return checkout.Binding{}, errors.Join(err, cleanupFailedReservation(path, common, before, reservation, identity))
	}
	binding, err := checkout.BindMatching(ctx, path, identity)
	if err != nil {
		return checkout.Binding{}, err
	}
	if err := verifyOwnedCreation(ctx, project, branch, common, before, binding); err != nil {
		return checkout.Binding{}, rollback(binding, err)
	}
	return binding, nil
}

func verifyOwnedCreation(ctx context.Context, project, branch, common string, before map[string]bool, binding checkout.Binding) error {
	after, err := worktreeRegistrations(common)
	if err != nil {
		return err
	}
	expected, err := newWorktreeRegistration(common, before, after, binding.GitDir)
	if err != nil {
		return err
	}
	if binding.GitDir != expected {
		return fmt.Errorf("%w: created registration changed", checkout.ErrMismatch)
	}
	return binding.VerifyCreatedProvenance(ctx, project, branch)
}

func (g *GitWorktreeCreator) rollbackOwnedCreationWithReservation(ctx context.Context, project, path string, reservation *os.Root, binding checkout.Binding, cause error) error {
	closeErr := reservation.Close()
	return errors.Join(g.rollbackOwnedCreation(ctx, project, path, binding, cause), closeErr)
}

func (g *GitWorktreeCreator) rollbackOwnedCreation(ctx context.Context, project, path string, binding checkout.Binding, cause error) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := g.RemoveBoundWorktree(cleanupCtx, project, path, binding); err != nil {
		return errors.Join(cause, fmt.Errorf("failed to remove rejected worktree %s: %w", path, err))
	}
	return cause
}

func reserveOwnedWorktree(path string) (*os.Root, os.FileInfo, error) {
	return reserveOwnedWorktreeWithOpen(path, os.OpenRoot)
}

func reserveOwnedWorktreeWithOpen(path string, open func(string) (*os.Root, error)) (*os.Root, os.FileInfo, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return nil, nil, fmt.Errorf("reserve worktree directory: %w", err)
	}
	selected, err := open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("reservation may be retained at %s: %w", path, err)
	}
	identity, err := selected.Stat(".")
	if err != nil {
		_ = selected.Close()
		return nil, nil, fmt.Errorf("reservation may be retained at %s: %w", path, err)
	}
	return selected, identity, nil
}

func worktreeCommonDir(ctx context.Context, project string) (string, error) {
	out, err := gitutil.Command(ctx, "-C", project, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(out))
	if !filepath.IsAbs(common) {
		common = filepath.Join(project, common)
	}
	return filepath.EvalSymlinks(common)
}

func worktreeRegistrations(common string) (map[string]bool, error) {
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	return names, nil
}

func newWorktreeRegistration(common string, before, after map[string]bool, gitDir string) (string, error) {
	registrationsDir := filepath.Join(common, "worktrees")
	name, err := filepath.Rel(registrationsDir, gitDir)
	if err != nil || !filepath.IsLocal(name) || filepath.Dir(name) != "." {
		return "", fmt.Errorf("uncertain created worktree registration: invalid target %q", gitDir)
	}
	if before[name] || !after[name] {
		return "", fmt.Errorf("uncertain created worktree registration: target was not newly registered")
	}
	return filepath.Join(registrationsDir, name), nil
}
