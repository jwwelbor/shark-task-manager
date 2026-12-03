package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
)

// RemoveBoundWorktree moves the public registration to a private sibling
// before using Git's path-based removal. A change at the move boundary is
// detected in quarantine and the checkout is restored without forcing.
func (g *GitWorktreeCreator) RemoveBoundWorktree(ctx context.Context, projectRoot, path string, binding checkout.Binding) error {
	ownedRoot, err := canonicalWorktreeRoot(path)
	if err != nil {
		return fmt.Errorf("resolve owned worktree path: %w", err)
	}
	path = ownedRoot
	boundRoot, err := canonicalWorktreeRoot(binding.Root)
	if err != nil {
		return fmt.Errorf("resolve bound worktree path: %w", err)
	}
	rel, err := filepath.Rel(ownedRoot, boundRoot)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%w: project is outside the owned worktree", checkout.ErrMismatch)
	}
	private := worktreeQuarantine(path, binding)
	relocated := binding
	relocated.Root = filepath.Join(private, rel)
	if entry, err := os.Lstat(private); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return fmt.Errorf("%w: quarantine checkout is not a directory: %s", checkout.ErrMismatch, private)
		}
		return g.recoverQuarantinedWorktree(ctx, projectRoot, path, private, relocated)
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(filepath.Dir(private)) // Best-effort removal of an empty quarantine parent.
		return nil
	}
	return g.quarantineOriginal(ctx, projectRoot, path, private, binding, relocated)
}

// canonicalWorktreeRoot removes Windows short-path aliases before comparing
// the caller's path with Binding.Root. If the checkout has already moved
// during a retry, resolve the nearest existing ancestor and preserve the tail.
func canonicalWorktreeRoot(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var tail []string
	for current := absolute; ; current = filepath.Dir(current) {
		canonical, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				canonical = filepath.Join(canonical, tail[i])
			}
			return canonical, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		tail = append(tail, filepath.Base(current))
	}
}

func worktreeQuarantine(path string, binding checkout.Binding) string {
	key := sha256.Sum256([]byte(binding.GitDir + "\x00" + binding.Marker))
	return filepath.Join(filepath.Dir(path), fmt.Sprintf(".shark-reap-%x", key), "worktree")
}

func (g *GitWorktreeCreator) quarantineOriginal(ctx context.Context, project, path, private string, original, relocated checkout.Binding) error {
	opened, err := original.Open(ctx)
	if err != nil {
		return err
	}
	identity, statErr := opened.Stat(".")
	closeErr := opened.Close()
	if err := errors.Join(statErr, closeErr); err != nil {
		return err
	}
	if err := prepareWorktreeQuarantine(filepath.Dir(private)); err != nil {
		return err
	}
	defer func() { _ = os.Remove(filepath.Dir(private)) }() // Best-effort removal; quarantine contents may remain after a failed move.
	if err := g.worktreeCommand(ctx, project, "move", path, private); err != nil {
		return g.quarantineSubmoduleWorktree(ctx, project, path, private, original, relocated, identity, err)
	}
	if err := g.removeQuarantinedWorktree(ctx, project, private, relocated, identity); err != nil {
		return g.restoreWorktree(ctx, project, path, private, err)
	}
	return nil
}

func prepareWorktreeQuarantine(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return fmt.Errorf("worktree quarantine is not a private directory: %s", dir)
	}
	return nil
}

func (g *GitWorktreeCreator) removeQuarantinedWorktree(ctx context.Context, project, private string, binding checkout.Binding, original os.FileInfo) error {
	if err := prepareWorktreeQuarantine(filepath.Dir(private)); err != nil {
		return err
	}
	if err := verifyQuarantinedWorktree(ctx, binding, original); err != nil {
		return err
	}
	if err := g.worktreeCommand(ctx, project, "remove", "--force", private); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(private)) // Best-effort removal after the checkout itself is gone.
	return nil
}

func verifyQuarantinedWorktree(ctx context.Context, binding checkout.Binding, original os.FileInfo) error {
	relocated, err := binding.Open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = relocated.Close() }()
	if original == nil {
		return nil // A restarted cleanup verifies the durable registration.
	}
	after, err := relocated.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(original, after) {
		return fmt.Errorf("%w: checkout changed at removal boundary", checkout.ErrMismatch)
	}
	return nil
}

func (g *GitWorktreeCreator) restoreWorktree(ctx context.Context, project, path, private string, reason error) error {
	rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := g.worktreeCommand(rollback, project, "move", private, path); err != nil {
		return errors.Join(reason, fmt.Errorf("checkout retained at %s after restoration failed: %w", private, err))
	}
	return reason
}

func (g *GitWorktreeCreator) worktreeCommand(ctx context.Context, projectRoot string, args ...string) error {
	factory := g.cmdFactory
	if factory == nil {
		factory = worktreeGitCommand
	}
	cmd := factory(ctx, "git", append([]string{"worktree"}, args...)...)
	cmd.Dir = projectRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git worktree %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
