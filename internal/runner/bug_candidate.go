package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

type bugCandidateScope struct {
	EntityKey        string             `json:"-"`
	ProjectRoot      string             `json:"project_root"`
	RuntimeProject   string             `json:"runtime_project"`
	BaseCommit       string             `json:"base_commit"`
	CandidateCommit  string             `json:"candidate_commit"`
	CandidateTree    string             `json:"candidate_tree"`
	DiffSHA256       string             `json:"diff_sha256"`
	RepairPlanSHA256 string             `json:"repair_plan_sha256"`
	ChangedFiles     reviewGitPaths     `json:"changed_files"`
	ChangedFileCount int                `json:"changed_file_count"`
	SuccessorDelta   json.RawMessage    `json:"successor_delta,omitempty"`
	Source           *bugSourceSnapshot `json:"source_snapshot"`
}

type bugSuccessorDelta struct {
	PredecessorCommit      string                        `json:"predecessor_commit"`
	PredecessorTree        string                        `json:"predecessor_tree"`
	ChangedFiles           reviewGitPaths                `json:"changed_files"`
	DiffSHA256             string                        `json:"diff_sha256"`
	AdditionalPredecessors []bugAdditionalSuccessorDelta `json:"additional_predecessors,omitempty"`
}

type bugAdditionalSuccessorDelta struct {
	PredecessorCommit string         `json:"predecessor_commit"`
	PredecessorTree   string         `json:"predecessor_tree"`
	ChangedFiles      reviewGitPaths `json:"changed_files"`
	DiffSHA256        string         `json:"diff_sha256"`
}

type bugSourceSnapshot struct {
	ProjectRoot           string         `json:"project_root"`
	SourceRoot            string         `json:"source_root"`
	RuntimeProject        string         `json:"runtime_project"`
	SourceCommit          string         `json:"source_commit"`
	CandidateCommit       string         `json:"candidate_commit"`
	CandidateTree         string         `json:"candidate_tree"`
	SelectedPaths         reviewGitPaths `json:"selected_paths"`
	SelectedIndexSHA256   string         `json:"selected_index_sha256"`
	SourceInventorySHA256 string         `json:"source_inventory_sha256"`
}

func (s *bugSourceSnapshot) UnmarshalJSON(data []byte) error {
	type snapshotFields bugSourceSnapshot
	var value snapshotFields
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*s = bugSourceSnapshot(value)
	return nil
}

// verifyBugCandidate checks the reviewed tree against the current source, including
// selected uncommitted files when the review used an isolated snapshot.
func verifyBugCandidate(ctx context.Context, root string, data []byte) error {
	return verifyBugCandidateScope(ctx, root, data, false)
}

func verifyRetainedBugCandidate(ctx context.Context, root string, data []byte) error {
	return verifyBugCandidateScope(ctx, root, data, true)
}

func verifyBugCandidateScope(ctx context.Context, root string, data []byte, allowLegacyRenames bool) error {
	gitProject, relativeProject, err := candidateRepository(ctx, root)
	if err != nil {
		return err
	}
	root = gitProject
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil {
		return fmt.Errorf("decode review scope: %w", err)
	}
	if scope.RuntimeProject == "" { // Legacy captures used the repository root.
		scope.RuntimeProject = "."
	}
	if scope.RuntimeProject != filepath.ToSlash(relativeProject) {
		return fmt.Errorf("review Shark project location mismatch")
	}
	git := func(env []string, args ...string) ([]byte, error) {
		cmd := gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", root}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], err)
		}
		return out, nil
	}
	run := func(args ...string) ([]byte, error) { return git(nil, args...) }
	if err := validateBugCandidateManifest(scope, run); err != nil {
		return err
	}
	if scope.SuccessorDelta != nil {
		if err := validateSuccessorDeltaMode(ctx, root, scope, allowLegacyRenames, run); err != nil {
			return fmt.Errorf("invalid successor delta: %w", err)
		}
	}
	if scope.Source == nil {
		return validateCleanBugCandidate(root, scope, run)
	}
	return validateBugSnapshot(ctx, root, scope, git, run)
}

// The comparison is evidence about Git objects only. It does not identify a
// parent receipt or establish eligibility to credit any previous inspection.
func validateSuccessorDelta(ctx context.Context, root string, scope bugCandidateScope, run bugGitRunner) error {
	return validateSuccessorDeltaMode(ctx, root, scope, false, run)
}

