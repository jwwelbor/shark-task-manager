package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestResolveCaptureSkillRequiresExplicitCompleteInstallation(t *testing.T) {
	_, err := resolveCaptureSkill(context.Background(), "")
	require.Error(t, err)
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "scripts"), 0700))
	_, err = resolveCaptureSkill(context.Background(), root)
	require.Error(t, err)
}

func TestParentCaptureRetainsSelectedDirtySnapshot(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package changed\n"), 0600))
	indexBefore, err := exec.Command("git", "-C", scenario.root, "diff", "--cached", "--binary").Output()
	require.NoError(t, err)
	pathsFile := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(pathsFile, []byte(`["a.go"]`), 0600))
	skillDir, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	result, err := prepareParentReviewCapture(context.Background(), parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skillDir, PathsFile: pathsFile, RunID: "capture-test", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", result.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(result.WorkingDir))
	})
	require.NotEqual(t, scenario.root, result.WorkingDir)
	indexAfter, err := exec.Command("git", "-C", scenario.root, "diff", "--cached", "--binary").Output()
	require.NoError(t, err)
	require.Equal(t, indexBefore, indexAfter)
	receipt, exists, err := gaterun.ReadCaptureReceipt(result.RunDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, "capture-test", receipt.RunID)
	require.Equal(t, coverageDigest(result.Scope), receipt.ScopeDigest)
	preview, err := PreviewBugReview(context.Background(), scenario.root, "capture-test", "B001", scenario.notes, scenario.history, defaultWorkflowSvc())
	require.NoError(t, err)
	require.Equal(t, 1, preview.FreshCount)
	require.Zero(t, preview.CarriedCount)
	assertFullFreshPreview(t, result)
	contents, err := os.ReadFile(filepath.Join(result.WorkingDir, "a.go"))
	require.NoError(t, err)
	require.Equal(t, "package changed\n", string(contents))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package drifted\n"), 0600))
	require.NoError(t, verifyPreReceiptSnapshot(context.Background(), scenario.root, result.Scope, []string{"a.go"}), "source drift after snapshot creation must not invalidate the frozen review")
	var frozen bugCandidateScope
	require.NoError(t, json.Unmarshal(result.Scope, &frozen))
	request := gatepersist.Request{RunDir: result.RunDir, RunID: "capture-test", EntityType: models.EntityTypeBug, EntityKey: "B001", Gate: "code_review", SourceStatus: "code_review", Session: gatepersist.Session{ID: "session"}}
	require.NoError(t, verifyCapturedCandidate(context.Background(), request, frozen, result.Scope))
	require.Error(t, verifyBugCandidate(context.Background(), scenario.root, result.Scope), "QA must reject current source drift")
	validate := exec.Command("python3", filepath.Join(skillDir, "scripts", "adaptive_review.py"), "validate-scope", "--project-root", result.WorkingDir, "--source-root", scenario.root, "--scope-file", filepath.Join(result.RunDir, "capture-scope.json"))
	validate.Env = cleanReviewSubprocessEnv("REVIEW_PARENT_CAPTURE_SCOPE="+filepath.Join(result.RunDir, "capture-scope.json"), "REVIEW_PARENT_CAPTURE_RECEIPT="+filepath.Join(result.RunDir, "capture-receipt.json"))
	output, err := validate.CombinedOutput()
	require.NoError(t, err, string(output))
}

func assertFullFreshPreview(t *testing.T, result parentCaptureResult) {
	t.Helper()
	fallback, err := fullFreshCapturePreview(context.Background(), spawnStage{stageRun: stageRun{key: "B001"}}, result)
	require.NoError(t, err)
	require.Equal(t, 1, fallback.FreshCount)
	require.Zero(t, fallback.CarriedCount)
	require.Zero(t, fallback.ReopenedCount)
	require.Len(t, fallback.Units, 6)
}

func TestParentCaptureUsesCleanCommittedManifestButDoesNotGuessDirtyPaths(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	skillDir, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	input := parentCaptureRequest{WorkingDir: scenario.root, Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256}
	selected, err := parentCapturePaths(context.Background(), input, skillDir)
	require.NoError(t, err)
	require.JSONEq(t, `["a.go"]`, string(selected))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package changed\n"), 0600))
	_, err = parentCapturePaths(context.Background(), input, skillDir)
	require.ErrorContains(t, err, "explicit candidate paths required")
}
