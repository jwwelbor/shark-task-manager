package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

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
