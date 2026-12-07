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
