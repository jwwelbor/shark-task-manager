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

// A legal repository filename must stay a filename when it crosses into the
// snapshot helper: an option-like name must neither fail nor rebind a flag.
func TestTC007ParentCaptureAcceptsOptionLikeFilenames(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	names := []string{"-lead.go", "--dest"}
	for _, name := range names {
		require.NoError(t, os.WriteFile(filepath.Join(scenario.root, name), []byte("package p\n"), 0600))
	}
	selection, err := json.Marshal(names)
	require.NoError(t, err)
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, selection, 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	t.Setenv("TMPDIR", t.TempDir())
	result, err := prepareParentReviewCapture(context.Background(), parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, PathsFile: paths, RunID: "option-path", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", result.WorkingDir).Run()
	})
	var captured bugCandidateScope
	require.NoError(t, json.Unmarshal(result.Scope, &captured))
	require.Subset(t, captured.ChangedFiles, names)
}
