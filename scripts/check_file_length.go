package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
)

type changedFile = filelength.ChangedFile

func logicalLineCount(data []byte) int         { return filelength.LogicalLineCount(data) }
func exceedsLimit(oldCount, newCount int) bool { return filelength.ExceedsLimit(oldCount, newCount) }
func writeChangedPaths(output interface{ Write([]byte) (int, error) }, paths []string) {
	filelength.WriteChangedPaths(output, paths)
}
func parseRawDiff(raw []byte) ([]changedFile, error) { return filelength.ParseRawDiff(raw) }

func repositoryRoot() (string, error) {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve repository root: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func main() {
	baseline := os.Getenv("BASELINE")
	if baseline == "" {
		fmt.Fprintln(os.Stderr, "usage: make check-file-length BASELINE=<full commit>")
		os.Exit(2)
	}
	candidate := os.Getenv("CANDIDATE")
	if candidate == "" {
		candidate = "WORKTREE"
	}
	root, err := repositoryRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	result, err := filelength.Run(context.Background(), root, baseline, candidate)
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
		filelength.WriteChangedPaths(os.Stderr, result.ChangedPaths)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("check-file-length passed baseline=%s candidate_tree=%s changed_files=%d\n", result.Baseline, result.CandidateTree, result.ChangedFiles)
	filelength.WriteChangedPaths(os.Stdout, result.ChangedPaths)
}
