package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

type snapshotGitRunner func(string, ...string) ([]byte, error)

// BugWorktreeProjectRoot maps the parent Shark project into its linked worktree.
// Workers and evidence admission must use the same project-relative paths.
func BugWorktreeProjectRoot(ctx context.Context, parentProject, worktree string) (string, error) {
	root, err := resolveBugEvidenceRoot(ctx, parentProject, worktree)
	if err != nil {
		return "", err
	}
	if root == "" {
		return canonicalBugProject(parentProject)
	}
	return root, nil
}

// ValidateBugWorkingDir checks the worker's actual cwd before dispatch. Bug
// evidence pointers are project-relative, so a different cwd would otherwise
// cause workers and the parent to interpret the same pointer differently.
func ValidateBugWorkingDir(ctx context.Context, parentProject, workingDir string) error {
	if workingDir == "" {
		var err error
		workingDir, err = os.Getwd()
		if err != nil {
			return fmt.Errorf("resolve inherited bug working directory: %w", err)
		}
	}
	project, err := BugWorktreeProjectRoot(ctx, parentProject, workingDir)
	if err != nil {
		return fmt.Errorf("bug workdir %q cannot be bound to project %q: %w", workingDir, parentProject, err)
	}
	actual, err := canonicalBugProject(workingDir)
	if err != nil {
		return fmt.Errorf("resolve bug workdir %q: %w", workingDir, err)
	}
	if actual != project {
		return fmt.Errorf("bug workdir %q must be the corresponding Shark project root %q so evidence paths agree", actual, project)
	}
	return nil
}

func resolveBugEvidenceRoot(ctx context.Context, parentProject, workingDir string) (string, error) {
	parentRepo, relative, err := candidateRepository(ctx, parentProject)
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(relative) {
		return "", fmt.Errorf("Shark project is outside its repository")
	}
	workerRepo, _, err := candidateRepository(ctx, workingDir)
	if err != nil {
		return "", err
	}
	run := func(root string, args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", root}, args...)...).Output()
	}
	if err := validateSnapshotRepository(parentRepo, workerRepo, run); err != nil {
		return "", err
	}
	workerProject, err := filepath.EvalSymlinks(filepath.Join(workerRepo, relative))
	if err != nil {
		return "", fmt.Errorf("resolve worker project: %w", err)
	}
	actualRelative, err := filepath.Rel(workerRepo, workerProject)
	if err != nil || actualRelative != relative {
		return "", fmt.Errorf("worker project does not match repository location")
	}
	parentProject, err = canonicalBugProject(parentProject)
	if err != nil {
		return "", err
	}
	if workerProject == parentProject {
		return "", nil
	}
	return workerProject, nil
}

func canonicalBugProject(project string) (string, error) {
	absolute, err := filepath.Abs(project)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func candidateRepository(ctx context.Context, root string) (string, string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve repository path: %w", err)
	}
	gitRoot, err := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", root, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", "", fmt.Errorf("find candidate repository: %w", err)
	}
	gitProject, err := filepath.EvalSymlinks(strings.TrimSpace(string(gitRoot)))
	if err != nil {
		return "", "", fmt.Errorf("resolve candidate repository: %w", err)
	}
	sharkProject, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve Shark project: %w", err)
	}
	relativeProject, err := filepath.Rel(gitProject, sharkProject)
	if err != nil {
		return "", "", fmt.Errorf("find Shark project within repository: %w", err)
	}
	return gitProject, relativeProject, nil
}

// validateSnapshotRepository requires both checkouts to share one git common
// directory.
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
