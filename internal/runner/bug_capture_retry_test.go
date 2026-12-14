package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestParentCaptureRetryReusesSameSnapshotAndRejectsChangedInput(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package changed\n"), 0600))
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["a.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	input := parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, PathsFile: paths, RunID: "retry-test", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256}
	first, err := prepareParentReviewCapture(context.Background(), input)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", first.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(first.WorkingDir))
	})
	second, err := prepareParentReviewCapture(context.Background(), input)
	require.NoError(t, err)
	require.Equal(t, first.WorkingDir, second.WorkingDir)
	require.Equal(t, first.Scope, second.Scope)
	otherProject := filepath.Join(scenario.root, "other-project")
	require.NoError(t, os.Mkdir(otherProject, 0700))
	otherInput := input
	otherInput.WorkingDir = otherProject
	_, err = prepareParentReviewCapture(context.Background(), otherInput)
	require.ErrorContains(t, err, "runtime project")
	metadataPath := filepath.Join(first.RunDir, "capture-source.json")
	metadata, err := os.ReadFile(metadataPath)
	require.NoError(t, err)
	require.NoError(t, os.Remove(metadataPath))
	_, err = prepareParentReviewCapture(context.Background(), input)
	require.ErrorContains(t, err, "metadata unavailable")
	require.NoError(t, os.WriteFile(metadataPath, metadata, 0600))
	require.NoError(t, os.WriteFile(paths, []byte(`["different.go"]`), 0600))
	_, err = prepareParentReviewCapture(context.Background(), input)
	require.Error(t, err)
	require.NoError(t, os.WriteFile(paths, []byte(`["a.go"]`), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package later\n"), 0600))
	third, err := prepareParentReviewCapture(context.Background(), input)
	require.NoError(t, err)
	require.Equal(t, first.WorkingDir, third.WorkingDir)
	require.Equal(t, first.Scope, third.Scope)
	preview, err := PreviewBugReview(context.Background(), scenario.root, input.RunID, input.EntityKey, scenario.notes, scenario.history, defaultWorkflowSvc())
	require.NoError(t, err)
	require.True(t, preview.SourceDrift)
}

func TestImplicitCleanCaptureRetryKeepsSnapshotWhenSourceMoves(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	input := parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, RunID: "clean-retry", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256}
	first, err := prepareParentReviewCapture(context.Background(), input)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", first.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(first.WorkingDir))
	})
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package drifted\n"), 0600))
	second, err := prepareParentReviewCapture(context.Background(), input)
	require.NoError(t, err)
	require.Equal(t, first.WorkingDir, second.WorkingDir)
	require.Equal(t, first.Scope, second.Scope)
}

func TestTransientComparisonGitFailureDoesNotPoisonSameRunRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX Git shim")
	}
	ctx := context.Background()
	c := newRemovalCapture(t)
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	ids, err := exec.Command(git, "-C", c.root, "rev-parse", "HEAD", "HEAD^{tree}").Output()
	require.NoError(t, err)
	fields := strings.Fields(string(ids))
	c.input.Comparison = &reviewPredecessorSeed{RunID: "applied", OperationDigest: strings.Repeat("a", 64), Commit: fields[0], Tree: fields[1], SourceCommit: fields[0]}
	c = c.selectPaths(t, `["a.go"]`)
	c.write(t, "a.go", "package sample\n// successor\n")

	shim := t.TempDir()
	script := "#!/bin/sh\nfor arg in \"$@\"; do\n  if [ \"$arg\" = \"$REVIEW_PREDECESSOR_COMMIT\" ] && [ \"$SHARK_GATE_GIT_FAIL\" = yes ]; then\n    case \" $* \" in\n      *\" diff --no-ext-diff --binary \"*) printf 'comparison fail\\n' > \"$SHARK_GATE_GIT_LOG\"; exit 1;;\n    esac\n  fi\ndone\nexec \"$SHARK_GATE_REAL_GIT\" \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0700))
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHARK_GATE_REAL_GIT", git)
	t.Setenv("SHARK_GATE_GIT_FAIL", "yes")
	marker := filepath.Join(shim, "failure")
	t.Setenv("SHARK_GATE_GIT_LOG", marker)

	res, firstErr := prepareParentReviewCapture(ctx, c.input)
	if res.WorkingDir != "" {
		t.Cleanup(func() {
			_ = exec.Command(git, "-C", c.root, "worktree", "remove", "--force", res.WorkingDir).Run()
			_ = os.RemoveAll(filepath.Dir(res.WorkingDir))
		})
	}
	require.Error(t, firstErr)
	require.FileExists(t, marker)
	dir, err := gaterun.RunDir(c.root, c.input.RunID)
	require.NoError(t, err)
	_, retained, err := gaterun.ReadCaptureReceipt(dir)
	require.NoError(t, err)
	require.False(t, retained)

	t.Setenv("SHARK_GATE_GIT_FAIL", "no")
	retryRes, retryErr := prepareParentReviewCapture(ctx, c.input)
	t.Cleanup(func() {
		_ = exec.Command(git, "-C", c.root, "worktree", "remove", "--force", retryRes.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(retryRes.WorkingDir))
	})
	require.NoError(t, retryErr)
	_, retainedAfter, err := gaterun.ReadCaptureReceipt(dir)
	require.NoError(t, err)
	require.True(t, retainedAfter)
}

func TestCapturePartialSidecarCanRetry(t *testing.T) {
	ctx := context.Background()
	fixture := newRemovalCapture(t).selectPaths(t, `["a.go"]`)
	fixture.write(t, "a.go", "package sample\n// successor\n")
	runDir, err := gaterun.RunDir(fixture.root, fixture.input.RunID)
	require.NoError(t, err)
	_, err = gaterun.CreateCapturePaths(runDir, []byte(`["a.go"]`))
	require.NoError(t, err)
	_, exists, err := gaterun.ReadCaptureReceipt(runDir)
	require.NoError(t, err)
	require.False(t, exists)

	result, err := prepareParentReviewCapture(ctx, fixture.input)
	t.Cleanup(func() {
		if result.WorkingDir != "" {
			_ = exec.Command("git", "-C", fixture.root, "worktree", "remove", "--force", result.WorkingDir).Run()
			_ = os.RemoveAll(filepath.Dir(result.WorkingDir))
		}
	})
	require.NoError(t, err)
}

func TestRetryAfterSourceSidecarBeforeReceiptReusesSnapshot(t *testing.T) {
	ctx := context.Background()
	f := newRemovalCapture(t).selectPaths(t, `["a.go"]`)
	f.write(t, "a.go", "package sample\n// candidate\n")
	first, err := prepareParentReviewCapture(ctx, f.input)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", f.root, "worktree", "remove", "--force", first.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(first.WorkingDir))
	})
	require.NoError(t, os.Remove(filepath.Join(first.RunDir, "capture-receipt.json")))
	require.NoError(t, os.Remove(filepath.Join(first.RunDir, "capture-scope.json")))
	retry, err := prepareParentReviewCapture(ctx, f.input)
	if retry.WorkingDir != "" && retry.WorkingDir != first.WorkingDir {
		t.Cleanup(func() {
			_ = exec.Command("git", "-C", f.root, "worktree", "remove", "--force", retry.WorkingDir).Run()
			_ = os.RemoveAll(filepath.Dir(retry.WorkingDir))
		})
	}
	require.NoError(t, err)
	require.Equal(t, first.WorkingDir, retry.WorkingDir)
}
