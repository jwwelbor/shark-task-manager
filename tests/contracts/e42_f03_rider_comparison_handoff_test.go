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

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/stretchr/testify/require"
)

func TestRiderFullFreshSuccessorComparisonHandoff(t *testing.T) {
	t.Parallel()
	for _, multi := range []bool{false, true} {
		name := "single-predecessor"
		if multi {
			name = "multi-anchor"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, wantPrimary, wantAdditional := setupRiderHandoffScenario(t, multi)
			var nextResp struct {
				Status            string   `json:"status"`
				Prompt            string   `json:"prompt"`
				Predecessor       string   `json:"review_predecessor_commit"`
				AdditionalPredecs []string `json:"review_additional_predecessor_commits"`
			}
			require.NoError(t, json.Unmarshal(x.f.shark("next", "B001", "--json"), &nextResp))
			require.Equal(t, "code_review", nextResp.Status)
			require.Equal(t, wantPrimary, nextResp.Predecessor)
			require.Equal(t, wantAdditional, nextResp.AdditionalPredecs)
			require.Contains(t, nextResp.Prompt, "REVIEW_PREDECESSOR_COMMIT="+wantPrimary)
			if multi {
				require.Contains(t, nextResp.Prompt, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="+strings.Join(wantAdditional, ","))
			}
			assertRiderHandoffNegativeAndPositive(t, x, multi, nextResp.Predecessor, nextResp.AdditionalPredecs)
		})
	}
}

func setupRiderHandoffScenario(t *testing.T, multi bool) (*tc004Lifecycle, string, []string) {
	t.Helper()
	x := setupUnlinkedSuccessorLifecycle(t)
	if !multi {
		wantPrimary := seedUncapturedComparisonPartition(t, x, "uncaptured-scoped-fail")
		prepareRenameAndRestoreCandidate(t, x, "host-fresh")
		commitCC044Files(t, x.f.project, "candidate.go", "moved_temp.go", "pre_temp.go", "restored.go")
		return x, wantPrimary, nil
	}
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go")
	first, _ := x.run(t, "anchor-one", "fail", nil)
	wantPrimary := first.CandidateCommit
	x.develop(t, "after-one")

	prepareRenameAndRestoreCandidate(t, x, "middle")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "middle_only.go"), []byte("package p\nfunc middleOnly() {}\n"), 0600))
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go", "moved_temp.go", "middle_only.go")
	wantAdditional := []string{tc009Git(t, x.f.project, nil, "rev-parse", "HEAD")}
	applyUncapturedReviewResult(t, x, "anchor-two", "fail", true)
	x.develop(t, "after-two")

	require.NoError(t, os.Remove(filepath.Join(x.f.project, "middle_only.go")))
	commitCC044Files(t, x.f.project, "middle_only.go")
	return x, wantPrimary, wantAdditional
}

