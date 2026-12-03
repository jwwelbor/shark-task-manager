package checkout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// HasMovableSubmoduleRegistration reports whether a bound linked checkout
// has initialized submodules and no explicit Git worktree lock. Git cannot
// move such a worktree but can repair its registration after relocation.
func (b Binding) HasMovableSubmoduleRegistration(ctx context.Context) (bool, error) {
	admin, path, err := b.openLinkedRegistration(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = admin.Close() }()
	if _, err := admin.Lstat("locked"); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	modules, err := admin.Lstat("modules")
	if err == nil {
		return modules.IsDir(), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return hasEmbeddedSubmodule(ctx, path)
}

// VerifyCreatedWorktree requires the registration to belong to the linked
// worktree at the exact path requested when creating it.
func (b Binding) VerifyCreatedWorktree(ctx context.Context, path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return err
	}
	admin, registered, err := b.openLinkedRegistration(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	if registered != b.Root || registered != filepath.Join(parent, filepath.Base(absolute)) {
		return fmt.Errorf("%w: worktree %q is registered at %q", ErrMismatch, path, registered)
	}
	return nil
}

func (b Binding) openLinkedRegistration(ctx context.Context) (*os.Root, string, error) {
	project, err := b.Open(ctx)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = project.Close() }()
	admin, err := b.openRegistration(ctx, project)
	if err != nil {
		return nil, "", err
	}
	link, linked, err := b.checkoutGitEntry(admin)
	if err != nil || !linked {
		_ = admin.Close()
		return nil, "", fmt.Errorf("%w: expected a linked worktree", ErrMismatch)
	}
	return admin, filepath.Dir(link), nil
}

// Older submodule layouts have their Git directory inside the worktree
// instead of under the linked checkout's administrative directory.
func hasEmbeddedSubmodule(ctx context.Context, path string) (bool, error) {
	index, err := gitutil.Command(ctx, "-C", path, "-c", "core.fsmonitor=false", "ls-files", "--stage", "-z").Output()
	if err != nil {
		return false, err
	}
	repo, err := os.OpenRoot(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = repo.Close() }()
	for entry := range bytes.SplitSeq(index, []byte{0}) {
		meta, name, _ := bytes.Cut(entry, []byte{'\t'})
		if !bytes.HasPrefix(meta, []byte("160000 ")) || !filepath.IsLocal(string(name)) {
			continue
		}
		_, err := repo.Lstat(filepath.Join(string(name), ".git"))
		if !errors.Is(err, os.ErrNotExist) {
			return err == nil, err
		}
	}
	return false, nil
}

// VerifyRelocatedWorktree checks that worktree has the bound registration
// before Git repairs an interrupted physical move. The administrative
// backlink can still name the original path until repair completes.
func (b Binding) VerifyRelocatedWorktree(ctx context.Context, original, worktree string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	admin, err := os.OpenRoot(b.GitDir)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	marker, err := readMarker(admin)
	if err != nil {
		return fmt.Errorf("%w: read relocated checkout marker: %w", ErrMismatch, err)
	}
	if marker != b.Marker {
		return fmt.Errorf("%w: relocated checkout registration marker differs", ErrMismatch)
	}
	link, linked, err := b.checkoutGitEntry(admin)
	if err != nil || !linked || (link != filepath.Join(original, ".git") && link != filepath.Join(worktree, ".git")) {
		return fmt.Errorf("%w: relocated checkout has no matching Git backlink", ErrMismatch)
	}
	repo, err := os.OpenRoot(worktree)
	if err != nil {
		return err
	}
	defer func() { _ = repo.Close() }()
	return verifyGitEntry(repo, admin, b.GitDir)
}
