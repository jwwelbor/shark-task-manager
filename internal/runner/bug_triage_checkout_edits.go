package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// measureCheckoutEdits counts changed or untracked source entries relative to
// the frozen candidate commit, ignoring Shark runtime artifacts.
func measureCheckoutEdits(ctx context.Context, workingDir string, refs []workercontrol.EvidenceRef) (int, error) {
	data, err := readDigestBoundEvidence(workingDir, refs, "bug_review_scope")
	if err != nil {
		return 0, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil {
		return 0, err
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", workingDir}, args...)...).Output()
	}
	if err := validateCleanBugHeadCommit(scope, run); err != nil {
		return 0, err
	}
	status, err := cleanReviewStatus(normalizedRuntimeProject(scope.RuntimeProject), run)
	if err != nil {
		return 0, err
	}
	return len(bytes.FieldsFunc(status, func(r rune) bool { return r == 0 })), nil
}

// measureEditAttempts counts source entries in the checkout whose modification
// time falls inside the dispatch window, including edits that were restored to
// their original bytes. Shark runtime artifacts are ignored. A negative result
// means the window start is unknown and nothing was measured.
func measureEditAttempts(ctx context.Context, workingDir string, refs []workercontrol.EvidenceRef, started time.Time) (int, error) {
	if started.IsZero() {
		return -1, nil
	}
	data, err := readDigestBoundEvidence(workingDir, refs, "bug_review_scope")
	if err != nil {
		return 0, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil {
		return 0, err
	}
	runtimeDir := normalizedRuntimeProject(scope.RuntimeProject)
	skip := []string{".git/", filepath.ToSlash(filepath.Join(runtimeDir, ".shark")) + "/"}
	count := 0
	for _, flags := range [][]string{{"ls-files", "-z"}, {"ls-files", "-z", "--others", "--exclude-standard"}} {
		out, err := gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", workingDir}, flags...)...).Output()
		if err != nil {
			return 0, err
		}
		modified, err := countModifiedSince(workingDir, bytes.Split(out, []byte{0}), skip, started)
		if err != nil {
			return 0, err
		}
		count += modified
	}
	return count, nil
}

func countModifiedSince(workingDir string, names [][]byte, skip []string, started time.Time) (int, error) {
	count := 0
	for _, name := range names {
		path := string(name)
		if path == "" || hasAnyPrefix(path, skip) {
			continue
		}
		info, err := os.Lstat(filepath.Join(workingDir, path))
		if os.IsNotExist(err) {
			// A deleted tracked file is an attempted edit made inside the window.
			count++
			continue
		}
		if err != nil {
			return 0, err
		}
		if info.ModTime().After(started) {
			count++
		}
	}
	return count, nil
}

func hasAnyPrefix(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func validateCleanBugHeadCommit(scope bugCandidateScope, run bugGitRunner) error {
	head, err := run("rev-parse", "HEAD")
	if err != nil || string(bytes.TrimSpace(head)) != scope.CandidateCommit {
		return fmt.Errorf("checkout moved off the frozen candidate commit")
	}
	return nil
}
