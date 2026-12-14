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

func TestTC004ParentScopedAssignmentHandoff(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var original bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &original))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package changed\n"), 0600))
	pathsFile := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(pathsFile, []byte(`["a.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	capture, err := prepareParentReviewCapture(context.Background(), parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, PathsFile: pathsFile, RunID: "assignment-test", EntityKey: "B001", SessionID: "session", Baseline: original.BaseCommit, PlanDigest: original.RepairPlanSHA256})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", capture.WorkingDir).Run())
		require.NoError(t, os.RemoveAll(filepath.Dir(capture.WorkingDir)))
	})
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(capture.Scope, &scope))
	preview := &ReviewPreview{RunID: "assignment-test", CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, ScopeDigest: coverageDigest(capture.Scope), CarryUnits: map[string][]bugCarriedUnit{}}
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		for _, path := range scope.ChangedFiles {
			preview.Units = append(preview.Units, ReviewPreviewUnit{Path: path, Angle: angle, Disposition: "fresh"})
		}
	}
	preview.Assignments, err = writeReviewAssignments(context.Background(), scope, preview, capture.RunDir)
	require.NoError(t, err)
	previewPath, err := writeDispatchPreview(capture.RunDir, preview)
	require.NoError(t, err)
	validate := func() map[string]json.RawMessage {
		t.Helper()
		command := exec.Command("python3", filepath.Join(skill, "scripts", "adaptive_review.py"), "validate-scope", "--project-root", capture.WorkingDir, "--source-root", scenario.root, "--scope-file", filepath.Join(capture.RunDir, "capture-scope.json"), "--preview-file", previewPath)
		command.Env = cleanReviewSubprocessEnv("REVIEW_PARENT_CAPTURE_SCOPE="+filepath.Join(capture.RunDir, "capture-scope.json"), "REVIEW_PARENT_CAPTURE_RECEIPT="+filepath.Join(capture.RunDir, "capture-receipt.json"))
		output, err := command.CombinedOutput()
		require.NoError(t, err, string(output))
		var result map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(output, &result))
		return result
	}
	result := validate()
	require.Contains(t, result, "review_assignments")
	require.Contains(t, result, "capture_binding")
	require.NoError(t, os.WriteFile(preview.Assignments.Angles["a"].BaseDiffPath, []byte("test changed patch\n"), 0600))
	result = validate()
	require.Contains(t, result, "preview_error")
	require.NotContains(t, result, "review_assignments")
}
