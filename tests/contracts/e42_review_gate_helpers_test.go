package contracts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

type bugReviewGateFixture struct {
	root, scripts, binary, project, dbPath string
	useWorktree                            bool
	baseline, worker, planRel, resultPath  string
	plan                                   []byte
	planHash                               [32]byte
	refs                                   []map[string]string
	run                                    func(string, ...string) []byte
	git                                    func(...string) string
	shark                                  func(...string) []byte
	runGate                                func(...string) []byte
}

func runBugReviewGateCase(t *testing.T, root, scripts, binary string, useWorktree bool) {
	fixture := createBugReviewFixture(t, root, scripts, binary, useWorktree)
	verifyReviewInventoryPaths(t, fixture)
	configureReviewAdmissionWorkflow(t, fixture)
	preparePlanReviewEvidence(t, fixture)
	createSyntheticReviewReceipt(t, fixture)
	applyReviewAndVerifyQA(t, fixture)
}

func createBugReviewFixture(t *testing.T, root, scripts, binary string, useWorktree bool) *bugReviewGateFixture {
	t.Helper()
	project := t.TempDir()
	fixture := &bugReviewGateFixture{root: root, scripts: scripts, binary: binary, project: project, dbPath: filepath.Join(project, "fixture.db"), useWorktree: useWorktree}
	fixture.run = func(program string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(program, args...)
		cmd.Dir = project
		cmd.Env = cleanReviewContractEnv()
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		return output
	}
	fixture.git = func(args ...string) string { t.Helper(); return strings.TrimSpace(string(fixture.run("git", args...))) }
	fixture.shark = func(args ...string) []byte {
		t.Helper()
		return fixture.run(binary, append(args, "--db", fixture.dbPath, "--json")...)
	}
	initializeReviewProject(t, fixture)
	fixture.shark("admin", "init", "--non-interactive")
	return fixture
}

func initializeReviewProject(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	fixture.git("init", "-b", "main")
	fixture.git("config", "user.name", "Test")
	fixture.git("config", "user.email", "test@example.invalid")
	fixture.git("config", "commit.gpgsign", "false")
	fixture.git("config", "core.hooksPath", t.TempDir())
	ignore := ".sharkconfig.json\nfixture.db*\ndocs/*\n!docs/plan/\ndocs/plan/*\n!docs/plan/bugs/\ndocs/plan/bugs/*\n!docs/plan/bugs/*.repair-plan.md\nshark-data/\n"
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, ".gitignore"), []byte(ignore), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, "app.txt"), []byte("base\n"), 0600))
	fixture.git("add", ".gitignore", "app.txt")
	fixture.baseline = commitFileCheckFixture(t, fixture.project, fixture.git)
}

func verifyReviewInventoryPaths(t *testing.T, fixture *bugReviewGateFixture) {
	verifyRootInventory(t, fixture)
	verifyNestedInventoryAndPortableReads(t, fixture)
}

func verifyRootInventory(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	untracked := filepath.Join(fixture.project, "inventory.txt")
	require.NoError(t, os.WriteFile(untracked, []byte("untracked fixture"), 0600))
	expected, err := runner.ReviewSourceInventory(context.Background(), fixture.project)
	require.NoError(t, err)
	require.Equal(t, expected, pythonInventory(t, fixture, true, "."))
	if runtime.GOOS != "windows" {
		require.Equal(t, expected, pythonInventory(t, fixture, false, "."))
	}
}

func verifyNestedInventoryAndPortableReads(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	nestedRuntime := filepath.Join(fixture.project, "nested", ".shark", "runs", "run")
	require.NoError(t, os.MkdirAll(nestedRuntime, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(nestedRuntime, "result"), []byte("runtime"), 0600))
	expected, err := runner.ReviewSourceInventoryForProject(context.Background(), fixture.project, "nested")
	require.NoError(t, err)
	require.Equal(t, expected, pythonInventory(t, fixture, true, "nested"))
	if runtime.GOOS != "windows" {
		require.Equal(t, expected, pythonInventory(t, fixture, false, "nested"))
	}
	require.NoError(t, os.RemoveAll(filepath.Join(fixture.project, "nested")))
	readPortableReviewFile(t, fixture, filepath.Join(fixture.project, "inventory.txt"))
	require.NoError(t, os.Remove(filepath.Join(fixture.project, "inventory.txt")))
}

