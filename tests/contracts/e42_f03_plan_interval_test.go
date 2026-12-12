package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC002ApprovedPlanChangeAndReversionReopenAtDispatch(t *testing.T) {
	t.Parallel()
	for _, revert := range []bool{false, true} {
		t.Run(fmt.Sprintf("revert=%t", revert), func(t *testing.T) {
			x := tc004NewLifecycle(t)
			original := append([]byte(nil), x.f.plan...)
			first, coverage := x.run(t, "seed", "fail", nil)
			tc002ApproveChangedPlan(t, x, []byte("# Changed approved fixture plan\n"), "plan-b")
			if revert {
				tc002ApproveChangedPlan(t, x, original, "plan-a-again")
			}
			x.develop(t, "plan-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			proposal := x.unitManifest(t, first, coverage, "other.go")
			if revert {
				tc002RejectStalePlanCarry(t, x, proposal)
			}
			_, _ = x.run(t, "successor", "pass", proposal)
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "fresh", "plan")
			tc002ApplyQA(t, x, "successor", "pass", "plan-qa")
		})
	}
}

func tc002ApproveChangedPlan(t *testing.T, x *tc004Lifecycle, plan []byte, run string) {
	t.Helper()
	x.f.shark("claim", "B001", "--session", run, "--by", "test")
	x.f.write("replan")
	x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", run+"-route", "--session", run)
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, x.f.planRel), plan, 0600))
	commitCC044Files(t, x.f.project, x.f.planRel)
	tc002WritePlanReview(t, x, plan, "pass")
	x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", run+"-repair", "--session", run)
	tc002WritePlanReview(t, x, plan, "approved")
	x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", run+"-review", "--session", run)
	x.f.shark("status", "advance", "B001", "--outcome", "pass", "--session", run)
	x.f.shark("release", "B001", "--session", run)
	x.f.plan = append([]byte(nil), plan...)
	x.f.write = func(outcome string) { tc002WritePlanReview(t, x, plan, outcome) }
}

func tc002WritePlanReview(t *testing.T, x *tc004Lifecycle, plan []byte, outcome string) {
	t.Helper()
	digest := fmt.Sprintf("%x", sha256.Sum256(plan))
	reportRel := "docs/review/B001.plan-review.md"
	report := []byte(fmt.Sprintf("plan_path: %s\nplan_sha256: sha256:%s\nIndependent review approved the plan.\n", x.f.planRel, digest))
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, reportRel), report, 0600))
	refs := []map[string]string{{"kind": "bug_repair_plan", "pointer": x.f.planRel, "summary": "sha256:" + digest}, {"kind": "bug_review_baseline", "pointer": x.f.baseline}, {"kind": "plan_review_report", "pointer": reportRel, "summary": fmt.Sprintf("sha256:%x", sha256.Sum256(report))}}
	data, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": outcome, "evidence": refs, "gate_result": map[string]any{"schema_version": 1, "summary": "approved changed plan"}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(x.f.resultPath, data, 0600))
}

func tc002RejectStalePlanCarry(t *testing.T, x *tc004Lifecycle, proposal []byte, reasons ...string) {
	t.Helper()
	units := filepath.Join(t.TempDir(), "stale-units.json")
	require.NoError(t, os.WriteFile(units, proposal, 0600))
	mutation := fmt.Sprintf("stale=json.loads(pathlib.Path(%q).read_text())\nfor name in 'abcdef':\n    angles[name]['reviewed_files']=[p for p in angles[name]['reviewed_files'] if p!='other.go']\n    angles[name]['carried_units']=stale[name]\n    angles[name]['cross_file_fresh']=True\nangle,decision=encode(angles),encode(decisions)", units)
	provider := filepath.Join(x.tools, "codex")
	forged := strings.Replace(tc004Provider, "angle,decision=encode(angles),encode(decisions)", mutation, 1)
	require.NoError(t, os.WriteFile(provider, []byte(forged), 0700))
	result := filepath.Join(t.TempDir(), "stale-result.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--review-units-file", units, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME=pass", "TC004_DRIFT=no")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	_, readErr := os.Stat(result)
	require.NoError(t, readErr, string(output))
	dir, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, receipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists, string(output))
	x.f.shark("claim", "B001", "--session", receipt.SessionID, "--by", "test")
	retry := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", receipt.RunID, "--session", receipt.SessionID, "--workdir", receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
	retry.Dir = x.f.project
	detail, err := retry.CombinedOutput()
	require.Error(t, err, string(detail))
	require.Contains(t, strings.ToLower(string(detail)), "carried")
	if len(reasons) > 0 {
		require.Contains(t, strings.ToLower(string(detail)), reasons[0])
	}
	x.f.shark("release", "B001", "--session", receipt.SessionID)
	require.NoError(t, os.WriteFile(provider, []byte(tc004Provider), 0700))
}
