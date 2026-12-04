// The identity of the checkout a failing stage worked in (B092).
//
// Two equal identities mean the rework changed nothing: same repository,
// worktree and HEAD, same staged and unstaged differences, and the same
// non-ignored untracked files. Only the Shark run directory and registered Shark
// worktrees are left out, as in the bug candidate inventory.

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

const reworkCandidateVersion = "rework-candidate/v1"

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
	ctx       context.Context
	root      string
	limits    candidateLimits
	remaining int64
	hash      hash.Hash
}

func snapshotCheckout(ctx context.Context, dir, projectRoot string, limits candidateLimits) (string, error) {
	snapshot := &candidateSnapshot{ctx: ctx, root: dir, limits: limits, remaining: limits.totalBytes, hash: sha256.New()}
	snapshot.field([]byte(reworkCandidateVersion))
	identity, err := snapshot.identity()
	if err != nil {
		return "", err
	}
	snapshot.root, _, _ = strings.Cut(identity, "\n")
	snapshot.field([]byte(identity))
	if err := snapshot.tracked(); err != nil {
		return "", err
	}
	if err := snapshot.untracked(projectRoot); err != nil {
		return "", err
	}
	after, err := snapshot.identity()
	if err != nil {
		return "", err
	}
	if after != identity {
		return "", fmt.Errorf("repository identity of %q changed during the snapshot", dir)
	}
	return hex.EncodeToString(snapshot.hash.Sum(nil)), nil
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
func (s *candidateSnapshot) identity() (string, error) {
	out, err := s.git("rev-parse", "--show-toplevel", "--absolute-git-dir", "HEAD")
	if err != nil {
		return "", fmt.Errorf("identify repository of %q: %w", s.root, err)
	}
	return string(out), nil
}

// tracked adds the index-to-HEAD and worktree-to-index differences.
func (s *candidateSnapshot) tracked() error {
	flags, err := s.git("ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	if err := rejectHiddenIndexFlags(flags); err != nil {
		return err
	}
	diff := []string{"diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", "--submodule=diff"}
	for _, args := range [][]string{append(slices.Clone(diff), "--cached"), diff} {
		out, err := s.git(args...)
		if err != nil {
			return err
		}
		s.field(out)
	}
	return nil
}

// untracked adds every non-ignored untracked path with its type, executable
// mode and content.
func (s *candidateSnapshot) untracked(projectRoot string) error {
	project := s.runtimeProject(projectRoot)
	prefix, err := reviewRuntimePrefix(project)
	if err != nil {
		return err
	}
	worktrees, err := reviewWorktreePrefixes(s.root, project, s.git)
	if err != nil {
		return err
	}
	listed, err := s.git("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	names := slices.DeleteFunc(strings.Split(string(listed), "\x00"), func(name string) bool {
		return name == "" || reviewRuntimeUntracked(name, prefix, worktrees)
	})
	if len(names) > s.limits.untracked {
		return fmt.Errorf("%w: %d untracked files", errCandidateTooLarge, len(names))
	}
	slices.Sort(names)
	return s.entries(names)
}

// runtimeProject locates the Shark project inside the checkout: where the
// project root sits in it, or in its own repository when the checkout is a
// separate worktree.
func (s *candidateSnapshot) runtimeProject(projectRoot string) string {
	if projectRoot == "" {
		return "."
	}
	if resolved, err := filepath.EvalSymlinks(projectRoot); err == nil {
		if rel, err := filepath.Rel(s.root, resolved); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel)
		}
	}
	if _, rel, err := candidateRepository(s.ctx, projectRoot); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return "."
}

func (s *candidateSnapshot) entries(names []string) error {
	confined, err := os.OpenRoot(s.root)
	if err != nil {
		return err
	}
	// Closing a read-only directory handle cannot affect the inventory.
	defer func() { _ = confined.Close() }()
	for _, name := range names {
		if err := s.ctx.Err(); err != nil {
			return fmt.Errorf("identify checkout: %w", err)
		}
		if err := s.entry(confined, name); err != nil {
			return fmt.Errorf("identify untracked %q: %w", name, err)
		}
	}
	return nil
}

func (s *candidateSnapshot) entry(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	s.field([]byte(name))
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		kind, target, err := bugInventoryLink(root, name, info)
		if err != nil {
			return err
		}
		s.field([]byte(kind))
		s.field(target)
		return nil
	case info.Mode().IsRegular():
		s.field([]byte("file executable=" + strconv.FormatBool(info.Mode()&0o111 != 0)))
		return s.content(root, name, info)
	default:
		return fmt.Errorf("unsupported untracked file type %s", info.Mode().Type())
	}
}

func (s *candidateSnapshot) content(root *os.Root, name string, info os.FileInfo) error {
	file, err := bugOpenVerifiedInventoryFile(root, name, info)
	if err != nil {
		return err
	}
	limit := min(s.limits.fileBytes, s.remaining)
	digest := sha256.New()
	read, copyErr := io.Copy(digest, io.LimitReader(file, limit+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if read > limit {
		return errCandidateTooLarge
	}
	s.remaining -= read
	s.field(digest.Sum(nil))
	return nil
}

// boundedOutput fails a Git command whose output exceeds what is left of the
// snapshot's byte budget.
type boundedOutput struct {
	data  []byte
	limit int64
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if int64(len(b.data)+len(p)) > b.limit {
		return 0, errCandidateTooLarge
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// git runs a read-only Git command at the snapshot root.
func (s *candidateSnapshot) git(args ...string) ([]byte, error) {
	command := gitutil.Command(s.ctx, append([]string{"-c", "core.fsmonitor=false", "-C", s.root}, args...)...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	stdout := &boundedOutput{limit: s.remaining}
	stderr := &strings.Builder{}
	command.Stdout, command.Stderr = stdout, stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], errors.Join(s.ctx.Err(), err), strings.TrimSpace(stderr.String()))
	}
	s.remaining -= int64(len(stdout.data))
	return stdout.data, nil
}
