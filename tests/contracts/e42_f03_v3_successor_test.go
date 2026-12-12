package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC001UncapturedV3FailureCannotFundNewCredit(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, f.project, "other.go")
	priorCommit := tc009Git(t, f.project, nil, "rev-parse", "HEAD")
	priorTree := tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	writeTC001ReviewResult(t, f, "fail", true)
	tc003PreservePredecessor(t, f)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "v3-predecessor", "--session", "fixture-session")
	dir, err := gaterun.RunDir(f.project, "v3-predecessor")
	require.NoError(t, err)
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	commitCC044Files(t, f.project, "candidate.go")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "v3-development", "--session", "fixture-session")
	tc003WriteSuccessor(t, f, priorCommit, priorTree, "v3-predecessor", state.OperationDigest, 2)
	tc003RejectSuccessor(t, f, "uncaptured-successor", "capture")
}

func tc003RejectSuccessor(t *testing.T, f *bugPlanApprovalFixture, run, want string) {
	t.Helper()
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", run, "--session", "fixture-session", "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	data, err := cmd.CombinedOutput()
	require.Error(t, err, string(data))
	require.Contains(t, strings.ToLower(string(data)), want)
}

func tc003PreservePredecessor(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	for _, item := range env["evidence"].([]any) {
		ref := item.(map[string]any)
		kind := ref["kind"].(string)
		if kind != "bug_review_scope" && kind != "bug_review_angles" && kind != "bug_review_decisions" && kind != "bug_review_report" {
			continue
		}
		old := filepath.Join(f.project, ref["pointer"].(string))
		contents, err := os.ReadFile(old)
		require.NoError(t, err)
		newRel := filepath.Join(".shark", "predecessor-"+filepath.Base(old))
		require.NoError(t, os.WriteFile(filepath.Join(f.project, newRel), contents, 0600))
		ref["pointer"] = filepath.ToSlash(newRel)
	}
	data, err = json.Marshal(env)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
}

func tc003WriteSuccessor(t *testing.T, f *bugPlanApprovalFixture, prior, tree, priorRun, digest string, version int) {
	t.Helper()
	writeTC001ReviewResult(t, f, "pass")
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	refs := env["evidence"].([]any)
	scopeRef, angleRef, reportRef := tc003Ref(t, refs, "bug_review_scope"), tc003Ref(t, refs, "bug_review_angles"), tc003Ref(t, refs, "bug_review_report")
	scopePath := filepath.Join(f.project, scopeRef["pointer"].(string))
	anglePath := filepath.Join(f.project, angleRef["pointer"].(string))
	reportPath := filepath.Join(f.project, reportRef["pointer"].(string))
	scope, angles := tc003ReadJSON(t, scopePath), tc003ReadJSON(t, anglePath)
	current := scope["candidate_commit"].(string)
	diff := tc001GitBytes(t, f.project, "diff", "--no-ext-diff", "--binary", prior, current)
	scope["successor_delta"] = map[string]any{"predecessor_commit": prior, "predecessor_tree": tree, "changed_files": []string{"candidate.go"}, "diff_sha256": fmt.Sprintf("%x", sha256.Sum256(diff))}
	unit := map[string]any{"version": version, "path": "other.go", "obligation": "file_local", "inputs": []string{}, "dynamic_lookup": false, "predecessor_commit": prior, "predecessor_run_id": priorRun, "predecessor_operation_digest": digest}
	for _, value := range angles {
		angle := value.(map[string]any)
		files := []string{}
		for _, name := range angle["reviewed_files"].([]any) {
			if name != "other.go" {
				files = append(files, name.(string))
			}
		}
		angle["reviewed_files"], angle["carried_units"], angle["cross_file_fresh"] = files, []any{unit}, true
	}
	scopeBytes, _ := json.Marshal(scope)
	angleBytes, _ := json.Marshal(angles)
	scopeHash := tc003WriteArtifact(t, scopePath, scopeBytes, scopeRef)
	angleHash := tc003WriteArtifact(t, anglePath, angleBytes, angleRef)
	report, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	text := regexp.MustCompile(`(\*\*Retained scope SHA-256:\*\* `+"`"+`)[0-9a-f]{64}`).ReplaceAllString(string(report), "${1}"+scopeHash)
	text = regexp.MustCompile(`(\*\*Angle results SHA-256:\*\* `+"`"+`)[0-9a-f]{64}`).ReplaceAllString(text, "${1}"+angleHash)
	tc003WriteArtifact(t, reportPath, []byte(text), reportRef)
	data, err = json.Marshal(env)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
}

func TestTC001V1PassStillCarriesThroughRealAdmission(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	tc003ConfigureSuccessfulQAReturn(t, f)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, f.project, "other.go")
	prior := tc009Git(t, f.project, nil, "rev-parse", "HEAD")
	tree := tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	writeTC001ReviewResult(t, f, "pass")
	tc003PreservePredecessor(t, f)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "v1-predecessor", "--session", "fixture-session")
	dir, err := gaterun.RunDir(f.project, "v1-predecessor")
	require.NoError(t, err)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "qa-return", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	commitCC044Files(t, f.project, "candidate.go")
	tc003WriteSuccessor(t, f, prior, tree, "v1-predecessor", state.OperationDigest, 1)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "v1-valid-successor", "--session", "fixture-session")
}

func tc003ConfigureSuccessfulQAReturn(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	path := filepath.Join(f.project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	before, tail, ok := strings.Cut(string(data), "  qa:\n")
	require.True(t, ok)
	block, after, ok := strings.Cut(tail, "  repair_plan:\n")
	require.True(t, ok)
	require.Contains(t, block, "      pass: completed")
	block = strings.Replace(block, "      pass: completed", "      pass: code_review", 1)
	block = strings.Replace(block, "      review_code: route_rework\n", "", 1)
	block = strings.Replace(block, "      review_code: code_review\n", "", 1)
	require.NoError(t, os.WriteFile(path, []byte(before+"  qa:\n"+block+"  repair_plan:\n"+after), 0600))
}
