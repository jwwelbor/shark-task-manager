package checkout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
)

const maxGitRecord = 64 * 1024

// openRegistration verifies the Git backlink and its reciprocal .git entry
// from rooted directories, and compares that registration's project with the
// opened project used for evidence. A pathname-only Git query cannot vouch
// for the handle.
func (b Binding) openRegistration(ctx context.Context, project *os.Root) (*os.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	admin, err := os.OpenRoot(b.GitDir)
	if err != nil {
		return nil, fmt.Errorf("%w: open Git registration: %w", ErrMismatch, err)
	}
	if err := b.verifyRegistration(admin, project); err != nil {
		_ = admin.Close()
		return nil, fmt.Errorf("%w: %w", ErrMismatch, err)
	}
	return admin, nil
}

func (b Binding) verifyRegistration(admin, project *os.Root) error {
	link, linked, err := b.checkoutGitEntry(admin)
	if err != nil {
		return err
	}
	repoPath := filepath.Dir(link)
	rel, err := filepath.Rel(repoPath, b.Root)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("registered checkout no longer contains project %q", b.Root)
	}
	repo, err := os.OpenRoot(repoPath)
	if err != nil {
		return err
	}
	defer func() { _ = repo.Close() }()
	if err := sameDirectory(project, repo, rel); err != nil {
		return err
	}
	if !linked {
		return sameDirectory(admin, repo, ".git")
	}
	return verifyGitEntry(repo, admin, b.GitDir)
}

func (b Binding) checkoutGitEntry(admin *os.Root) (string, bool, error) {
	data, err := projectdocs.ReadBoundedRoot(admin, "gitdir", maxGitRecord)
	if errors.Is(err, os.ErrNotExist) && filepath.Base(b.GitDir) == ".git" {
		return b.GitDir, false, nil
	}
	if err != nil {
		return "", false, err
	}
	link := relativeGitPath(b.GitDir, strings.TrimSpace(string(data)))
	if filepath.Base(link) != ".git" {
		return "", false, fmt.Errorf("Git registration has an invalid checkout backlink")
	}
	return link, true, nil
}

func sameDirectory(opened, parent *os.Root, rel string) error {
	original, err := opened.Stat(".")
	if err != nil {
		return err
	}
	current, err := parent.Stat(rel)
	if err != nil || !os.SameFile(original, current) {
		return fmt.Errorf("project or Git directory no longer matches the opened checkout")
	}
	return nil
}

func verifyGitEntry(repo, admin *os.Root, gitDir string) error {
	data, err := projectdocs.ReadBoundedRoot(repo, ".git", maxGitRecord)
	if err != nil {
		return err
	}
	link, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok || relativeGitPath(repo.Name(), link) != gitDir {
		return fmt.Errorf("opened checkout does not refer to the bound Git registration")
	}
	current, err := os.OpenRoot(gitDir)
	if err != nil {
		return err
	}
	defer func() { _ = current.Close() }()
	return sameDirectory(admin, current, ".")
}

func relativeGitPath(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}
