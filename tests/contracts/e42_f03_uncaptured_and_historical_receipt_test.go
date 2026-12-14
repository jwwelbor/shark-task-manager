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

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestUncapturedAndSparseReviewsEnforceComparisonPaths(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"native-control", "uncaptured-pass", "uncaptured-scoped-fail", "sparse-failure-interposed"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			x := setupUnlinkedSuccessorLifecycle(t)
			predecessor := seedUncapturedComparisonPartition(t, x, mode)
			prepareRenameAndRestoreCandidate(t, x, mode+"-successor")
			if mode == "uncaptured-pass" || mode == "uncaptured-scoped-fail" {
				commitCC044Files(t, x.f.project, "candidate.go", "moved_temp.go", "pre_temp.go", "restored.go")
			}
			rejectOmittedPreTempRound(t, x, []byte("{}"))
			receipt, coverage := x.run(t, "successor", "pass", nil)
			assertUncapturedComparisonOutcome(t, x, mode, predecessor, receipt, coverage)
		})
	}
}

func TestHistoricalUndercoveredReceiptRejectedByQAAndCannotFundCarry(t *testing.T) {
	t.Parallel()
	for _, valid := range []bool{false, true} {
		name := "undercovered-blocked"
		if valid {
			name = "valid-control"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := setupUnlinkedSuccessorLifecycle(t)
			first, _ := x.run(t, "first", "fail", nil)
			x.develop(t, "legacy-dev")
			x.f.shark("status", "set", "B001", "development", "--force", "--reason", "historical recapture")
			x.develop(t, "legacy-force-dev")
			prepareRenameAndRestoreCandidate(t, x, "legacy-"+name)
			receipt, coverage := x.run(t, "fresh", "pass", nil)
			if !valid {
				stripHistoricalSuccessorDelta(t, x, receipt, coverage)
				assertUndercoveredQARefusedAndCarryBlocked(t, x, first, receipt, coverage)
				return
			}
			tc002ApplyQA(t, x, "fresh", "pass", "valid-qa")
		})
	}
}

func seedUncapturedComparisonPartition(t *testing.T, x *tc004Lifecycle, mode string) string {
	t.Helper()
	if mode == "native-control" || mode == "sparse-failure-interposed" {
		first, _ := x.run(t, "first", "fail", nil)
		x.develop(t, mode+"-first-dev")
		if mode == "sparse-failure-interposed" {
			applyUncapturedReviewResult(t, x, "sparse-between", "fail", false)
			x.develop(t, mode+"-second-dev")
		}
		return first.CandidateCommit
	}
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go")
	predecessor := tc009Git(t, x.f.project, nil, "rev-parse", "HEAD")
	if mode == "uncaptured-pass" {
		applyUncapturedReviewResult(t, x, "uncaptured-pass", "pass", true)
		session := "probe-qa-fail-session"
		x.f.shark("claim", "B001", "--session", session, "--by", "test")
		x.f.write("fail")
		x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", "probe-qa-fail", "--session", session)
		x.f.shark("release", "B001", "--session", session)
	} else {
		applyUncapturedReviewResult(t, x, "uncaptured-fail", "fail", true)
	}
	x.develop(t, mode+"-dev")
	return predecessor
}

