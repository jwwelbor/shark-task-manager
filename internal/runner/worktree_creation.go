package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// CreateOwnedWorktree captures the one registration created by Git, then
// binds that registration before the caller can publish ownership.
func (g *GitWorktreeCreator) CreateOwnedWorktree(ctx context.Context, project, path, branch string) (checkout.Binding, error) {
	selected, identity, err := reserveOwnedWorktree(path)
	if err != nil {
		return checkout.Binding{}, err
	}
	defer func() { _ = selected.Close() }()
	common, err := worktreeCommonDir(ctx, project)
	if err != nil {
		return checkout.Binding{}, err
	}
	before, err := worktreeRegistrations(common)
	if err != nil {
		return checkout.Binding{}, err
	}
	if err := g.CreateWorktree(ctx, project, path, branch); err != nil {
		return checkout.Binding{}, err
	}
	after, err := worktreeRegistrations(common)
	if err != nil {
		return checkout.Binding{}, err
	}
	expected, err := newWorktreeRegistration(common, before, after)
	if err != nil {
		return checkout.Binding{}, err
	}
	binding, err := checkout.BindMatching(ctx, path, identity)
	if err != nil {
		return checkout.Binding{}, err
	}
	if binding.GitDir != expected {
		return checkout.Binding{}, fmt.Errorf("%w: created registration changed", checkout.ErrMismatch)
	}
	if err := binding.VerifyCreatedProvenance(ctx, project, branch); err != nil {
		return checkout.Binding{}, err
	}
	return binding, nil
}

func reserveOwnedWorktree(path string) (*os.Root, os.FileInfo, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return nil, nil, fmt.Errorf("reserve worktree directory: %w", err)
	}
	selected, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, err
	}
	identity, err := selected.Stat(".")
	if err != nil {
		_ = selected.Close()
		return nil, nil, err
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

func newWorktreeRegistration(common string, before, after map[string]bool) (string, error) {
	expected := ""
	for name := range after {
		if before[name] {
			continue
		}
		if expected != "" {
			return "", fmt.Errorf("uncertain created worktree registration: multiple additions")
		}
		expected = filepath.Join(common, "worktrees", name)
	}
	if expected == "" {
		return "", fmt.Errorf("uncertain created worktree registration: no addition")
	}
	return expected, nil
}
