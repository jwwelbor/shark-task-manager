// Retained review snapshot validation and the confined source inventory behind
// bug gate admission.

package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

func validateBugSnapshot(ctx context.Context, root string, scope bugCandidateScope, git bugGitWithEnv, run bugGitRunner) error {
	if err := validateRetainedSnapshot(ctx, root, scope); err != nil {
		return err
	}
	if err := validateSnapshotSource(root, scope, run); err != nil {
		return err
	}
	return reconstructSnapshotTree(scope, git)
}
func validateSnapshotSource(root string, scope bugCandidateScope, run bugGitRunner) error {
	source := scope.Source
	if err := sameBugProject(root, source.SourceRoot); err != nil {
		return fmt.Errorf("snapshot source mismatch: %w", err)
	}
	if err := validateSnapshotSelection(root, scope, run); err != nil {
		return err
	}
	head, err := run("rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(string(head)) != source.SourceCommit {
		return fmt.Errorf("snapshot source commit changed")
	}
	return validateSnapshotInventory(root, source, run)
}
func validateSnapshotSelection(root string, scope bugCandidateScope, run bugGitRunner) error {
	source := scope.Source
	if normalizedRuntimeProject(source.RuntimeProject) != scope.RuntimeProject || source.CandidateCommit != scope.CandidateCommit || source.CandidateTree != scope.CandidateTree || len(source.SelectedPaths) == 0 {
		return fmt.Errorf("snapshot identity mismatch")
	}
	prefix, err := reviewRuntimePrefix(scope.RuntimeProject)
	if err != nil {
		return err
	}
	worktrees, err := reviewWorktreePrefixes(root, scope.RuntimeProject, run)
	if err != nil {
		return err
	}
	return validateSnapshotPaths(source.SelectedPaths, prefix, worktrees)
}

func validateSnapshotPaths(paths []string, prefix string, worktrees []string) error {
	for _, path := range paths {
		if !filepath.IsLocal(path) || path == "." || selectionOverlapsRuntime(filepath.ToSlash(path), prefix) {
			return fmt.Errorf("invalid selected path")
		}
		for _, worktree := range worktrees {
			if selectionOverlapsRuntime(filepath.ToSlash(path), worktree) {
				return fmt.Errorf("invalid selected path")
			}
		}
	}
	return nil
}

func validateSnapshotInventory(root string, source *bugSourceSnapshot, run bugGitRunner) error {
	inventory, err := bugSourceInventory(root, normalizedRuntimeProject(source.RuntimeProject), run)
	if err != nil {
		return err
	}
	if inventory != source.SourceInventorySHA256 {
		return fmt.Errorf("source change inventory changed")
	}
	args := append([]string{"--literal-pathspecs", "diff", "--no-ext-diff", "--cached", "--binary", source.SourceCommit, "--"}, source.SelectedPaths...)
	staged, err := run(args...)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(staged)
	if hex.EncodeToString(hash[:]) != source.SelectedIndexSHA256 {
		return fmt.Errorf("source index changed")
	}
	return nil
}
func reconstructSnapshotTree(scope bugCandidateScope, git bugGitWithEnv) (resultErr error) {
	temp, err := os.MkdirTemp("", "shark-review-index-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(temp); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove temporary review index: %w", err))
		}
	}()
	env := append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(temp, "index"))
	if _, err = git(env, "read-tree", scope.Source.SourceCommit); err != nil {
		return err
	}
	args := append([]string{"--literal-pathspecs", "add", "-A", "--"}, scope.Source.SelectedPaths...)
	if _, err = git(env, args...); err != nil {
		return err
	}
	actual, err := git(env, "write-tree")
	if err != nil || strings.TrimSpace(string(actual)) != scope.CandidateTree {
		return fmt.Errorf("source candidate changed")
	}
	return nil
}

type snapshotGitRunner func(string, ...string) ([]byte, error)

