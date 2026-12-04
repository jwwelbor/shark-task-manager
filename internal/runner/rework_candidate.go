// The identity of the checkout a failing stage worked in (B092).
//
// Two equal identities mean the rework changed nothing: same repository,
// worktree and HEAD, same staged and unstaged differences, the same non-ignored
// untracked files, and the same content in every submodule and embedded
// repository. Only the Shark run directory and registered Shark worktrees are
// left out, as in the bug candidate inventory.

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
)

const reworkCandidateVersion = "rework-candidate/v3"

// candidateLimits bounds one identity snapshot.
type candidateLimits struct {
	elapsed               time.Duration
	untracked             int
	fileBytes, totalBytes int64
}

var defaultCandidateLimits = candidateLimits{
	elapsed: time.Minute, untracked: 20000, fileBytes: 64 << 20, totalBytes: 256 << 20,
}

var errCandidateTooLarge = errors.New("candidate exceeds the identity size limit")

// reworkCandidateDigest identifies the checkout the worker just returned from:
// the selected one or, with none selected, the directory the dispatcher
// inherited. The project root never stands in for it.
func reworkCandidateDigest(ctx context.Context, opts RunOptions, pin checkoutPin) (string, error) {
	return boundedCandidateDigest(ctx, opts, pin, defaultCandidateLimits)
}

func boundedCandidateDigest(ctx context.Context, opts RunOptions, pin checkoutPin, limits candidateLimits) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limits.elapsed)
	defer cancel()
	dir := opts.WorkingDir
	if dir == "" {
		inherited, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve inherited working directory: %w", err)
		}
		dir = inherited
	}
	if err := verifySelectedCheckout(ctx, opts, pin); err != nil {
		return "", err
	}
	first, err := snapshotCheckout(ctx, dir, opts.ProjectRoot, limits)
	if err != nil {
		return "", err
	}
	second, err := snapshotCheckout(ctx, dir, opts.ProjectRoot, limits)
	if err != nil {
		return "", err
	}
	if first != second {
		return "", fmt.Errorf("checkout %q changed while it was being identified", dir)
	}
	return first, verifySelectedCheckout(ctx, opts, pin)
}

func verifySelectedCheckout(ctx context.Context, opts RunOptions, pin checkoutPin) error {
	if err := pin.verify(); err != nil {
		return err
	}
	for _, binding := range []*checkout.Binding{opts.CreatedWorktree, opts.ResearchCheckout} {
		if binding == nil {
			continue
		}
		handle, err := binding.Open(ctx)
		if err != nil {
			return fmt.Errorf("verify selected checkout %q: %w", binding.Root, err)
		}
		_ = handle.Close() // Opening only verified the registration.
	}
	return nil
}

// candidateSnapshot accumulates one length-framed inventory of a checkout.
type candidateSnapshot struct {
	root string // top level of the checkout
	// project is the Shark project's location relative to root.
	project  string
	confined *os.Root
	limits   candidateLimits
	// remaining and entries are the byte and path budgets all levels share.
	remaining int64
	entries   int
	hash      hash.Hash
}

func snapshotCheckout(ctx context.Context, dir, projectRoot string, limits candidateLimits) (string, error) {
	snapshot := &candidateSnapshot{root: dir, limits: limits, remaining: limits.totalBytes, entries: limits.untracked, hash: sha256.New()}
	snapshot.field([]byte(reworkCandidateVersion))
	identity, err := snapshot.identity(ctx)
	if err != nil {
		return "", err
	}
	snapshot.root, _, _ = strings.Cut(identity, "\n")
	snapshot.field([]byte(identity))
	if err := snapshot.contents(ctx, projectRoot); err != nil {
		return "", err
	}
	after, err := snapshot.identity(ctx)
	if err != nil {
		return "", err
	}
	if after != identity {
		return "", fmt.Errorf("repository identity of %q changed during the snapshot", dir)
	}
	return hex.EncodeToString(snapshot.hash.Sum(nil)), nil
}