func pythonInventory(t *testing.T, fixture *bugReviewGateFixture, force bool, relative string) string {
	t.Helper()
	cmd := exec.Command("python3", "-c", "import source_inventory,sys; print(source_inventory.source_inventory(sys.argv[1], sys.argv[2]))", fixture.project, relative)
	cmd.Dir = fixture.project
	cmd.Env = append(os.Environ(), "PYTHONPATH="+fixture.scripts)
	if force {
		cmd.Env = append(cmd.Env, "SHARK_REVIEW_INVENTORY_FORCE=1", "SHARK_REVIEW_INVENTORY_BIN="+fixture.binary)
	}
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
	return strings.TrimSpace(string(data))
}

func readPortableReviewFile(t *testing.T, fixture *bugReviewGateFixture, path string) {
	t.Helper()
	cmd := exec.Command("python3", "-c", "import safe_review_io,sys; sys.stdout.buffer.write(safe_review_io.read_review_file(sys.argv[1], 64))", path)
	cmd.Dir = fixture.project
	cmd.Env = append(os.Environ(), "PYTHONPATH="+fixture.scripts, "SHARK_REVIEW_IO_FORCE=1", "SHARK_REVIEW_INVENTORY_BIN="+fixture.binary)
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
	require.Equal(t, []byte("untracked fixture"), data)
}

func configureReviewAdmissionWorkflow(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	fixture.shark("admin", "install-shark-data")
	path := filepath.Join(fixture.project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	before, tail, ok := strings.Cut(string(data), "  code_review:\n")
	require.True(t, ok)
	block, after, ok := strings.Cut(tail, "  completed:\n")
	require.True(t, ok)
	require.Contains(t, block, "      pass: qa")
	require.Contains(t, block, "      pass: success")
	block = strings.Replace(block, "      pass: qa", "      approved: reviewed", 1)
	block = strings.Replace(block, "      pass: success", "      approved: success", 1)
	insert := "  reviewed:\n    phase: review\n    description: Custom review handoff\n    responsibility: none\n    action: advance_status\n    outcomes:\n      pass: qa\n"
	require.NoError(t, os.WriteFile(path, []byte(before+insert+"  code_review:\n"+block+"  completed:\n"+after), 0600))
}

func preparePlanReviewEvidence(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	fixture.shark("bug", "create", "Admission integration")
	fixture.shark("status", "set", "B001", "plan_review", "--force", "--reason", "fixture setup")
	fixture.shark("claim", "B001", "--session", "fixture-session", "--by", "test")
	fixture.planRel = "docs/plan/bugs/B001.repair-plan.md"
	fixture.plan = []byte("# Plan\nBaseline: " + fixture.baseline + "\nPreserve cost and model behavior.\n")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, fixture.planRel), fixture.plan, 0600))
	commitCC044Files(t, fixture.project, fixture.planRel)
	fixture.planHash = sha256.Sum256(fixture.plan)
	fixture.refs = []map[string]string{{"kind": "bug_repair_plan", "pointer": fixture.planRel, "summary": fmt.Sprintf("sha256:%x", fixture.planHash)}, {"kind": "bug_review_baseline", "pointer": fixture.baseline}}
	attachPlanReviewReport(t, fixture)
	fixture.resultPath = filepath.Join(fixture.project, ".shark", "runs", "fixture-result", "fixture-result.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(fixture.resultPath), 0700))
	writeReviewEnvelope(t, fixture, "pass")
	require.Contains(t, string(fixture.shark("next", "B001")), "gate_result_v1")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "fixture-plan", "--session", "fixture-session")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "fixture-development", "--session", "fixture-session")
	require.Contains(t, string(fixture.shark("next", "B001")), "approved")
}