func applyUncapturedReviewResult(t *testing.T, x *tc004Lifecycle, run, outcome string, withScope bool) {
	t.Helper()
	session := run + "-session"
	x.f.shark("claim", "B001", "--session", session, "--by", "test")
	if withScope {
		writeTC001ReviewResult(t, x.f, outcome, outcome == "fail")
	} else {
		require.NoError(t, os.WriteFile(x.f.resultPath, []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"incomplete review"}}`), 0600))
	}
	x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", run, "--session", session)
	x.f.shark("release", "B001", "--session", session)
	dir := filepath.Join(x.f.project, ".shark", "runs", run)
	_, capExists, err := gaterun.ReadCaptureReceipt(dir)
	require.NoError(t, err)
	require.False(t, capExists)
	_, covExists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, covExists)
}

func assertUncapturedComparisonOutcome(t *testing.T, x *tc004Lifecycle, mode, predecessor string, receipt *gaterun.CaptureReceipt, coverage *gaterun.ReviewCoverage) {
	t.Helper()
	preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
	require.NotEmpty(t, receipt.ComparisonRun)
	if mode != "native-control" {
		require.Empty(t, receipt.PredecessorRun)
		require.Zero(t, preview.CarriedCount)
	}
	require.Contains(t, preview.SuccessorOnlyPaths, "pre_temp.go")
	require.Contains(t, preview.SuccessorOnlyPaths, "restored.go")
	require.NotNil(t, coverage)
	names := tc009Git(t, x.f.project, nil, "diff", "--name-status", "--find-renames", predecessor, receipt.CandidateCommit)
	require.Contains(t, names, "R100\tpre_temp.go\tmoved_temp.go")
	require.Contains(t, names, "D\trestored.go")
	anglesData, err := os.ReadFile(filepath.Join(receipt.CandidateRoot, ".shark", "angles.json"))
	require.NoError(t, err)
	var angles map[string]struct {
		ReviewedFiles []string `json:"reviewed_files"`
	}
	require.NoError(t, json.Unmarshal(anglesData, &angles))
	require.Len(t, angles, 6)
	for _, angle := range angles {
		require.Contains(t, angle.ReviewedFiles, "pre_temp.go")
		require.Contains(t, angle.ReviewedFiles, "restored.go")
	}
	tc002ApplyQA(t, x, "successor", "pass", "uncaptured-qa-pass")
}

func stripHistoricalSuccessorDelta(t *testing.T, x *tc004Lifecycle, receipt *gaterun.CaptureReceipt, coverage *gaterun.ReviewCoverage) {
	t.Helper()
	dir := filepath.Join(x.f.project, ".shark", "runs", receipt.RunID)
	scopePath := filepath.Join(receipt.CandidateRoot, ".shark", "scope.json")
	scopeBytes, err := os.ReadFile(scopePath)
	require.NoError(t, err)
	var scopeMap map[string]any
	require.NoError(t, json.Unmarshal(scopeBytes, &scopeMap))
	delete(scopeMap, "successor_delta")
	stripped, err := json.Marshal(scopeMap)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(scopePath, stripped, 0600))
	oldDigest := fmt.Sprintf("%x", sha256.Sum256(scopeBytes))
	scopeDigest := fmt.Sprintf("%x", sha256.Sum256(stripped))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "capture-scope.json"), stripped, 0600))
	rec := *receipt
	rec.ComparisonRun, rec.ComparisonOperation = "", ""
	rec.ComparisonCommit, rec.ComparisonTree, rec.ComparisonSource = "", "", ""
	rec.ScopeDigest = scopeDigest
	recBytes, err := json.Marshal(rec)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "capture-receipt.json"), recBytes, 0600))
	resBytes := rewriteHistoricalScopeDigest(t, receipt.CandidateRoot, dir, oldDigest, scopeDigest)
	newDigest := rebindHistoricalRunOperation(t, x.f.dbPath, dir, receipt.RunID, coverage.OperationDigest, resBytes)
	coverage.ScopeDigest, coverage.OperationDigest = scopeDigest, newDigest
	coverage.CaptureDigest = fmt.Sprintf("%x", sha256.Sum256(recBytes))
	covBytes, err := json.Marshal(*coverage)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "review-coverage.json"), covBytes, 0600))
}

func rewriteHistoricalScopeDigest(t *testing.T, candidateRoot, dir, oldDigest, scopeDigest string) []byte {
	t.Helper()
	reportPath := filepath.Join(candidateRoot, ".shark", "report.md")
	reportBytes, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	updatedReport := []byte(strings.ReplaceAll(string(reportBytes), oldDigest, scopeDigest))
	require.NoError(t, os.WriteFile(reportPath, updatedReport, 0600))
	reportDigest := fmt.Sprintf("%x", sha256.Sum256(updatedReport))
	resPath := filepath.Join(dir, "result.json")
	resBytes, err := os.ReadFile(resPath)
	require.NoError(t, err)
	var envMap map[string]any
	require.NoError(t, json.Unmarshal(resBytes, &envMap))
	for _, item := range envMap["evidence"].([]any) {
		ref := item.(map[string]any)
		if ref["kind"] == "bug_review_scope" {
			ref["summary"] = "sha256:" + scopeDigest
		} else if ref["kind"] == "bug_review_report" {
			ref["summary"] = "sha256:" + reportDigest
		}
	}
	resBytes, err = json.Marshal(envMap)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(resPath, resBytes, 0600))
	return resBytes
}

func rebindHistoricalRunOperation(t *testing.T, dbPath, dir, runID, oldDigest string, resBytes []byte) string {
	t.Helper()
	identity, ok, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	require.True(t, ok)
	newDigest, err := gaterun.ComputeBoundOperationDigest("B001", "bug", "code_review", "code_review", resBytes, identity.PlanRoot, identity.PlanCommit, identity.PlanBlob)
	require.NoError(t, err)
	oldSub := gaterun.DeriveSuboperationID(oldDigest, "gate_summary", "gate_summary")
	newSub := gaterun.DeriveSuboperationID(newDigest, "gate_summary", "gate_summary")
	identity.OperationDigest = newDigest
	idBytes, err := json.Marshal(identity)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "identity.json"), idBytes, 0600))
	stateData, err := os.ReadFile(filepath.Join(dir, "operation-state.json"))
	require.NoError(t, err)
	rewritten := strings.ReplaceAll(strings.ReplaceAll(string(stateData), oldDigest, newDigest), oldSub, newSub)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "operation-state.json"), []byte(rewritten), 0600))
	updateHistoricalRunDigestInDB(t, dbPath, runID, oldDigest, newDigest, oldSub, newSub)
	return newDigest
}

func updateHistoricalRunDigestInDB(t *testing.T, dbPath, runID, oldDigest, newDigest, oldSub, newSub string) {
	t.Helper()
	oldReason := gatepersist.BoundTransitionReason("code_review", "pass", runID, oldDigest)
	newReason := gatepersist.BoundTransitionReason("code_review", "pass", runID, newDigest)
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
run_id,od,nd,osub,nsub,or_,nr=sys.argv[2:]
c.execute("UPDATE entity_notes SET metadata=replace(replace(metadata,?,?),?,?),content=replace(content,?,?) WHERE metadata LIKE ?",(od,nd,osub,nsub,od,nd,f"%{run_id}%"))
c.execute("UPDATE entity_history SET notes=? WHERE notes=?",(nr,or_))
c.commit()`
	out, pyErr := exec.Command("python3", "-c", py, dbPath, runID, oldDigest, newDigest, oldSub, newSub, oldReason, newReason).CombinedOutput()
	require.NoError(t, pyErr, string(out))
}

func assertUndercoveredQARefusedAndCarryBlocked(t *testing.T, x *tc004Lifecycle, first, undercovered *gaterun.CaptureReceipt, coverage *gaterun.ReviewCoverage) {
	t.Helper()
	x.f.shark("claim", "B001", "--session", "historical-qa-guard", "--by", "test")
	qa := exec.Command(x.f.binary, "run", "B001", "--apply-result", filepath.Join(x.f.project, ".shark", "runs", undercovered.RunID, "result.json"),
		"--workdir", undercovered.CandidateRoot, "--run-id", "historical-qa-guard", "--session", "historical-qa-guard", "--db", x.f.dbPath, "--json")
	qa.Dir = x.f.project
	out, err := qa.CombinedOutput()
	require.Error(t, err, string(out))
	require.Contains(t, string(out), "missing required predecessor comparison")
	x.f.shark("release", "B001", "--session", "historical-qa-guard")

	x.qaFailure(t, "undercovered-qa-fail")
	x.develop(t, "new-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// new change\n"), 0600))
	successor, _ := x.run(t, "successor", "pass", x.unitManifest(t, undercovered, coverage, "other.go"))
	require.Zero(t, x.preview(t, "successor").CarriedCount)
	require.Empty(t, successor.PredecessorRun)
	require.Equal(t, first.RunID, successor.ComparisonRun)
	assertPriorComparisonPathsObserved(t, x, first, successor)
	tc002ApplyQA(t, x, "successor", "pass", "new-qa")
}