func validateSuccessorDeltaMode(ctx context.Context, root string, scope bugCandidateScope, allowLegacyRenames bool, run bugGitRunner) error {
	var delta bugSuccessorDelta
	if err := decodeStrict(scope.SuccessorDelta, &delta); err != nil {
		return fmt.Errorf("decode predecessor comparison: %w", err)
	}
	if err := validateOneSuccessorDelta(ctx, root, scope, delta.PredecessorCommit, delta.PredecessorTree, delta.ChangedFiles, delta.DiffSHA256, allowLegacyRenames, run); err != nil {
		return err
	}
	for _, extra := range delta.AdditionalPredecessors {
		if err := validateOneSuccessorDelta(ctx, root, scope, extra.PredecessorCommit, extra.PredecessorTree, extra.ChangedFiles, extra.DiffSHA256, allowLegacyRenames, run); err != nil {
			return err
		}
	}
	return nil
}

func validateOneSuccessorDelta(ctx context.Context, root string, scope bugCandidateScope, prior, priorTree string, files reviewGitPaths, diffDigest string, allowLegacyRenames bool, run bugGitRunner) error {
	if !validGitHash(prior) {
		return fmt.Errorf("invalid predecessor commit")
	}
	objectType, err := run("cat-file", "-t", prior)
	if err != nil {
		return err
	}
	if string(bytes.TrimSpace(objectType)) != "commit" {
		return fmt.Errorf("predecessor object is not a commit")
	}
	if err := validateBugGitIdentity(bugCandidateScope{
		BaseCommit: scope.BaseCommit, CandidateCommit: prior, CandidateTree: priorTree,
	}, run); err != nil {
		return err
	}
	if err := validateOrdinaryPredecessorAncestry(scope, prior, run); err != nil {
		return err
	}
	hash := sha256.New()
	cmd := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", root, "diff", "--no-ext-diff", "--binary", prior, scope.CandidateCommit)
	cmd.Stdout = hash
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("read predecessor comparison: %w", err)
	}
	if hex.EncodeToString(hash.Sum(nil)) != diffDigest {
		return fmt.Errorf("predecessor diff digest mismatch")
	}
	if files == nil {
		return fmt.Errorf("missing predecessor comparison paths")
	}
	return matchBugSuccessorChangedFiles(prior, scope.CandidateCommit, files, allowLegacyRenames, run)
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

type bugGitRunner func(...string) ([]byte, error)
type bugGitWithEnv func([]string, ...string) ([]byte, error)

func validateBugCandidateManifest(scope bugCandidateScope, run bugGitRunner) error {
	if err := validateBugGitIdentity(scope, run); err != nil {
		return err
	}
	return validateBugDiffManifest(scope, run)
}
func validateBugGitIdentity(scope bugCandidateScope, run bugGitRunner) error {
	if !validGitHash(scope.BaseCommit) || !validGitHash(scope.CandidateCommit) || !validGitHash(scope.CandidateTree) {
		return fmt.Errorf("invalid candidate identity")
	}
	if _, err := run("cat-file", "-e", scope.CandidateCommit+"^{commit}"); err != nil {
		return fmt.Errorf("candidate commit is invalid: %w", err)
	}
	if _, err := run("merge-base", "--is-ancestor", scope.BaseCommit, scope.CandidateCommit); err != nil {
		return fmt.Errorf("review baseline is not a candidate ancestor: %w", err)
	}
	tree, err := run("rev-parse", scope.CandidateCommit+"^{tree}")
	if err != nil || strings.TrimSpace(string(tree)) != scope.CandidateTree {
		return fmt.Errorf("candidate tree mismatch")
	}
	return nil
}
func validGitHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
func validateBugDiffManifest(scope bugCandidateScope, run bugGitRunner) error {
	diff, err := run("diff", "--no-ext-diff", "--binary", scope.BaseCommit, scope.CandidateCommit)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(diff)
	if hex.EncodeToString(hash[:]) != scope.DiffSHA256 || len(diff) == 0 {
		return fmt.Errorf("candidate diff mismatch")
	}
	if err := matchBugChangedFiles(scope.BaseCommit, scope.CandidateCommit, scope.ChangedFiles, run); err != nil {
		return err
	}
	if len(scope.ChangedFiles) != scope.ChangedFileCount {
		return fmt.Errorf("candidate manifest mismatch: Git has %d paths, scope declares %d", len(scope.ChangedFiles), scope.ChangedFileCount)
	}
	return nil
}