func attachPlanReviewReport(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	reportRel := "docs/review/B001.plan-review.md"
	report := []byte(fmt.Sprintf("plan_path: %s\nplan_sha256: sha256:%x\nIndependent review approved the plan.\n", fixture.planRel, fixture.planHash))
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(fixture.project, reportRel)), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, reportRel), report, 0600))
	fixture.shark("related-docs", "add", "Plan review", reportRel, "--bug=B001")
	hash := sha256.Sum256(report)
	fixture.refs = append(fixture.refs, map[string]string{"kind": "plan_review_report", "pointer": reportRel, "summary": fmt.Sprintf("sha256:%x", hash)})
}

func writeReviewEnvelope(t *testing.T, fixture *bugReviewGateFixture, outcome string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": outcome, "evidence": fixture.refs, "gate_result": map[string]any{"schema_version": 1, "summary": "fixture pass"}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(fixture.resultPath, data, 0600))
}

type syntheticReviewScope struct {
	CandidateCommit string   `json:"candidate_commit"`
	CandidateTree   string   `json:"candidate_tree"`
	DiffSHA256      string   `json:"diff_sha256"`
	DiffPath        string   `json:"diff_path"`
	ChangedFiles    []string `json:"changed_files"`
}

func createSyntheticReviewReceipt(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	repairReviewCandidate(t, fixture)
	scope, scopeData := captureReviewScope(t, fixture)
	writeSyntheticReviewArtifacts(t, fixture, scope, scopeData)
	appendSyntheticReviewReferences(t, fixture)
}

func repairReviewCandidate(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, "app.txt"), []byte("fixed; cost and model preserved\n"), 0600))
	fixture.git("add", "app.txt")
	fixture.git("commit", "-m", "repair")
	fixture.worker = fixture.project
	if fixture.useWorktree {
		fixture.worker = filepath.Join(t.TempDir(), "worker")
		fixture.git("worktree", "add", "--detach", fixture.worker, "HEAD")
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(fixture.worker, fixture.planRel)), 0700))
		require.NoError(t, os.WriteFile(filepath.Join(fixture.worker, fixture.planRel), fixture.plan, 0600))
	}
	fixture.runGate = func(args ...string) []byte {
		t.Helper()
		if fixture.useWorktree {
			args = append(args, "--workdir", fixture.worker)
		}
		return fixture.shark(args...)
	}
}

func captureReviewScope(t *testing.T, fixture *bugReviewGateFixture) (syntheticReviewScope, []byte) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(fixture.scripts, "get_diff.sh"))
	cmd.Dir = fixture.worker
	cmd.Env = cleanReviewContractEnv("REVIEW_BASE="+fixture.baseline, fmt.Sprintf("REVIEW_PLAN_SHA256=%x", fixture.planHash))
	data, err := cmd.Output()
	require.NoError(t, err)
	var scope syntheticReviewScope
	require.NoError(t, json.Unmarshal(data, &scope))
	return scope, data
}

func writeSyntheticReviewArtifacts(t *testing.T, fixture *bugReviewGateFixture, scope syntheticReviewScope, scopeData []byte) {
	t.Helper()
	fixtureDir := filepath.Join(fixture.worker, ".shark", "runs", "fixture")
	require.NoError(t, os.MkdirAll(fixtureDir, 0700))
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(fixtureDir, name)
		require.NoError(t, os.WriteFile(path, data, 0600))
		return path
	}
	scopePath := write("scope.json", scopeData)
	identity := map[string]string{"commit": scope.CandidateCommit, "tree": scope.CandidateTree, "diff_sha256": scope.DiffSHA256, "repair_plan_sha256": fmt.Sprintf("%x", fixture.planHash)}
	angles, err := json.Marshal(syntheticReviewAngles(scope, identity))
	require.NoError(t, err)
	anglesPath := write("angles.json", angles)
	decisions, err := json.Marshal(map[string]any{"review_contract_version": 2, "candidate_identity": identity, "findings": []any{}})
	require.NoError(t, err)
	decisionsPath := write("decisions.json", decisions)
	bodyPath := write("body.md", []byte("Scope: reviewed all candidate files and callers. Findings: none. Cost and model behavior preserved. VERDICT: PASS\n"))
	reportPath := filepath.Join(fixtureDir, "report.md")
	writeAdaptiveReviewReport(t, fixture, scope, scopePath, anglesPath, decisionsPath, bodyPath, reportPath)
}

