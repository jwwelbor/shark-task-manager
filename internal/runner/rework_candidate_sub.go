// Content of the submodules and embedded repositories of a candidate (B092).
// Only listings and raw bytes are read there: Git diff or status inside another
// repository could run the programs that repository configures.

package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// maxRepositoryDepth bounds how deeply repositories may nest in a candidate.
const maxRepositoryDepth = 8

// submodules adds the content of the outer checkout's registered submodules.
func (s *candidateSnapshot) submodules(ctx context.Context) error {
	index, err := s.git(ctx, s.root, "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	s.field(index)
	for _, name := range gitlinks(index) {
		s.field([]byte(name))
		if err := s.gitlink(ctx, name, 1); err != nil {
			return fmt.Errorf("identify submodule %q: %w", name, err)
		}
	}
	return nil
}

// gitlinks lists the submodule paths of an `ls-files -s -z` listing.
func gitlinks(index []byte) []string {
	var names []string
	for _, record := range strings.Split(string(index), "\x00") {
		info, name, found := strings.Cut(record, "\t")
		if found && strings.HasPrefix(info, "160000 ") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// gitlink identifies one registered submodule path without following a link.
// The outer differences carry a deletion or type change.
func (s *candidateSnapshot) gitlink(ctx context.Context, name string, depth int) error {
	present, err := s.realDirectory(name)
	if err != nil {
		return err
	}
	if !present {
		s.field([]byte("absent"))
		return nil
	}
	empty, err := s.emptyDirectory(name)
	if err != nil {
		return err
	}
	if empty {
		s.field([]byte("uninitialized"))
		return nil
	}
	return s.repository(ctx, name, depth)
}

// repository adds the HEAD, index and worktree bytes of the repository at name.
func (s *candidateSnapshot) repository(ctx context.Context, name string, depth int) error {
	if depth > maxRepositoryDepth {
		return fmt.Errorf("repositories nest deeper than %d", maxRepositoryDepth)
	}
	dir := filepath.Join(s.root, filepath.FromSlash(name))
	if err := s.verifyTopLevel(ctx, dir); err != nil {
		return err
	}
	head, err := s.head(ctx, dir)
	if err != nil {
		return err
	}
	flags, err := s.git(ctx, dir, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	if err := rejectHiddenIndexFlags(flags); err != nil {
		return err
	}
	index, err := s.git(ctx, dir, "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	paths, err := s.repositoryPaths(ctx, dir)
	if err != nil {
		return err
	}
	s.field([]byte("repository"))
	s.field(head)
	s.field(index)
	s.field([]byte(strconv.Itoa(len(paths))))
	return s.repositoryEntries(ctx, name, paths, gitlinks(index), depth)
}

func (s *candidateSnapshot) verifyTopLevel(ctx context.Context, dir string) error {
	out, err := s.git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	top, err := filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
	if err != nil {
		return err
	}
	if top != dir {
		return fmt.Errorf("directory %q is not the top level of a repository", dir)
	}
	return nil
}

// head is the full HEAD commit, or "unborn" for a repository without one.
func (s *candidateSnapshot) head(ctx context.Context, dir string) ([]byte, error) {
	head, err := s.git(ctx, dir, "rev-parse", "--verify", "-q", "HEAD")
	if !exitedWith(err, 1) {
		return head, err
	}
	ref, refErr := s.git(ctx, dir, "symbolic-ref", "-q", "HEAD")
	if refErr != nil {
		return nil, errors.Join(err, refErr)
	}
	// Only a ref that does not exist is unborn; a broken one is an error.
	_, showErr := s.git(ctx, dir, "show-ref", "--verify", "-q", strings.TrimSpace(string(ref)))
	if !exitedWith(showErr, 1) {
		return nil, errors.Join(err, showErr)
	}
	return []byte("unborn"), nil
}

// exitedWith recognizes only the expected process exit. Joined budget,
// cancellation, or other errors must never be mistaken for an absent ref.
func exitedWith(err error, code int) bool {
	switch e := err.(type) {
	case *exec.ExitError:
		return e.ExitCode() == code
	case interface{ Unwrap() []error }:
		children := e.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !exitedWith(child, code) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return exitedWith(e.Unwrap(), code)
	default:
		return false
	}
}

// repositoryPaths lists the tracked and non-ignored untracked paths of one
// repository, under its own ignore rules and the runner-owned exclusions.
func (s *candidateSnapshot) repositoryPaths(ctx context.Context, dir string) ([]string, error) {
	cached, err := s.git(ctx, dir, "ls-files", "--cached", "-z")
	if err != nil {
		return nil, err
	}
	others, err := untrackedOutsideRunner(dir, s.projectWithin(dir), s.runner(ctx, dir))
	if err != nil {
		return nil, err
	}
	paths := slices.DeleteFunc(strings.Split(string(cached), "\x00"), func(name string) bool { return name == "" })
	paths = append(paths, others...)
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// projectWithin is the Shark project's location relative to the repository at
// dir, or empty when that repository does not hold it.
func (s *candidateSnapshot) projectWithin(dir string) string {
	rel, err := filepath.Rel(dir, filepath.Join(s.root, filepath.FromSlash(s.project)))
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (s *candidateSnapshot) repositoryEntries(ctx context.Context, name string, paths, links []string, depth int) error {
	for _, local := range paths {
		if err := s.visit(ctx, local); err != nil {
			return err
		}
		if err := s.repositoryEntry(ctx, name, local, links, depth); err != nil {
			return fmt.Errorf("identify %q: %w", local, err)
		}
	}
	return nil
}

func (s *candidateSnapshot) repositoryEntry(ctx context.Context, name, local string, links []string, depth int) error {
	if _, isLink := slices.BinarySearch(links, local); isLink {
		return s.gitlink(ctx, path.Join(name, local), depth+1)
	}
	if directory, isRepository := strings.CutSuffix(local, "/"); isRepository {
		return s.repository(ctx, path.Join(name, directory), depth+1)
	}
	return s.listed(path.Join(name, local))
}

// listed adds a path of a repository, which may be a deleted or replaced
// tracked file.
func (s *candidateSnapshot) listed(name string) error {
	present, err := s.realDirectory(path.Dir(name))
	if err != nil {
		return err
	}
	if !present {
		s.field([]byte("missing"))
		return nil
	}
	info, err := s.confined.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.field([]byte("missing"))
		return nil
	case err != nil:
		return err
	case info.IsDir():
		// What the directory holds is listed on its own.
		s.field([]byte("directory"))
		return nil
	}
	return s.entry(name)
}

// visit charges one path to the shared budgets and names it in the inventory.
func (s *candidateSnapshot) visit(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("identify checkout: %w", err)
	}
	if s.entries <= 0 {
		return fmt.Errorf("%w: more than %d untracked files and sub-repository entries", errCandidateTooLarge, s.limits.untracked)
	}
	s.entries--
	s.field([]byte(name))
	return nil
}

// entry adds the type, executable mode and content of a file or link.
func (s *candidateSnapshot) entry(name string) error {
	info, err := s.confined.Lstat(name)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		kind, target, err := bugInventoryLink(s.confined, name, info)
		if err != nil {
			return err
		}
		s.field([]byte(kind))
		s.field(target)
		return nil
	case info.Mode().IsRegular():
		s.field([]byte("file executable=" + strconv.FormatBool(info.Mode()&0o111 != 0)))
		return s.content(name, info)
	default:
		return fmt.Errorf("unsupported file type %s", info.Mode().Type())
	}
}

func (s *candidateSnapshot) content(name string, info os.FileInfo) error {
	file, err := bugOpenVerifiedInventoryFile(s.confined, name, info)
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

// realDirectory reports whether name and all its parents are directories, so
// that nothing is read through a link.
func (s *candidateSnapshot) realDirectory(name string) (bool, error) {
	if name == "." {
		return true, nil
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		info, err := s.confined.Lstat(strings.Join(parts[:i+1], "/"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil || !info.IsDir() {
			return false, err
		}
	}
	return true, nil
}

func (s *candidateSnapshot) emptyDirectory(name string) (bool, error) {
	directory, err := s.confined.Open(name)
	if err != nil {
		return false, err
	}
	_, readErr := directory.Readdirnames(1)
	closeErr := directory.Close()
	if errors.Is(readErr, io.EOF) {
		return true, closeErr
	}
	return false, errors.Join(readErr, closeErr)
}