func matchBugSuccessorChangedFiles(start, end string, expected []string, allowLegacyRenames bool, run bugGitRunner) error {
	err := matchBugChangedFilesWithFlags([]string{"diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", start, end}, expected, run)
	if err == nil || !allowLegacyRenames {
		return err
	}
	return matchBugChangedFiles(start, end, expected, run)
}

func matchBugChangedFiles(start, end string, expected []string, run bugGitRunner) error {
	return matchBugChangedFilesWithFlags([]string{"diff", "--name-only", "-z", start, end}, expected, run)
}

func matchBugChangedFilesWithFlags(args []string, expected []string, run bugGitRunner) error {
	names, err := run(args...)
	if err != nil {
		return err
	}
	var paths []string
	for _, name := range bytes.Split(names, []byte{0}) {
		if len(name) > 0 {
			paths = append(paths, string(name))
		}
	}
	for i, want := range paths {
		if i >= len(expected) {
			return fmt.Errorf("candidate manifest mismatch: missing %s", quoteReviewGitPath(want))
		}
		if got := expected[i]; want != got {
			return fmt.Errorf("candidate manifest mismatch at index %d: Git has %s, scope has %s", i, quoteReviewGitPath(want), quoteReviewGitPath(got))
		}
	}
	if len(expected) > len(paths) {
		return fmt.Errorf("candidate manifest mismatch: unexpected %s", quoteReviewGitPath(expected[len(paths)]))
	}
	return nil
}
func validateCleanBugCandidate(root string, scope bugCandidateScope, run bugGitRunner) error {
	if err := requireNoSnapshotMarker(root, scope.CandidateCommit, run); err != nil {
		return err
	}
	if err := sameBugProject(root, scope.ProjectRoot); err != nil {
		return err
	}
	return validateCleanBugHead(scope, run)
}
func requireNoSnapshotMarker(root, commit string, run bugGitRunner) error {
	marker, err := run("rev-parse", "--git-path", "shark-review-source.json")
	if err != nil {
		return err
	}
	path := strings.TrimSpace(string(marker))
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("snapshot source metadata missing")
	} else if !os.IsNotExist(err) {
		return err
	}
	subject, err := run("log", "-1", "--format=%s", commit)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(subject)) == "Shark isolated review snapshot v1" {
		return fmt.Errorf("snapshot source metadata missing")
	}
	return nil
}
func sameBugProject(a, b string) error {
	first, err := filepath.EvalSymlinks(a)
	if err != nil {
		return err
	}
	second, err := filepath.EvalSymlinks(b)
	if err != nil || first != second {
		return fmt.Errorf("review project mismatch")
	}
	return nil
}
func normalizedRuntimeProject(project string) string {
	if project == "" {
		return "."
	}
	return project
}

func cleanReviewStatus(runtimeProject string, run bugGitRunner) ([]byte, error) {
	flags, err := run("ls-files", "-v", "-z")
	if err != nil {
		return nil, err
	}
	if err := rejectHiddenIndexFlags(flags); err != nil {
		return nil, err
	}
	prefix, err := reviewRuntimePrefix(runtimeProject)
	if err != nil {
		return nil, err
	}
	data, err := run("status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	top, err := run("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	worktrees, err := reviewWorktreePrefixes(strings.TrimSpace(string(top)), normalizedRuntimeProject(runtimeProject), run)
	if err != nil {
		return nil, err
	}
	return filterReviewStatus(data, prefix, worktrees...)
}

func validateCleanBugHead(scope bugCandidateScope, run bugGitRunner) error {
	head, err := run("rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(string(head)) != scope.CandidateCommit {
		return fmt.Errorf("candidate commit is stale")
	}
	status, err := cleanReviewStatus(scope.RuntimeProject, run)
	if err != nil || len(status) != 0 {
		return fmt.Errorf("candidate worktree changed")
	}
	return nil
}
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
	if err = stageSelectedPaths(env, scope.Source.SelectedPaths, git); err != nil {
		return err
	}
	actual, err := git(env, "write-tree")
	if err != nil || strings.TrimSpace(string(actual)) != scope.CandidateTree {
		return fmt.Errorf("source candidate changed")
	}
	return nil
}

func validateOrdinaryPredecessorAncestry(scope bugCandidateScope, prior string, run bugGitRunner) error {
	if scope.Source == nil {
		if _, err := run("merge-base", "--is-ancestor", prior, scope.CandidateCommit); err != nil {
			if isSnapshotPredecessorAncestor(prior, scope.CandidateCommit, run) {
				return nil
			}
			return fmt.Errorf("predecessor is not a candidate ancestor: %w", err)
		}
	}
	return nil
}