func syntheticReviewAngles(scope syntheticReviewScope, identity map[string]string) map[string]any {
	angles := map[string]any{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		angles[name] = map[string]any{"review_contract_version": 2, "candidate_identity": identity, "reviewed_files": scope.ChangedFiles, "findings": []any{}}
	}
	return angles
}

func writeAdaptiveReviewReport(t *testing.T, fixture *bugReviewGateFixture, scope syntheticReviewScope, scopePath, anglesPath, decisionsPath, bodyPath, reportPath string) {
	t.Helper()
	fixture.run("python3", filepath.Join(fixture.scripts, "adaptive_review.py"), "write-report", "--project-root", fixture.worker, "--source-root", fixture.worker, "--body-file", bodyPath, "--review-output-path", reportPath, "--runner-mode", "dispatched-six-angle", "--specialists-completed", "6", "--consolidator-completed", "true", "--fallback-reason", "native Workflow unavailable", "--base-commit", fixture.baseline, "--diff-path", scope.DiffPath, "--scope-file", scopePath, "--angle-results", anglesPath, "--review-decisions", decisionsPath, "--verdict", "PASS")
}

func appendSyntheticReviewReferences(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	reportPath := filepath.Join(fixture.worker, ".shark", "runs", "fixture", "report.md")
	paths := map[string]string{"bug_review_scope": reportPath + ".scope.json", "bug_review_report": reportPath, "bug_review_angles": filepath.Join(fixture.worker, ".shark", "runs", "fixture", "angles.json"), "bug_review_decisions": reportPath + ".decisions.json"}
	for kind, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		rel, err := filepath.Rel(fixture.worker, path)
		require.NoError(t, err)
		hash := sha256.Sum256(data)
		fixture.refs = append(fixture.refs, map[string]string{"kind": kind, "pointer": rel, "summary": fmt.Sprintf("sha256:%x", hash)})
	}
}

func applyReviewAndVerifyQA(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	writeReviewEnvelope(t, fixture, "approved")
	fixture.runGate("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "fixture-review", "--session", "fixture-session")
	fixture.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	verifyStaleReviewIsRejected(t, fixture)
	fixture.runGate("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "fixture-qa", "--session", "fixture-session")
	assertCompletedReviewHistory(t, fixture)
}

func verifyStaleReviewIsRejected(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	writeReviewEnvelope(t, fixture, "pass")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.worker, "app.txt"), []byte("stale\n"), 0600))
	args := []string{"run", "B001", "--apply-result", fixture.resultPath, "--run-id", "fixture-stale", "--session", "fixture-session", "--db", fixture.dbPath, "--json"}
	if fixture.useWorktree {
		args = append(args, "--workdir", fixture.worker)
	}
	cmd := exec.Command(fixture.binary, args...)
	cmd.Dir = fixture.project
	output, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(output), "candidate worktree changed")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.worker, "app.txt"), []byte("fixed; cost and model preserved\n"), 0600))
}

func assertCompletedReviewHistory(t *testing.T, fixture *bugReviewGateFixture) {
	t.Helper()
	var result struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(fixture.shark("get", "B001"), &result))
	require.Equal(t, "completed", result.Status)
	history := string(fixture.shark("history", "B001"))
	require.Contains(t, history, "run fixture-plan operation")
	require.Contains(t, history, "outcome approved run fixture-review operation")
	require.Contains(t, history, "run fixture-qa operation")
}