func TestScopedFailureCannotAdvanceUnpaidComparisonFloor(t *testing.T) {
	t.Parallel()
	for _, wrongBase := range []bool{false, true} {
		name := "same-approved-base"
		if wrongBase {
			name = "alternate-valid-git-base"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := setupUnlinkedSuccessorLifecycle(t)
			commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go")
			gitBase := tc009Git(t, x.f.project, nil, "rev-parse", "HEAD")
			first, _ := x.run(t, "first", "fail", nil)
			x.develop(t, "after-first")
			prepareRenameAndRestoreCandidate(t, x, "uncaptured-B")
			commitCC044Files(t, x.f.project, "candidate.go", "moved_temp.go", "pre_temp.go", "restored.go")
			approved := x.f.baseline
			if wrongBase {
				x.f.baseline = gitBase
			}
			applyUncapturedReviewResult(t, x, "scope-only-interposed", "fail", true)
			x.f.baseline = approved
			x.develop(t, "after-uncaptured")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// captured C\n"), 0600))
			successor, coverage := x.run(t, "successor", "pass", nil)
			require.NotNil(t, coverage)
			require.Zero(t, x.preview(t, "successor").CarriedCount)
			require.Equal(t, first.RunID, successor.ComparisonRun)
			assertPriorComparisonPathsObserved(t, x, first, successor)
			tc002ApplyQA(t, x, "successor", "pass", "successor-qa")
		})
	}
}

func assertPriorComparisonPathsObserved(t *testing.T, x *tc004Lifecycle, first, successor *gaterun.CaptureReceipt) {
	t.Helper()
	preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
	names := tc009Git(t, x.f.project, nil, "diff", "--name-status", "--find-renames", first.CandidateCommit, successor.CandidateCommit)
	require.Contains(t, names, "R100\tpre_temp.go\tmoved_temp.go")
	require.Contains(t, names, "D\trestored.go")
	anglesData, err := os.ReadFile(filepath.Join(successor.CandidateRoot, ".shark", "angles.json"))
	require.NoError(t, err)
	var angles map[string]struct {
		ReviewedFiles []string `json:"reviewed_files"`
	}
	require.NoError(t, json.Unmarshal(anglesData, &angles))
	require.Len(t, angles, 6)
	for _, path := range []string{"pre_temp.go", "restored.go"} {
		require.Contains(t, preview.SuccessorOnlyPaths, path)
		for _, angle := range angles {
			require.Contains(t, angle.ReviewedFiles, path)
		}
	}
}
