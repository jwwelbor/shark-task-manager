package checkout

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
)

// VerifyCreatedProvenance checks the expected branch and parent repository
// through the bound Git registration before granting cleanup ownership.
func (b Binding) VerifyCreatedProvenance(ctx context.Context, parent, branch string) error {
	if branch == "" {
		return fmt.Errorf("%w: missing created branch", ErrMismatch)
	}
	project, err := b.Open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = project.Close() }()
	admin, err := b.openRegistration(ctx, project)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	head, err := projectdocs.ReadBoundedRoot(admin, "HEAD", maxGitRecord)
	if err != nil || strings.TrimSpace(string(head)) != "ref: refs/heads/"+branch {
		return fmt.Errorf("%w: created checkout branch differs", ErrMismatch)
	}
	return b.verifyCreatedCommon(ctx, admin, parent)
}

func (b Binding) verifyCreatedCommon(ctx context.Context, admin *os.Root, parent string) error {
	common, err := projectdocs.ReadBoundedRoot(admin, "commondir", maxGitRecord)
	if err != nil {
		return fmt.Errorf("%w: read common Git directory: %w", ErrMismatch, err)
	}
	selected, err := filepath.EvalSymlinks(relativeGitPath(b.GitDir, strings.TrimSpace(string(common))))
	if err != nil {
		return fmt.Errorf("%w: resolve common Git directory: %w", ErrMismatch, err)
	}
	out, err := gitutil.Command(ctx, "-C", parent, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return fmt.Errorf("%w: resolve parent Git directory: %w", ErrMismatch, err)
	}
	expected, err := filepath.EvalSymlinks(relativeGitPath(parent, strings.TrimSpace(string(out))))
	if err != nil || selected != expected {
		return fmt.Errorf("%w: created checkout repository differs", ErrMismatch)
	}
	return nil
}