// validateRetainedSnapshot requires the reviewed snapshot to remain clean and available through QA.
func validateRetainedSnapshot(ctx context.Context, sourceRoot string, scope bugCandidateScope) error {
	run := func(root string, args ...string) ([]byte, error) {
		cmd := gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", root}, args...)...)
		return cmd.Output()
	}
	if err := sameBugProject(scope.Source.ProjectRoot, scope.ProjectRoot); err != nil {
		return fmt.Errorf("snapshot project metadata mismatch: %w", err)
	}
	if err := validateSnapshotRepository(sourceRoot, scope.ProjectRoot, run); err != nil {
		return err
	}
	if err := validateRetainedWorktree(scope, run); err != nil {
		return err
	}
	return validateSnapshotMarker(scope, run)
}
func validateRetainedWorktree(scope bugCandidateScope, run snapshotGitRunner) error {
	head, err := run(scope.ProjectRoot, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(string(head)) != scope.CandidateCommit {
		return fmt.Errorf("snapshot commit changed or unavailable")
	}
	tree, err := run(scope.ProjectRoot, "rev-parse", "HEAD^{tree}")
	if err != nil || strings.TrimSpace(string(tree)) != scope.CandidateTree {
		return fmt.Errorf("snapshot tree changed")
	}
	status, err := cleanReviewStatus(scope.RuntimeProject, func(args ...string) ([]byte, error) { return run(scope.ProjectRoot, args...) })
	if err != nil || len(status) != 0 {
		return fmt.Errorf("snapshot worktree changed")
	}
	return nil
}
func validateSnapshotRepository(source, snapshot string, run snapshotGitRunner) error {
	common := func(root string) (string, error) {
		path, err := run(root, "rev-parse", "--git-common-dir")
		if err != nil {
			return "", err
		}
		value := strings.TrimSpace(string(path))
		if !filepath.IsAbs(value) {
			value = filepath.Join(root, value)
		}
		return filepath.EvalSymlinks(value)
	}
	original, err := common(source)
	if err != nil {
		return err
	}
	retained, err := common(snapshot)
	if err != nil || original != retained {
		return fmt.Errorf("snapshot repository mismatch")
	}
	return nil
}
func validateSnapshotMarker(scope bugCandidateScope, run snapshotGitRunner) error {
	gitDir, err := run(scope.ProjectRoot, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	raw, err := ReviewReadArtifact(filepath.Join(strings.TrimSpace(string(gitDir)), "shark-review-source.json"), 2*1024*1024)
	if err != nil {
		return fmt.Errorf("snapshot provenance marker: %w", err)
	}
	var marker bugSourceSnapshot
	if err := json.Unmarshal(raw, &marker); err != nil || !reflect.DeepEqual(marker, *scope.Source) {
		return fmt.Errorf("snapshot provenance marker mismatch")
	}
	return nil
}

func bugSourceInventory(root, runtimeProject string, git func(...string) ([]byte, error)) (string, error) {
	h := sha256.New()
	field := func(data []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(data)))
		// hash.Hash.Write is documented never to return an error.
		_, _ = h.Write(n[:])
		_, _ = h.Write(data)
	}
	prefix, err := reviewRuntimePrefix(runtimeProject)
	if err != nil {
		return "", err
	}
	status, err := cleanReviewStatus(runtimeProject, git)
	if err != nil {
		return "", err
	}
	field(status)
	for _, args := range [][]string{{"diff", "--no-ext-diff", "--binary"}, {"diff", "--no-ext-diff", "--cached", "--binary"}} {
		out, err := git(args...)
		if err != nil {
			return "", err
		}
		field(out)
	}
	names, err := git("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	worktrees, err := reviewWorktreePrefixes(root, runtimeProject, git)
	if err != nil {
		return "", err
	}
	if err := hashUntrackedInventory(root, prefix, worktrees, names, field); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashUntrackedInventory(root, prefix string, worktrees []string, names []byte, field func([]byte)) error {
	confined, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	// Closing a read-only directory handle cannot affect inventory integrity.
	defer func() { _ = confined.Close() }()
	for _, name := range bytes.Split(names, []byte{0}) {
		if len(name) == 0 || reviewRuntimeUntracked(string(name), prefix, worktrees) {
			continue
		}
		field(name)
		kind, content, err := bugSourceInventoryEntry(confined, string(name))
		if err != nil {
			return err
		}
		field([]byte(kind))
		field(content)
	}
	return nil
}

func bugSourceInventoryEntry(root *os.Root, name string) (string, []byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return bugInventoryLink(root, name, info)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("unsupported untracked file type")
	}
	file, err := bugOpenVerifiedInventoryFile(root, name, info)
	if err != nil {
		return "", nil, err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)
	closeErr := file.Close()
	if copyErr != nil {
		return "", nil, copyErr
	}
	if closeErr != nil {
		return "", nil, closeErr
	}
	return "file", hash.Sum(nil), nil
}

func bugOpenVerifiedInventoryFile(root *os.Root, name string, original os.FileInfo) (*os.File, error) {
	file, err := root.OpenFile(name, os.O_RDONLY|bugInventoryOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	opened, statErr := file.Stat()
	if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(original, opened) {
		_ = file.Close() // Read-only close does not affect the rejected entry.
		return nil, fmt.Errorf("untracked file changed while opening")
	}
	current, err := root.Lstat(name)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(original, current) {
		_ = file.Close() // Read-only close does not affect the rejected entry.
		return nil, fmt.Errorf("untracked file changed while opening")
	}
	return file, nil
}

func bugInventoryLink(root *os.Root, name string, original os.FileInfo) (string, []byte, error) {
	target, err := root.Readlink(name)
	if err != nil {
		return "", nil, err
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(original, current) {
		return "", nil, fmt.Errorf("untracked link changed while reading")
	}
	return "link", []byte(target), nil
}
