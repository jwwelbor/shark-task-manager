package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const maxFileLines = 500
const maxChangedPathOutput = 512

type changedFile struct {
	path, oldOID, newOID string
}

func logicalLineCount(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func git(args ...string) ([]byte, error) {
	return gitWithEnvironment("", nil, args...)
}

func gitWithEnvironment(dir string, extraEnv []string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(extraEnv) > 0 {
		overrides := map[string]string{}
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

func candidateTree(baseline, candidate string) (string, error) {
	if candidate != "WORKTREE" {
		commit, err := resolveCommit(candidate, "candidate")
		if err != nil {
			return "", err
		}
		tree, err := git("rev-parse", "--verify", commit+"^{tree}")
		if err != nil {
			return "", fmt.Errorf("resolve candidate tree: %w", err)
		}
		return strings.TrimSpace(string(tree)), nil
	}
	rootBytes, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("resolve worktree root: %w", err)
	}
	return candidateTreeAt(baseline, strings.TrimSpace(string(rootBytes)))
}

func candidateTreeAt(baseline, root string) (string, error) {
	indexFile, err := os.CreateTemp("", "shark-file-length-index-*")
	if err != nil {
		return "", fmt.Errorf("create temporary candidate index: %w", err)
	}
	indexPath := indexFile.Name()
	if err := indexFile.Close(); err != nil {
		os.Remove(indexPath)
		return "", err
	}
	if err := os.Remove(indexPath); err != nil {
		return "", err
	}
	defer func() { os.Remove(indexPath); os.Remove(indexPath + ".lock") }()
	indexEnv := []string{"GIT_INDEX_FILE=" + indexPath}
	if _, err := gitWithEnvironment(root, indexEnv, "read-tree", baseline); err != nil {
		return "", fmt.Errorf("initialize temporary candidate index: %w", err)
	}
	if _, err := gitWithEnvironment(root, indexEnv, "add", "-A"); err != nil {
		return "", fmt.Errorf("stage worktree into temporary candidate index: %w", err)
	}
	tree, err := gitWithEnvironment(root, indexEnv, "write-tree")
	if err != nil {
		return "", fmt.Errorf("write temporary candidate tree: %w", err)
	}
	return strings.TrimSpace(string(tree)), nil
}

func resolveCommit(ref, label string) (string, error) {
	out, err := git("rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("invalid %s reference %q: %w", label, ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func parseRawDiff(raw []byte) ([]changedFile, error) {
	parts := bytes.Split(raw, []byte{0})
	if len(parts) > 0 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	files := make([]changedFile, 0, len(parts)/2)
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

func parseRawRecord(parts [][]byte, i int) (changedFile, int, error) {
	header := strings.Fields(string(parts[i]))
	if len(header) != 5 || !strings.HasPrefix(header[0], ":") || len(header[4]) == 0 {
		return changedFile{}, i, fmt.Errorf("malformed NUL-delimited git diff record")
	}
	newPath, next, err := parseRecordPath(parts, i+1, header[4][0])
	if err != nil {
		return changedFile{}, next, err
	}
	if !safeRepoPath(newPath) {
		return changedFile{}, next, fmt.Errorf("unsafe repository path %q", newPath)
	}
	return changedFile{path: newPath, oldOID: header[2], newOID: header[3]}, next, nil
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

func check(baseline, candidate string) error {
	_, err := runCheck(baseline, candidate)
	return err
}

type checkResult struct {
	Baseline, CandidateTree string
	ChangedFiles            int
	ChangedPaths            []string
}

func runCheck(baseline, candidate string) (checkResult, error) {
	base, err := resolveCommit(baseline, "baseline")
	if err != nil {
		return checkResult{}, err
	}
	tree, err := candidateTree(base, candidate)
	if err != nil {
		return checkResult{Baseline: base}, err
	}
	raw, err := git("diff", "--raw", "-z", "--full-index", "--abbrev=40", "-M", base, tree)
	if err != nil {
		return checkResult{Baseline: base, CandidateTree: tree}, fmt.Errorf("enumerate changed paths: %w", err)
	}
	files, err := parseRawDiff(raw)
	if err != nil {
		return checkResult{Baseline: base, CandidateTree: tree}, err
	}
	checkedFiles := 0
	changedPaths := make([]string, 0, len(files))
	for _, f := range files {
		if filepath.Ext(f.path) != ".go" {
			continue
		}
		checkedFiles++
		changedPaths = append(changedPaths, f.path)
		if err := checkFile(f, base, tree); err != nil {
			return checkResult{Baseline: base, CandidateTree: tree, ChangedFiles: checkedFiles, ChangedPaths: changedPaths}, err
		}
	}
	return checkResult{Baseline: base, CandidateTree: tree, ChangedFiles: checkedFiles, ChangedPaths: changedPaths}, nil
}

func checkFile(f changedFile, baseline, candidateTree string) error {
	if f.newOID == strings.Repeat("0", len(f.newOID)) {
		return nil
	}
	candidateBlob, err := git("cat-file", "blob", f.newOID)
	if err != nil {
		return fmt.Errorf("read candidate blob for %q: %w", f.path, err)
	}
	newCount := logicalLineCount(candidateBlob)
	oldCount := 0
	if f.oldOID != strings.Repeat("0", len(f.oldOID)) {
		baselineBlob, err := git("cat-file", "blob", f.oldOID)
		if err != nil {
			return fmt.Errorf("read baseline blob for %q: %w", f.path, err)
		}
		oldCount = logicalLineCount(baselineBlob)
	}
	if exceedsLimit(oldCount, newCount) {
		return fmt.Errorf("%s: baseline %d lines, candidate %d lines (limit %d; baseline=%s; candidate_tree=%s)", strconv.Quote(f.path), oldCount, newCount, maxFileLines, baseline, candidateTree)
	}
	return nil
}

func exceedsLimit(oldCount, newCount int) bool {
	return newCount > maxFileLines && (oldCount <= maxFileLines || newCount > oldCount)
}

func writeChangedPaths(output io.Writer, paths []string) {
	used := 0
	for _, path := range paths {
		line := "changed_path_hex=" + hex.EncodeToString([]byte(path)) + "\n"
		if used+len(line) > maxChangedPathOutput {
			fmt.Fprintln(output, "changed_paths_truncated=true")
			return
		}
		_, _ = io.WriteString(output, line)
		used += len(line)
	}
}

func main() {
	baseline := os.Getenv("BASELINE")
	if baseline == "" {
		fmt.Fprintln(os.Stderr, "usage: make check-file-length BASELINE=<commit>")
		os.Exit(2)
	}
	candidate := os.Getenv("CANDIDATE")
	if candidate == "" {
		candidate = "WORKTREE"
	}
	result, err := runCheck(baseline, candidate)
	if err != nil {
		baseID := result.Baseline
		if baseID == "" {
			baseID = "unresolved"
		}
		treeID := result.CandidateTree
		if treeID == "" {
			treeID = "unavailable"
		}
		fmt.Fprintf(os.Stderr, "check-file-length failed baseline=%s candidate_tree=%s changed_files=%d\n", baseID, treeID, result.ChangedFiles)
		writeChangedPaths(os.Stderr, result.ChangedPaths)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("check-file-length passed baseline=%s candidate_tree=%s changed_files=%d\n", result.Baseline, result.CandidateTree, result.ChangedFiles)
	writeChangedPaths(os.Stdout, result.ChangedPaths)
}
