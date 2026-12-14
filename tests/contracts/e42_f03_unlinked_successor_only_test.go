package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

type successorOnlyPreviewDoc struct {
	CarriedCount       int      `json:"carried_count"`
	SuccessorOnlyPaths []string `json:"successor_only_paths"`
	Units              []struct {
		Path        string `json:"path"`
		Disposition string `json:"disposition"`
		Reason      string `json:"reason"`
	} `json:"units"`
}

func TestUnlinkedPredecessorStillEnforcesSuccessorOnlyRenameAndRestore(t *testing.T) {
	t.Parallel()
	x := setupUnlinkedSuccessorLifecycle(t)
	first, coverage := runUnlinkedSeedRound(t, x)
	x.develop(t, "unlinked-dev")
	prepareRenameAndRestoreCandidate(t, x, "successor")

	rejectOmittedPreTempRound(t, x, x.unitManifest(t, first, coverage, "other.go"))
	receipt, _ := x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
	require.Empty(t, receipt.PredecessorRun)
	require.Equal(t, first.RunID, receipt.ComparisonRun)

	preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
	require.Zero(t, preview.CarriedCount)
	require.Contains(t, preview.SuccessorOnlyPaths, "pre_temp.go")
	require.Contains(t, preview.SuccessorOnlyPaths, "restored.go")
	tc002ApplyQA(t, x, "successor", "pass", "unlinked-qa")
}

func TestFailedReviewOmittingRenameSourceWithholdsCoverage(t *testing.T) {
	t.Parallel()
	x := setupUnlinkedSuccessorLifecycle(t)
	first, coverage := runUnlinkedSeedRound(t, x)
	x.develop(t, "unlinked-dev")
	prepareRenameAndRestoreCandidate(t, x, "omit-fail")

	dir, _ := runOmittedPreTempAttempt(t, x, x.unitManifest(t, first, coverage, "other.go"), "fail")
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists, "failed review omitting pre_temp.go must withhold ReviewCoverage")
}

func TestPlanChangeStillRequiresSuccessorOnlyRenameAndRestore(t *testing.T) {
	t.Parallel()
	x := setupUnlinkedSuccessorLifecycle(t)
	first, coverage := x.run(t, "first", "fail", nil)
	tc002ApproveChangedPlan(t, x, []byte("# Changed repair plan\n"), "plan-change")
	x.develop(t, "plan-change-dev")
	prepareRenameAndRestoreCandidate(t, x, "plan-successor")

	receipt, _ := x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
	require.Empty(t, receipt.PredecessorRun)
	require.Equal(t, first.RunID, receipt.ComparisonRun)

	preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
	require.Zero(t, preview.CarriedCount)
	require.Contains(t, preview.SuccessorOnlyPaths, "pre_temp.go")
	require.Contains(t, preview.SuccessorOnlyPaths, "restored.go")
	tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "fresh", "plan")
	tc002ApplyQA(t, x, "successor", "pass", "plan-change-qa")
}

func setupUnlinkedSuccessorLifecycle(t *testing.T) *tc004Lifecycle {
	t.Helper()
	x := tc004NewLifecycle(t)
	preBody := "package p\n// unique line 1\n// unique line 2\n// unique line 3\nfunc preTemp() int { return 42 }\n"
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "pre_temp.go"), []byte(preBody), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "restored.go"), []byte("package p\nfunc restored() {}\n"), 0600))
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","pre_temp.go","restored.go"]`), 0600))
	return x
}

func runUnlinkedSeedRound(t *testing.T, x *tc004Lifecycle) (*gaterun.CaptureReceipt, *gaterun.ReviewCoverage) {
	t.Helper()
	result := filepath.Join(t.TempDir(), "first-result.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(),
		"PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DEEP_REVIEW_SKILL_DIR="+x.skill,
		"TC004_SOURCE="+x.f.project,
		"TC004_RESULT="+result,
		"TC004_OUTCOME=fail",
		"TC004_DRIFT=no",
		"TC004_FINDING=yes",
		"TC004_GATE_FINDING=yes",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	dir, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, receipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	coverage, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	x.rounds["first"] = tc004Round{result: result, receipt: receipt}
	return receipt, coverage
}

func prepareRenameAndRestoreCandidate(t *testing.T, x *tc004Lifecycle, tag string) {
	t.Helper()
	prePath := filepath.Join(x.f.project, "pre_temp.go")
	preBody, err := os.ReadFile(prePath)
	require.NoError(t, err)
	require.NoError(t, os.Remove(prePath))
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "moved_temp.go"), preBody, 0600))
	require.NoError(t, os.Remove(filepath.Join(x.f.project, "restored.go")))
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// "+tag+"\n"), 0600))
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","moved_temp.go"]`), 0600))
}

func rejectOmittedPreTempRound(t *testing.T, x *tc004Lifecycle, units []byte) {
	t.Helper()
	dir, result, receipt := runOmittedPreTempAttemptWithResult(t, x, units, "pass")
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists, "passing review omitting pre_temp.go must withhold ReviewCoverage")

	x.f.shark("claim", "B001", "--session", receipt.SessionID, "--by", "test")
	retry := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", receipt.RunID, "--session", receipt.SessionID, "--workdir", receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
	retry.Dir = x.f.project
	detail, err := retry.CombinedOutput()
	require.Error(t, err, string(detail))
	require.Contains(t, string(detail), "pre_temp.go")
	x.f.shark("release", "B001", "--session", receipt.SessionID)
}

func runOmittedPreTempAttempt(t *testing.T, x *tc004Lifecycle, units []byte, outcome string) (string, *gaterun.CaptureReceipt) {
	dir, _, receipt := runOmittedPreTempAttemptWithResult(t, x, units, outcome)
	return dir, receipt
}

func runOmittedPreTempAttemptWithResult(t *testing.T, x *tc004Lifecycle, units []byte, outcome string) (string, string, *gaterun.CaptureReceipt) {
	t.Helper()
	unitsPath := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsPath, units, 0600))
	drop := "for p in angles.values(): p['reviewed_files']=[f for f in p['reviewed_files'] if f!='pre_temp.go']\nangle,decision=encode(angles),encode(decisions)"
	forged := strings.Replace(tc004Provider, "angle,decision=encode(angles),encode(decisions)", drop, 1)
	require.NotEqual(t, tc004Provider, forged)
	provider := filepath.Join(x.tools, "codex")
	require.NoError(t, os.WriteFile(provider, []byte(forged), 0700))
	defer func() { _ = os.WriteFile(provider, []byte(tc004Provider), 0700) }()

	result := filepath.Join(t.TempDir(), "omit-result.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--review-units-file", unitsPath, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME="+outcome, "TC004_DRIFT=no")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	dir, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, receipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	return dir, result, receipt
}

func readSuccessorOnlyPreview(t *testing.T, path string) successorOnlyPreviewDoc {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc successorOnlyPreviewDoc
	require.NoError(t, json.Unmarshal(data, &doc))
	return doc
}
