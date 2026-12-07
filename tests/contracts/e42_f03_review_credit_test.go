package contracts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func prepareTC001CompleteReview(t *testing.T) *bugPlanApprovalFixture {
	t.Helper()
	fixture := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, fixture)
	fixture.write("approved")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc001-plan", "--session", "fixture-session")
	fixture.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, "candidate.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, fixture.project, "candidate.go")
	setTC001CodeReview(t, fixture)
	exclude := filepath.Join(fixture.project, ".git", "info", "exclude")
	f, err := os.OpenFile(exclude, os.O_WRONLY|os.O_APPEND, 0600)
	require.NoError(t, err)
	_, err = f.WriteString("\n.shark/\n.sharkconfig.json\nshark-data/\nfixture.db*\nshark.log\nresult.json\ndocs/review/\ndocs/plan/bugs/B001.md\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	return fixture
}

func TestTC001CompleteFailedReviewIsRetainedByApplyResult(t *testing.T) {
	fixture := prepareTC001CompleteReview(t)
	writeTC001ReviewResult(t, fixture, "fail")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc001-review", "--session", "fixture-session")
	dir, err := gaterun.RunDir(fixture.project, "tc001-review")
	require.NoError(t, err)
	receipt, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists, "complete failure must retain parent-validated coverage")
	require.Equal(t, "fail", receipt.Outcome)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
	require.Equal(t, state.OperationDigest, receipt.OperationDigest)
}

func TestTC001CompleteSuccessfulReviewIsRetainedByApplyResult(t *testing.T) {
	fixture := prepareTC001CompleteReview(t)
	writeTC001ReviewResult(t, fixture, "pass")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc001-pass-review", "--session", "fixture-session")
	dir, err := gaterun.RunDir(fixture.project, "tc001-pass-review")
	require.NoError(t, err)
	receipt, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, "pass", receipt.Outcome)
}

func setTC001CodeReview(t *testing.T, fixture *bugPlanApprovalFixture) {
	t.Helper()
	database, err := db.InitDB(fixture.dbPath)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), "UPDATE bugs SET status = ? WHERE key = ?", "code_review", "B001")
	require.NoError(t, err)
	require.NoError(t, database.Close())
}

func writeTC001ReviewResult(t *testing.T, f *bugPlanApprovalFixture, outcome string, v3 ...bool) {
	t.Helper()
	commit := tc009Git(t, f.project, nil, "rev-parse", "HEAD")
	tree := tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	diff := tc001GitBytes(t, f.project, "diff", "--no-ext-diff", "--binary", f.baseline, commit)
	names := tc001GitBytes(t, f.project, "diff", "--name-only", "-z", f.baseline, commit)
	files := strings.Split(strings.TrimSuffix(string(names), "\x00"), "\x00")
	planDigest := fmt.Sprintf("%x", sha256.Sum256(f.plan))
	diffDigest := fmt.Sprintf("%x", sha256.Sum256(diff))
	identity := map[string]any{"commit": commit, "tree": tree, "diff_sha256": diffDigest, "repair_plan_sha256": planDigest}
	scope := map[string]any{"project_root": f.project, "runtime_project": ".", "base_commit": f.baseline, "candidate_commit": commit, "candidate_tree": tree, "diff_sha256": diffDigest, "repair_plan_sha256": planDigest, "changed_files": files, "changed_file_count": len(files), "source_snapshot": nil}
	angles := map[string]any{}
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		angles[angle] = map[string]any{"review_contract_version": 2, "candidate_identity": identity, "reviewed_files": files, "findings": []any{}}
	}
	decisions := map[string]any{"review_contract_version": 2, "candidate_identity": identity, "reviewed_files": files, "findings": []any{}}
	if len(v3) > 0 && v3[0] {
		tc003PopulatePacket(angles, decisions, len(v3) > 1 && v3[1])
	}
	scopeData, _ := json.Marshal(scope)
	anglesData, _ := json.Marshal(angles)
	decisionsData, _ := json.Marshal(decisions)
	hash := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	report := fmt.Sprintf("# Review\n**Runner metadata:** `runner_mode=canonical-six-angle` `specialists_completed=6` `consolidator_completed=True`\n**Base commit:** `%s`\n**Candidate:** `%s` · **Tree:** `%s` · **Diff SHA-256:** `%s`\n**Repair plan SHA-256:** `%s`\n**Retained scope SHA-256:** `%s`\n**Review decisions SHA-256:** `%s` · **Angle results SHA-256:** `%s`\n**Verdict:** %s\n---\nScope: all candidate files and their related callers were inspected in this review. Findings: the decision packet records the review outcome. VERDICT: %s\n", f.baseline, commit, tree, diffDigest, planDigest, hash(scopeData), hash(decisionsData), hash(anglesData), strings.ToUpper(outcome), strings.ToUpper(outcome))
	refs := []map[string]string{{"kind": "bug_repair_plan", "pointer": f.planRel, "summary": "sha256:" + planDigest}, {"kind": "bug_review_baseline", "pointer": f.baseline}}
	for _, item := range []struct {
		kind, file string
		data       []byte
	}{{"bug_review_scope", "scope.json", scopeData}, {"bug_review_report", "report.md", []byte(report)}, {"bug_review_angles", "angles.json", anglesData}, {"bug_review_decisions", "decisions.json", decisionsData}} {
		rel := filepath.Join(".shark", item.file)
		require.NoError(t, os.WriteFile(filepath.Join(f.project, rel), item.data, 0600))
		refs = append(refs, map[string]string{"kind": item.kind, "pointer": filepath.ToSlash(rel), "summary": "sha256:" + hash(item.data)})
	}
	envelope, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": outcome, "evidence": refs, "gate_result": map[string]any{"schema_version": 1, "summary": "complete failed review"}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, envelope, 0600))
}

