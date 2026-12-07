package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParentCaptureSurvivesSourceDriftAfterSnapshotFreeze(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package frozen\n"), 0600))
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["a.go"]`), 0600))
	original, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	skill := filepath.Join(t.TempDir(), "skill")
	out, err := exec.Command("cp", "-a", original, skill).CombinedOutput()
	require.NoError(t, err, string(out))
	wrapper := `#!/usr/bin/env python3
import pathlib,subprocess,sys
p=subprocess.run([sys.executable, ORIGINAL, *sys.argv[1:]])
if p.returncode == 0:
    root=pathlib.Path(sys.argv[sys.argv.index('--project-root')+1])
    (root/'a.go').write_text('package moved\n')
sys.exit(p.returncode)
`
	wrapper = strings.Replace(wrapper, "ORIGINAL", strconv.Quote(filepath.Join(original, "scripts", "prepare_candidate.py")), 1)
	require.NoError(t, os.WriteFile(filepath.Join(skill, "scripts", "prepare_candidate.py"), []byte(wrapper), 0600))
	input := parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, PathsFile: paths, RunID: "capture-window", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256}
	result, err := prepareParentReviewCapture(context.Background(), input)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", result.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(result.WorkingDir))
	})
	frozen, err := os.ReadFile(filepath.Join(result.WorkingDir, "a.go"))
	require.NoError(t, err)
	require.Equal(t, "package frozen\n", string(frozen))
	preview, err := PreviewBugReview(context.Background(), scenario.root, input.RunID, input.EntityKey, scenario.notes, scenario.history, defaultWorkflowSvc())
	require.NoError(t, err)
	require.True(t, preview.SourceDrift)
}