// contents adds the differences, submodules and untracked paths of the
// checkout.
func (s *candidateSnapshot) contents(ctx context.Context, projectRoot string) error {
	confined, err := os.OpenRoot(s.root)
	if err != nil {
		return err
	}
	// Closing a read-only directory handle cannot affect the inventory.
	defer func() { _ = confined.Close() }()
	s.confined = confined
	s.project, err = s.runtimeProject(ctx, projectRoot)
	if err != nil {
		return err
	}
	if err := s.tracked(ctx); err != nil {
		return err
	}
	if err := s.submodules(ctx); err != nil {
		return err
	}
	return s.untracked(ctx)
}

func (s *candidateSnapshot) field(data []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(data)))
	// hash.Hash.Write is documented never to return an error.
	_, _ = s.hash.Write(length[:])
	_, _ = s.hash.Write(data)
}

// identity reads the repository root, worktree identity and full HEAD, one per
// line, root first.
func (s *candidateSnapshot) identity(ctx context.Context) (string, error) {
	out, err := s.git(ctx, s.root, "rev-parse", "--show-toplevel", "--absolute-git-dir", "HEAD")
	if err != nil {
		return "", fmt.Errorf("identify repository of %q: %w", s.root, err)
	}
	return string(out), nil
}

// outerDiff reports gitlink commit changes without running diff or status
// inside a submodule, whatever the project's ignore settings say.
var outerDiff = []string{"diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "--submodule=short"}

// tracked adds the index-to-HEAD and worktree-to-index differences.
func (s *candidateSnapshot) tracked(ctx context.Context) error {
	flags, err := s.git(ctx, s.root, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	if err := rejectHiddenIndexFlags(flags); err != nil {
		return err
	}
	for _, args := range [][]string{append(slices.Clone(outerDiff), "--cached"), outerDiff} {
		out, err := s.git(ctx, s.root, args...)
		if err != nil {
			return err
		}
		s.field(out)
	}
	return nil
}

// untracked adds every non-ignored untracked path: files and links by content,
// repositories by sub-snapshot.
func (s *candidateSnapshot) untracked(ctx context.Context) error {
	names, err := untrackedOutsideRunner(s.root, s.project, s.runner(ctx, s.root))
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if err := s.visit(ctx, name); err != nil {
			return err
		}
		if directory, isRepository := strings.CutSuffix(name, "/"); isRepository {
			err = s.repository(ctx, directory, 1)
		} else {
			err = s.entry(name)
		}
		if err != nil {
			return fmt.Errorf("identify untracked %q: %w", name, err)
		}
	}
	return nil
}

// runtimeProject locates the Shark project inside the checkout: where the
// project root sits in it, or in its own repository when the checkout is a
// separate worktree.
func (s *candidateSnapshot) runtimeProject(ctx context.Context, projectRoot string) (string, error) {
	if projectRoot == "" {
		return "", nil
	}
	resolved, err := filepath.EvalSymlinks(projectRoot)
	if err != nil {
		return "", fmt.Errorf("resolve runtime project: %w", err)
	}
	if rel, err := filepath.Rel(s.root, resolved); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel), nil
	}
	projectCommon, err := s.commonDir(ctx, resolved)
	if err != nil {
		if absentErr := proveNoProjectRepository(ctx, resolved, err); absentErr == nil {
			return "", nil
		} else {
			return "", fmt.Errorf("identify runtime project repository: %w", absentErr)
		}
	}
	checkoutCommon, err := s.commonDir(ctx, s.root)
	if err != nil {
		return "", fmt.Errorf("identify selected checkout repository: %w", err)
	}
	if projectCommon != checkoutCommon {
		return "", nil
	}
	return s.projectRelativeToRepository(ctx, resolved)
}

func (s *candidateSnapshot) projectRelativeToRepository(ctx context.Context, resolved string) (string, error) {
	top, err := s.git(ctx, resolved, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("identify runtime project root: %w", err)
	}
	root, err := filepath.EvalSymlinks(strings.TrimSpace(string(top)))
	if err != nil {
		return "", fmt.Errorf("resolve runtime project root: %w", err)
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("runtime project is outside its repository")
	}
	return filepath.ToSlash(rel), nil
}

func (s *candidateSnapshot) commonDir(ctx context.Context, dir string) (string, error) {
	out, err := s.git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSpace(string(out)))
}