func tc001GitBytes(t *testing.T, project string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", project}, args...)...)
	data, err := cmd.Output()
	require.NoError(t, err)
	return data
}

func TestTC001SparseFailureStillRoutesWithoutCoverage(t *testing.T) {
	fixture := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, fixture)
	fixture.write("approved")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc001-sparse-plan", "--session", "fixture-session")
	fixture.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	setTC001CodeReview(t, fixture)
	require.NoError(t, os.WriteFile(fixture.resultPath, []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"incomplete review"}}`), 0600))
	result := fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc001-sparse-review", "--session", "fixture-session")
	var applied struct {
		ToStatus string `json:"to_status"`
	}
	require.NoError(t, json.Unmarshal(result, &applied))
	require.Equal(t, "development", applied.ToStatus)
	dir, err := gaterun.RunDir(fixture.project, "tc001-sparse-review")
	require.NoError(t, err)
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists)
}

func tc003PopulatePacket(angles map[string]any, decisions map[string]any, invalid bool) {
	finding := map[string]any{"file": "candidate.go", "line": 1, "severity": "blocker", "rule": "BUG", "summary": "incorrect", "diagnosis": "wrong result", "impact": "caller fails", "evidence": "observed", "related_files": []string{}}
	if invalid {
		finding["related_files"] = nil
	}
	for _, value := range angles {
		value.(map[string]any)["review_contract_version"] = 3
	}
	angles["a"].(map[string]any)["findings"] = []any{finding}
	decision := map[string]any{}
	for key, value := range finding {
		decision[key] = value
	}
	decision["origin"], decision["finding_id"], decision["disposition"], decision["reason"] = "a", "F-1", "open", "confirmed"
	decisions["review_contract_version"], decisions["findings"] = 3, []any{decision}
}

func TestTC001PacketV3FailureAppliesAndRetainsCoverage(t *testing.T) {
	fixture := prepareTC001CompleteReview(t)
	writeTC001ReviewResult(t, fixture, "fail", true)
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc003-review", "--session", "fixture-session")
	dir, err := gaterun.RunDir(fixture.project, "tc003-review")
	require.NoError(t, err)
	receipt, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, "fail", receipt.Outcome)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, state.OperationDigest, receipt.OperationDigest)
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc003-review", "--session", "fixture-session")
	again, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, receipt, again)
}

func TestTC001MalformedV3FailureRoutesWithoutReceipt(t *testing.T) {
	fixture := prepareTC001CompleteReview(t)
	writeTC001ReviewResult(t, fixture, "fail", true, true)
	out := fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc003-invalid", "--session", "fixture-session")
	var applied struct {
		ToStatus string `json:"to_status"`
	}
	require.NoError(t, json.Unmarshal(out, &applied))
	require.Equal(t, "development", applied.ToStatus)
	dir, err := gaterun.RunDir(fixture.project, "tc003-invalid")
	require.NoError(t, err)
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists)
}
