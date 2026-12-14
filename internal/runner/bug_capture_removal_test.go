package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type removalCapture struct {
	root, skill string
	git         func(...string)
	input       parentCaptureRequest
}

// newRemovalCapture leaves docs/plan/plan.md in the review baseline and a.go in
// the committed candidate.
func newRemovalCapture(t *testing.T) removalCapture {
	t.Helper()
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	git := func(args ...string) {
		out, runErr := exec.Command("git", append([]string{"-C", scenario.root, "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		require.NoError(t, runErr, string(out))
	}
	input := parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, RunID: "removal", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256}
	return removalCapture{root: scenario.root, skill: skill, git: git, input: input}
}

func (c removalCapture) selectPaths(t *testing.T, paths string) removalCapture {
	t.Helper()
	c.input.PathsFile = filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(c.input.PathsFile, []byte(paths), 0600))
	return c
}

func (c removalCapture) write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(c.root, path)), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(c.root, path), []byte(content), 0600))
}

func (c removalCapture) commitRemoval(t *testing.T) {
	t.Helper()
	c.git("rm", "-q", "docs/plan/plan.md")
	c.git("commit", "-qm", "remove plan")
}

// untrackAndIgnore commits the removal of path while leaving it on disk, ignored.
func (c removalCapture) untrackAndIgnore(t *testing.T, path string) {
	t.Helper()
	c.git("rm", "-q", "--cached", path)
	c.write(t, ".gitignore", path+"\n")
	c.git("add", ".gitignore")
	c.git("commit", "-qm", "untrack and ignore")
}

// ignoreTracked commits an ignore rule that covers already tracked files.
func (c removalCapture) ignoreTracked(t *testing.T, pattern string) {
	t.Helper()
	c.write(t, ".gitignore", pattern+"\n")
	c.git("add", ".gitignore")
	c.git("commit", "-qm", "ignore tracked")
}

// capture runs the parent capture, then both source reconstructions: the Go one
// used at QA and the host preflight's.
func (c removalCapture) capture(t *testing.T) parentCaptureResult {
	t.Helper()
	result, err := prepareParentReviewCapture(context.Background(), c.input)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", c.root, "worktree", "remove", "--force", result.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(result.WorkingDir))
	})
	require.NoError(t, verifyBugCandidate(context.Background(), c.root, result.Scope))
	// Without the parent-capture variables the preflight fails on source drift
	// instead of only recording it.
	validate := exec.Command("python3", filepath.Join(c.skill, "scripts", "adaptive_review.py"), "validate-scope", "--project-root", result.WorkingDir, "--source-root", c.root, "--scope-file", filepath.Join(result.RunDir, "capture-scope.json"))
	validate.Env = cleanReviewSubprocessEnv()
	output, err := validate.CombinedOutput()
	require.NoError(t, err, string(output))
	return result
}

func TestTC007SelectionOfOnlyCommittedRemovalsLeavesUnrelatedDirtOut(t *testing.T) {
	for name, selected := range map[string]string{"file": `["docs/plan/plan.md"]`, "directory": `["docs"]`} {
		t.Run(name, func(t *testing.T) {
			c := newRemovalCapture(t)
			c.commitRemoval(t)
			c.write(t, "a.go", "package unrelated\n")
			result := c.selectPaths(t, selected).capture(t)
			require.NoFileExists(t, filepath.Join(result.WorkingDir, "docs/plan/plan.md"))
			frozen, err := os.ReadFile(filepath.Join(result.WorkingDir, "a.go"))
			require.NoError(t, err)
			require.Equal(t, "package sample\n", string(frozen))
		})
	}
}

func TestTC007SelectedRemovalStates(t *testing.T) {
	cases := map[string]struct {
		arrange      func(*testing.T, removalCapture)
		path, frozen string
	}{
		"uncommitted worktree removal": {path: "docs/plan/plan.md", arrange: func(t *testing.T, c removalCapture) {
			require.NoError(t, os.Remove(filepath.Join(c.root, "docs/plan/plan.md")))
		}},
		"staged removal": {path: "docs/plan/plan.md", arrange: func(_ *testing.T, c removalCapture) { c.git("rm", "-q", "docs/plan/plan.md") }},
		"committed removal that reappears": {path: "docs/plan/plan.md", frozen: "back\n", arrange: func(t *testing.T, c removalCapture) {
			c.commitRemoval(t)
			c.write(t, "docs/plan/plan.md", "back\n")
		}},
		"committed untrack of a file left ignored": {path: "docs/plan/plan.md", arrange: func(t *testing.T, c removalCapture) {
			c.untrackAndIgnore(t, "docs/plan/plan.md")
		}},
		"directory holding only an ignored file": {path: "docs", arrange: func(t *testing.T, c removalCapture) {
			c.untrackAndIgnore(t, "docs/plan/plan.md")
		}},
		"committed change under an ignored directory": {path: "docs/plan/plan.md", frozen: "new\n", arrange: func(t *testing.T, c removalCapture) {
			c.ignoreTracked(t, "docs/")
			c.write(t, "docs/plan/plan.md", "new\n")
			c.git("add", "-u")
			c.git("commit", "-qm", "change plan")
		}},
		"dirty change under an ignored directory": {path: "docs/plan", frozen: "dirty\n", arrange: func(t *testing.T, c removalCapture) {
			c.ignoreTracked(t, "docs/")
			c.write(t, "docs/plan/plan.md", "dirty\n")
		}},
		"worktree removal under an ignored directory": {path: "docs/plan/plan.md", arrange: func(t *testing.T, c removalCapture) {
			c.ignoreTracked(t, "docs/")
			require.NoError(t, os.Remove(filepath.Join(c.root, "docs/plan/plan.md")))
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := newRemovalCapture(t)
			tc.arrange(t, c)
			result := c.selectPaths(t, `["`+tc.path+`"]`).capture(t)
			frozen := filepath.Join(result.WorkingDir, "docs/plan/plan.md")
			if tc.frozen == "" {
				require.NoFileExists(t, frozen)
				return
			}
			data, err := os.ReadFile(frozen)
			require.NoError(t, err)
			require.Equal(t, tc.frozen, string(data))
		})
	}
}

func TestTC007CaptureRefusesUnknownAndImplicitDirtyRemovals(t *testing.T) {
	c := newRemovalCapture(t)
	unknown := c.selectPaths(t, `["a.go","never-existed.go"]`)
	_, err := prepareParentReviewCapture(context.Background(), unknown.input)
	require.ErrorContains(t, err, "neither in the worktree nor in HEAD history")
	ignored := newRemovalCapture(t)
	ignored.write(t, ".gitignore", "secret.go\n")
	ignored.git("add", ".gitignore")
	ignored.git("commit", "-qm", "ignore")
	ignored.write(t, "secret.go", "package secret\n")
	_, err = prepareParentReviewCapture(context.Background(), ignored.selectPaths(t, `["secret.go"]`).input)
	require.ErrorContains(t, err, "ignored files are not staged")
	implicit := newRemovalCapture(t)
	require.NoError(t, os.Remove(filepath.Join(implicit.root, "a.go")))
	_, err = prepareParentReviewCapture(context.Background(), implicit.input)
	require.ErrorContains(t, err, "explicit candidate paths required")
}

// QA accepts "./" from a script capture, so its replay must still stage it.
func TestTC007WholeTreeSelectionIsPresentWhenAnythingIsListed(t *testing.T) {
	require.True(t, presentGitPaths("a.go\x00")["."])
	require.False(t, presentGitPaths("")["."])
}
