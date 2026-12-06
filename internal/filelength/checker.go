// Package filelength checks changed Go blobs against the repository's file limit.
// It is shared by the developer command and the trusted parent admission path.
package filelength

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const MaxFileLines = 500
const maxChangedPathOutput = 512
const maxViolationPathHexBytes = 256

var fullObjectID = regexp.MustCompile(`(?i)^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

type ChangedFile struct {
	Path, OldOID, NewOID string
}

// LimitExceededError carries the verified counts and path for a changed Go
// blob that exceeds the baseline-relative file limit.
type LimitExceededError struct {
	Path                          string
	BaselineLines, CandidateLines int
	Limit                         int
	Baseline, CandidateTree       string
}

func (e *LimitExceededError) Error() string {
	return fmt.Sprintf("%s: baseline %d lines, candidate %d lines (limit %d; baseline=%s; candidate_tree=%s)", strconv.Quote(e.Path), e.BaselineLines, e.CandidateLines, e.Limit, e.Baseline, e.CandidateTree)
}

type Result struct {
	Baseline, CandidateTree string
	ChangedFiles            int
	ChangedPaths            []string
	InventoryComplete       bool
}

func LogicalLineCount(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func ExceedsLimit(oldCount, newCount int) bool {
	return newCount > MaxFileLines && (oldCount <= MaxFileLines || newCount > oldCount)
}

// CheckWorktree checks the staged, unstaged, and untracked state under root.
// Git object IDs, rather than candidate-controlled build scripts, supply both
// the baseline and candidate blobs.
func CheckWorktree(ctx context.Context, root, baseline string) (Result, error) {
	return Run(ctx, root, baseline, "WORKTREE")
}

// Run checks a commit/tree candidate, or the complete worktree when candidate
// is WORKTREE. baseline must be a full commit object ID.
func Run(ctx context.Context, root, baseline, candidate string) (Result, error) {
	result := Result{CandidateTree: "unavailable"}
	if err := validateInput(root, baseline); err != nil {
		return result, err
	}
	base, err := resolveCommit(ctx, root, baseline, "baseline")
	if err != nil {
		return result, err
	}
	result.Baseline = base
	if err := validateAncestry(ctx, root, base, candidate); err != nil {
		return result, err
	}
	tree, err := candidateTree(ctx, root, base, candidate)
	if err != nil {
		return result, err
	}
	result.CandidateTree = tree
	files, err := changedFiles(ctx, root, base, tree)
	if err != nil {
		return result, err
	}
	result.InventoryComplete = true
	result.ChangedPaths = changedGoPaths(files)
	result.ChangedFiles = len(result.ChangedPaths)
	for _, file := range files {
		if filepath.Ext(file.Path) != ".go" {
			continue
		}
		if err := checkFile(ctx, root, file, base, tree); err != nil {
			return result, err
		}
	}
	return result, nil
}

func changedGoPaths(files []ChangedFile) []string {
	var paths []string
	for _, file := range files {
		if filepath.Ext(file.Path) == ".go" {
			paths = append(paths, file.Path)
		}
	}
	return paths
}

func validateInput(root, baseline string) error {
	if strings.TrimSpace(root) == "" || !fullObjectID.MatchString(baseline) {
		return fmt.Errorf("invalid baseline reference: expected a full commit object ID and repository root")
	}
	return nil
}

func validateAncestry(ctx context.Context, root, baseline, candidate string) error {
	ref := candidate
	if ref == "WORKTREE" {
		ref = "HEAD"
	}
	resolved, err := resolveCommit(ctx, root, ref, "candidate")
	if candidate == "WORKTREE" {
		out, headErr := git(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
		if headErr != nil {
			return fmt.Errorf("invalid candidate reference: %w", headErr)
		}
		resolved = strings.TrimSpace(string(out))
		err = nil
	}
	if err != nil {
		return err
	}
	if _, err := git(ctx, root, "merge-base", "--is-ancestor", baseline, resolved); err != nil {
		return fmt.Errorf("invalid baseline reference: baseline is not an ancestor of candidate: %w", err)
	}
	return nil
}

func changedFiles(ctx context.Context, root, baseline, tree string) ([]ChangedFile, error) {
	raw, err := git(ctx, root, "diff", "--raw", "-z", "--full-index", "--abbrev=40", "-M1%", baseline, tree)
	if err != nil {
		return nil, fmt.Errorf("enumerate changed paths: %w", err)
	}
	files, err := ParseRawDiff(raw)
	if err != nil {
		return nil, err
	}
	// Git's -M1% output is the only rename evidence. Residual additions stay new
	// files so unrelated content cannot inherit a deleted file's legacy limit.
	return files, nil
}

func candidateTree(ctx context.Context, root, baseline, candidate string) (string, error) {
	if candidate != "WORKTREE" {
		commit, err := resolveCommit(ctx, root, candidate, "candidate")
		if err != nil {
			return "", err
		}
		tree, err := git(ctx, root, "rev-parse", "--verify", commit+"^{tree}")
		if err != nil {
			return "", fmt.Errorf("resolve candidate tree: %w", err)
		}
		return strings.TrimSpace(string(tree)), nil
	}
	return CandidateTreeAt(ctx, root, baseline)
}

func CandidateTreeAt(ctx context.Context, root, baseline string) (tree string, retErr error) {
	indexFile, err := os.CreateTemp("", "shark-file-length-index-*")
	if err != nil {
		return "", fmt.Errorf("create temporary candidate index: %w", err)
	}
	indexPath := indexFile.Name()
	if err := prepareIndexFile(indexFile, indexPath); err != nil {
		return "", err
	}
	defer func() {
		for _, path := range []string{indexPath, indexPath + ".lock"} {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				retErr = errors.Join(retErr, fmt.Errorf("remove temporary candidate index artifact: %w", err))
			}
		}
	}()
	treeBytes, err := writeWorktreeTree(ctx, root, indexPath, baseline)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(treeBytes)), nil
}

func prepareIndexFile(file *os.File, path string) error {
	if err := file.Close(); err != nil {
		removeErr := os.Remove(path)
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return errors.Join(err, fmt.Errorf("remove temporary candidate index: %w", removeErr))
		}
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("prepare temporary candidate index: %w", err)
	}
	return nil
}

func writeWorktreeTree(ctx context.Context, root, indexPath, baseline string) ([]byte, error) {
	indexEnv := []string{"GIT_INDEX_FILE=" + indexPath}
	if _, err := gitEnv(ctx, root, indexEnv, "read-tree", baseline); err != nil {
		return nil, fmt.Errorf("initialize temporary candidate index: %w", err)
	}
	if _, err := gitEnv(ctx, root, indexEnv, "add", "-A", "--", "."); err != nil {
		return nil, fmt.Errorf("stage worktree into temporary candidate index: %w", err)
	}
	treeBytes, err := gitEnv(ctx, root, indexEnv, "write-tree")
	if err != nil {
		return nil, fmt.Errorf("write temporary candidate tree: %w", err)
	}
	return treeBytes, nil
}

func resolveCommit(ctx context.Context, root, ref, label string) (string, error) {
	normalizedRef := strings.ToLower(ref)
	out, err := git(ctx, root, "rev-parse", "--verify", normalizedRef+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("invalid %s reference: %w", label, err)
	}
	resolved := strings.TrimSpace(string(out))
	if !fullObjectID.MatchString(resolved) || !strings.EqualFold(ref, resolved) {
		return "", fmt.Errorf("invalid %s reference: expected a full commit object ID", label)
	}
	return resolved, nil
}

func ParseRawDiff(raw []byte) ([]ChangedFile, error) {
	parts := bytes.Split(raw, []byte{0})
	if len(parts) > 0 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	files := make([]ChangedFile, 0, len(parts)/2)
	for i := 0; i < len(parts); {
		file, next, err := parseRawRecord(parts, i)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
		i = next
	}
	return files, nil
}

func parseRawRecord(parts [][]byte, i int) (ChangedFile, int, error) {
	header := strings.Fields(string(parts[i]))
	if len(header) != 5 || !strings.HasPrefix(header[0], ":") || len(header[4]) == 0 {
		return ChangedFile{}, i, fmt.Errorf("malformed NUL-delimited git diff record")
	}
	status := header[4][0]
	newPath, next, err := parseRecordPath(parts, i+1, status)
	if err != nil {
		return ChangedFile{}, next, err
	}
	if !safeRepoPath(newPath) {
		return ChangedFile{}, next, fmt.Errorf("unsafe repository path %q", newPath)
	}
	if status == 'C' { // Copies are new candidate files, not inherited legacy files.
		return ChangedFile{Path: newPath, OldOID: strings.Repeat("0", len(header[2])), NewOID: header[3]}, next, nil
	}
	return ChangedFile{Path: newPath, OldOID: header[2], NewOID: header[3]}, next, nil
}

func parseRecordPath(parts [][]byte, i int, status byte) (string, int, error) {
	if i >= len(parts) {
		return "", i, fmt.Errorf("missing path in git diff record")
	}
	path := string(parts[i])
	i++
	if status != 'R' && status != 'C' {
		return path, i, nil
	}
	if i >= len(parts) {
		return "", i, fmt.Errorf("incomplete rename/copy record")
	}
	path = string(parts[i])
	return path, i + 1, nil
}

func safeRepoPath(path string) bool {
	clean := filepath.Clean(path)
	return path != "" && !filepath.IsAbs(path) && clean != ".." && !strings.HasPrefix(clean, ".."+string(filepath.Separator))
}

func checkFile(ctx context.Context, root string, f ChangedFile, baseline, candidateTree string) error {
	if f.NewOID == strings.Repeat("0", len(f.NewOID)) {
		return nil
	}
	candidateBlob, err := git(ctx, root, "cat-file", "blob", f.NewOID)
	if err != nil {
		return fmt.Errorf("read candidate blob for %q: %w", f.Path, err)
	}
	newCount := LogicalLineCount(candidateBlob)
	oldCount := 0
	if f.OldOID != strings.Repeat("0", len(f.OldOID)) {
		baselineBlob, err := git(ctx, root, "cat-file", "blob", f.OldOID)
		if err != nil {
			return fmt.Errorf("read baseline blob for %q: %w", f.Path, err)
		}
		oldCount = LogicalLineCount(baselineBlob)
	}
	if ExceedsLimit(oldCount, newCount) {
		return &LimitExceededError{Path: f.Path, BaselineLines: oldCount, CandidateLines: newCount, Limit: MaxFileLines, Baseline: baseline, CandidateTree: candidateTree}
	}
	return nil
}

func WriteChangedPaths(output io.Writer, paths []string) {
	encoded, truncated := EncodedChangedPaths(paths)
	for _, path := range encoded {
		_, _ = fmt.Fprintf(output, "changed_path_hex=%s\n", path)
	}
	if truncated {
		fmt.Fprintln(output, "changed_paths_truncated=true")
	}
}

// EncodedChangedPaths returns path records bounded to the same output budget
// as WriteChangedPaths. Paths remain byte-exact and cannot inject summary text.
func EncodedChangedPaths(paths []string) ([]string, bool) {
	capacity := len(paths)
	if capacity > maxChangedPathOutput/len("changed_path_hex=\n") {
		capacity = maxChangedPathOutput / len("changed_path_hex=\n")
	}
	encoded := make([]string, 0, capacity)
	used := 0
	for _, path := range paths {
		record := hex.EncodeToString([]byte(path))
		lineBytes := len("changed_path_hex=\n") + len(record)
		if used+lineBytes > maxChangedPathOutput {
			return encoded, true
		}
		encoded = append(encoded, record)
		used += lineBytes
	}
	return encoded, false
}

// EncodedViolationPath keeps one path identity within a small fixed budget.
// The boolean is true when the path was omitted because it exceeded the bound.
func EncodedViolationPath(path string) (string, bool) {
	encoded := hex.EncodeToString([]byte(path))
	if len(encoded) > maxViolationPathHexBytes {
		return "", true
	}
	return encoded, false
}

func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	return gitEnv(ctx, root, nil, args...)
}

func gitEnv(ctx context.Context, root string, extraEnv []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	if len(extraEnv) > 0 {
		overrides := make(map[string]string, len(extraEnv))
		for _, entry := range extraEnv {
			key, value, ok := strings.Cut(entry, "=")
			if ok {
				overrides[key] = value
			}
		}
		for _, entry := range os.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			if _, replaced := overrides[key]; !replaced {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		for key, value := range overrides {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	} else {
		cmd.Env = os.Environ()
	}
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, err
	}
	return out, nil
}