func assertRiderHandoffNegativeAndPositive(t *testing.T, x *tc004Lifecycle, multi bool, pred string, additional []string) {
	t.Helper()
	const session = "rider-host-handoff"
	x.f.shark("claim", "B001", "--session", session, "--by", "test")

	runRiderHostReviewWriter(t, x, "", nil, "", x.f.resultPath, "missing-comp")
	missingOut, err := applyResultCmd(x, "rider-missing-comp", session)
	require.Error(t, err, missingOut)
	require.Contains(t, missingOut, "missing required predecessor comparison")

	omittedPath := "pre_temp.go"
	if multi {
		omittedPath = "middle_only.go"
	}
	forged := runRiderHostReviewWriter(t, x, pred, additional, omittedPath, x.f.resultPath, "omit-path")
	require.NotEmpty(t, forged)
	out, applyErr := applyResultCmd(x, "rider-omit-path", session)
	require.Error(t, applyErr, out)
	require.Contains(t, out, omittedPath)

	runRiderHostReviewWriter(t, x, pred, additional, "", x.f.resultPath, "valid-full-fresh")
	out, applyErr = applyResultCmd(x, "rider-valid", session)
	require.NoError(t, applyErr, out)
	var applied struct {
		ToStatus     string `json:"to_status"`
		Transitioned bool   `json:"transitioned"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &applied))
	require.Equal(t, "qa", applied.ToStatus)
	require.True(t, applied.Transitioned)

	_ = x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", "rider-valid-qa", "--session", session)
	x.f.shark("release", "B001", "--session", session)
	var finalBug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(x.f.shark("get", "B001", "--json"), &finalBug))
	require.Equal(t, "completed", finalBug.Status)
}

func TestRiderNestedProjectComparisonHandoff(t *testing.T) {
	t.Parallel()
	x, wantPred := setupNestedRiderHandoffScenario(t)
	var nextResp struct {
		Status      string `json:"status"`
		Prompt      string `json:"prompt"`
		Predecessor string `json:"review_predecessor_commit"`
	}
	require.NoError(t, json.Unmarshal(x.f.shark("next", "B001", "--json"), &nextResp))
	require.Equal(t, "code_review", nextResp.Status)
	require.Equal(t, wantPred, nextResp.Predecessor)
	require.Contains(t, nextResp.Prompt, "REVIEW_PREDECESSOR_COMMIT="+wantPred)

	const session = "rider-nested-handoff"
	x.f.shark("claim", "B001", "--session", session, "--by", "test")
	runRiderHostReviewWriter(t, x, wantPred, nil, "nested/project/pre_temp.go", x.f.resultPath, "nested-omit")
	omitOut, err := applyResultCmd(x, "rider-nested-omit", session)
	require.Error(t, err, omitOut)
	require.Contains(t, omitOut, "nested/project/pre_temp.go")

	runRiderHostReviewWriter(t, x, wantPred, nil, "", x.f.resultPath, "nested-valid")
	validOut, err := applyResultCmd(x, "rider-nested-valid", session)
	require.NoError(t, err, validOut)
	_ = x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", "rider-nested-qa", "--session", session)
	x.f.shark("release", "B001", "--session", session)
	require.Contains(t, string(x.f.shark("get", "B001")), `"status": "completed"`)
}

func setupNestedRiderHandoffScenario(t *testing.T) (*tc004Lifecycle, string) {
	t.Helper()
	repo, dbName := t.TempDir(), "fixture.db"
	project := filepath.Join(repo, "nested", "project")
	require.NoError(t, os.MkdirAll(project, 0700))
	tc009Git(t, repo, nil, "init", "-b", "main")
	tc009Git(t, repo, nil, "config", "user.name", "Test")
	tc009Git(t, repo, nil, "config", "user.email", "test@example.invalid")
	git := func(args ...string) string { return tc009Git(t, project, nil, args...) }
	baseline := commitFileCheckFixture(t, project, git)
	f := &bugPlanApprovalFixture{binary: b091Binary(t), project: project, dbPath: filepath.Join(project, dbName), baseline: baseline}
	f.shark = func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(f.binary, append(args, "--db", f.dbPath, "--json")...)
		cmd.Dir = project
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return out
	}
	f.shark("admin", "init", "--non-interactive")
	f.shark("admin", "install-shark-data")
	cfgPath := filepath.Join(project, "shark-data", "workflow", "bug.yaml")
	cfgData, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	writeCustomPlanReviewRoute(t, cfgPath, cfgData)
	f.shark("bug", "create", "Nested comparison")
	f.shark("status", "set", "B001", "plan_review", "--force", "--reason", "fixture setup")
	return finishNestedRiderSeed(t, repo, project, f)
}

func finishNestedRiderSeed(t *testing.T, repo, project string, f *bugPlanApprovalFixture) (*tc004Lifecycle, string) {
	t.Helper()
	fdb, err := db.InitDB(f.dbPath)
	require.NoError(t, err)
	_, err = fdb.Exec("UPDATE bugs SET status = ? WHERE key = ?", "plan_review_old", "B001")
	require.NoError(t, err)
	require.NoError(t, fdb.Close())
	f.shark("claim", "B001", "--session", "fixture-session", "--by", "test")
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "nested-plan", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	setTC001CodeReview(t, f)
	tc004PauseWorkflow(t, f)
	excludeFile, err := os.OpenFile(filepath.Join(repo, ".git", "info", "exclude"), os.O_WRONLY|os.O_APPEND, 0600)
	require.NoError(t, err)
	_, err = excludeFile.WriteString("\n.shark/\n.sharkconfig.json\nshark-data/\nfixture.db*\nshark.log\nresult.json\nnested/project/docs/review/\nnested/project/docs/plan/bugs/B001.md\n")
	require.NoError(t, err)
	require.NoError(t, excludeFile.Close())
	f.shark("release", "B001", "--session", "fixture-session")
	return applyNestedSeedRound(t, repo, project, f)
}

func applyNestedSeedRound(t *testing.T, repo, project string, f *bugPlanApprovalFixture) (*tc004Lifecycle, string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(project, "candidate.go"), []byte("package p\n// cand\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(project, "pre_temp.go"), []byte("package p\n// pre 1\n// pre 2\nfunc pre() {}\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(project, "restored.go"), []byte("package p\nfunc restored() {}\n"), 0600))
	commitCC044Files(t, project, "candidate.go", "pre_temp.go", "restored.go")
	seedCommit := tc009Git(t, repo, nil, "rev-parse", "HEAD")

	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	x := &tc004Lifecycle{f: f, skill: skill}
	session := "nested-seed-session"
	f.shark("claim", "B001", "--session", session, "--by", "test")
	runRiderHostReviewWriter(t, x, "", nil, "", f.resultPath, "nested-seed")
	var envDoc struct {
		Kind               string `json:"kind"`
		RecommendedOutcome string `json:"recommended_outcome"`
		Evidence           []any  `json:"evidence"`
		GateResult         any    `json:"gate_result"`
	}
	envBytes, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(envBytes, &envDoc))
	envDoc.RecommendedOutcome = "fail"
	failBytes, err := json.Marshal(envDoc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, failBytes, 0600))
	out, err := applyResultCmd(x, "nested-seed-fail", session)
	require.NoError(t, err, out)
	require.Contains(t, out, `"to_status": "development"`, out)
	f.shark("release", "B001", "--session", session)
	_, repoSharkErr := os.Stat(filepath.Join(repo, ".shark"))
	require.ErrorIs(t, repoSharkErr, os.ErrNotExist)
	tc009Git(t, project, nil, "mv", "pre_temp.go", "moved_temp.go")
	tc009Git(t, project, nil, "rm", "--", "restored.go")
	tc009Git(t, project, nil, "commit", "-m", "nested successor delta")
	f.shark("claim", "B001", "--session", "nested-dev-session", "--by", "test")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "nested-dev-pass", "--session", "nested-dev-session")
	f.shark("release", "B001", "--session", "nested-dev-session")
	return x, seedCommit
}

func applyResultCmd(x *tc004Lifecycle, runID, session string) (string, error) {
	cmd := exec.Command(x.f.binary, "run", "B001", "--apply-result", x.f.resultPath, "--run-id", runID, "--session", session, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func runRiderHostReviewWriter(t *testing.T, x *tc004Lifecycle, pred string, additional []string, omitPath, resultPath, tag string) string {
	t.Helper()
	runDir := filepath.Join(x.f.project, ".shark", "rider-host-"+tag)
	require.NoError(t, os.MkdirAll(runDir, 0750))
	repoRoot := strings.TrimSpace(tc009Git(t, x.f.project, nil, "rev-parse", "--show-toplevel"))
	planBytes, err := os.ReadFile(filepath.Join(x.f.project, x.f.planRel))
	require.NoError(t, err)
	planDigest := fmt.Sprintf("%x", sha256.Sum256(planBytes))
	cmd := exec.Command("bash", filepath.Join(x.skill, "scripts", "get_diff.sh"))
	cmd.Dir = repoRoot
	cmd.Env = append(cleanComparisonEnv(x.f.baseline, planDigest, pred, additional), "REVIEW_SHARK_PROJECT_ROOT="+x.f.project)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	scopeBytes, err := cmd.Output()
	if err != nil {
		st := tc009Git(t, repoRoot, nil, "status", "--porcelain=v1", "--untracked-files=all")
		require.NoError(t, err, "stderr=%s status=%s", stderr.String(), st)
	}
	scopePath := filepath.Join(runDir, "scope.json")
	require.NoError(t, os.WriteFile(scopePath, scopeBytes, 0600))
	return finishRiderHostReport(t, x, runDir, repoRoot, scopePath, scopeBytes, planDigest, omitPath, resultPath)
}

func finishRiderHostReport(t *testing.T, x *tc004Lifecycle, runDir, repoRoot, scopePath string, scopeBytes []byte, planDigest, omitPath, resultPath string) string {
	t.Helper()
	identity, diffPath, paths := parseHostScopeSummary(t, scopeBytes)
	reviewed := dedupeOmitPaths(paths, "")
	fullPacket := map[string]any{"review_contract_version": 3, "candidate_identity": identity, "reviewed_files": reviewed, "findings": []any{}}
	fullAngles := map[string]any{}
	for _, a := range []string{"a", "b", "c", "d", "e", "f"} {
		fullAngles[a] = map[string]any{"review_contract_version": 3, "candidate_identity": identity, "reviewed_files": reviewed, "findings": []any{}}
	}
	if strings.Contains(runDir, "seed") {
		f1 := map[string]any{"file": "nested/project/candidate.go", "line": 1, "severity": "blocker", "rule": "BUG", "summary": "bug", "diagnosis": "bad", "impact": "fail", "evidence": "seen", "related_files": []string{"nested/project/pre_temp.go"}}
		fullAngles["a"].(map[string]any)["findings"] = []any{f1}
		fullPacket["findings"] = []any{map[string]any{"origin": "a", "finding_id": "F-1", "disposition": "open", "reason": "confirmed", "file": "nested/project/candidate.go", "line": 1, "severity": "blocker", "rule": "BUG", "summary": "bug", "diagnosis": "bad", "impact": "fail", "evidence": "seen", "related_files": []string{"nested/project/pre_temp.go"}}}
	}
	anglesPath, decisionsPath, bodyPath, reportPath := filepath.Join(runDir, "angles.json"), filepath.Join(runDir, "decisions.json"), filepath.Join(runDir, "body.md"), filepath.Join(runDir, "report.md")
	anglesBytes, err := json.Marshal(fullAngles)
	require.NoError(t, err)
	decisionsBytes, err := json.Marshal(fullPacket)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(anglesPath, anglesBytes, 0600))
	require.NoError(t, os.WriteFile(decisionsPath, decisionsBytes, 0600))
	verdict, bodyLine := "PASS", "Scope: all assigned candidate paths and their related callers were inspected. Findings: no defects were found in this complete review. VERDICT: PASS\n"
	if strings.Contains(runDir, "seed") {
		verdict = "FAIL"
		bodyLine = "Scope: all assigned candidate paths and their related callers were inspected. Findings: F-1 confirmed blocker in nested/project/candidate.go. VERDICT: FAIL\n"
	}
	require.NoError(t, os.WriteFile(bodyPath, []byte(bodyLine), 0600))
	writer := exec.Command("python3", filepath.Join(x.skill, "scripts", "adaptive_review.py"), "write-report",
		"--scope-file", scopePath, "--base-commit", x.f.baseline, "--diff-path", diffPath,
		"--angle-results", anglesPath, "--review-decisions", decisionsPath, "--body-file", bodyPath,
		"--review-output-path", reportPath, "--runner-mode", "dispatched-six-angle",
		"--specialists-completed", "6", "--consolidator-completed", "true",
		"--fallback-reason", "native Workflow unavailable", "--verdict", verdict,
		"--project-root", repoRoot, "--source-root", repoRoot, "--shark-project-root", x.f.project)
	writerOut, writerErr := writer.CombinedOutput()
	require.NoError(t, writerErr, string(writerOut))
	if omitPath != "" {
		tamperOmittedReportPaths(t, reportPath, identity, paths, omitPath)
	}
	return writeHostGateEnvelope(t, x, reportPath, planDigest, resultPath)
}

func tamperOmittedReportPaths(t *testing.T, reportPath string, identity map[string]string, paths []string, omitPath string) {
	t.Helper()
	omittedPacket := map[string]any{"review_contract_version": 3, "candidate_identity": identity, "reviewed_files": dedupeOmitPaths(paths, omitPath), "findings": []any{}}
	omittedAngles := map[string]any{}
	for _, a := range []string{"a", "b", "c", "d", "e", "f"} {
		omittedAngles[a] = omittedPacket
	}
	omittedAnglesBytes, err := json.Marshal(omittedAngles)
	require.NoError(t, err)
	omittedDecisionsBytes, err := json.Marshal(omittedPacket)
	require.NoError(t, err)
	origAngles, err := os.ReadFile(reportPath + ".angles.json")
	require.NoError(t, err)
	origDecisions, err := os.ReadFile(reportPath + ".decisions.json")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(reportPath+".angles.json", omittedAnglesBytes, 0600))
	require.NoError(t, os.WriteFile(reportPath+".decisions.json", omittedDecisionsBytes, 0600))
	reportBytes, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	oldA, newA := fmt.Sprintf("%x", sha256.Sum256(origAngles)), fmt.Sprintf("%x", sha256.Sum256(omittedAnglesBytes))
	oldD, newD := fmt.Sprintf("%x", sha256.Sum256(origDecisions)), fmt.Sprintf("%x", sha256.Sum256(omittedDecisionsBytes))
	updated := strings.ReplaceAll(strings.ReplaceAll(string(reportBytes), oldA, newA), oldD, newD)
	require.NoError(t, os.WriteFile(reportPath, []byte(updated), 0600))
}

func parseHostScopeSummary(t *testing.T, scopeBytes []byte) (map[string]string, string, []string) {
	t.Helper()
	var scope struct {
		CandidateCommit string   `json:"candidate_commit"`
		CandidateTree   string   `json:"candidate_tree"`
		DiffSHA256      string   `json:"diff_sha256"`
		DiffPath        string   `json:"diff_path"`
		PlanSHA256      string   `json:"repair_plan_sha256"`
		ChangedFiles    []string `json:"changed_files"`
		SuccessorDelta  *struct {
			ChangedFiles []string `json:"changed_files"`
			Additional   []struct {
				ChangedFiles []string `json:"changed_files"`
			} `json:"additional_predecessors"`
		} `json:"successor_delta"`
	}
	require.NoError(t, json.Unmarshal(scopeBytes, &scope))
	paths := append([]string{}, scope.ChangedFiles...)
	if scope.SuccessorDelta != nil {
		paths = append(paths, scope.SuccessorDelta.ChangedFiles...)
		for _, extra := range scope.SuccessorDelta.Additional {
			paths = append(paths, extra.ChangedFiles...)
		}
	}
	identity := map[string]string{
		"commit": scope.CandidateCommit, "tree": scope.CandidateTree,
		"diff_sha256": scope.DiffSHA256, "repair_plan_sha256": scope.PlanSHA256,
	}
	return identity, scope.DiffPath, paths
}

func cleanComparisonEnv(base, planDigest, pred string, additional []string) []string {
	var env []string
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "REVIEW_SOURCE_METADATA=") || strings.HasPrefix(item, "REVIEW_PREDECESSOR_COMMIT=") || strings.HasPrefix(item, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=") {
			continue
		}
		env = append(env, item)
	}
	env = append(env, "REVIEW_BASE="+base, "REVIEW_PLAN_SHA256="+planDigest)
	if pred != "" {
		env = append(env, "REVIEW_PREDECESSOR_COMMIT="+pred)
	}
	if len(additional) > 0 {
		env = append(env, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="+strings.Join(additional, ","))
	}
	return env
}

func dedupeOmitPaths(paths []string, omit string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if p == omit || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func writeHostGateEnvelope(t *testing.T, x *tc004Lifecycle, reportPath, planDigest, dest string) string {
	t.Helper()
	rel := func(p string) string {
		r, err := filepath.Rel(x.f.project, p)
		require.NoError(t, err)
		return filepath.ToSlash(r)
	}
	hashBytes := func(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }
	readRelRef := func(kind, p string) map[string]string {
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		return map[string]string{"kind": kind, "pointer": rel(p), "summary": hashBytes(b)}
	}
	refs := []map[string]string{
		{"kind": "bug_repair_plan", "pointer": x.f.planRel, "summary": "sha256:" + planDigest},
		{"kind": "bug_review_baseline", "pointer": x.f.baseline},
		readRelRef("bug_review_scope", reportPath+".scope.json"),
		readRelRef("bug_review_report", reportPath),
		readRelRef("bug_review_angles", reportPath+".angles.json"),
		readRelRef("bug_review_decisions", reportPath+".decisions.json"),
	}
	envelope, err := json.Marshal(map[string]any{
		"kind": "final", "recommended_outcome": "pass", "evidence": refs,
		"gate_result": map[string]any{"schema_version": 1, "summary": "Complete full-fresh review"},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(dest, envelope, 0600))
	return dest
}
