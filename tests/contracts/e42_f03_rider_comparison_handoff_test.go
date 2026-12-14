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
	planBytes, err := os.ReadFile(filepath.Join(x.f.project, x.f.planRel))
	require.NoError(t, err)
	planDigest := fmt.Sprintf("%x", sha256.Sum256(planBytes))
	cmd := exec.Command("bash", filepath.Join(x.skill, "scripts", "get_diff.sh"))
	cmd.Dir = x.f.project
	cmd.Env = cleanComparisonEnv(x.f.baseline, planDigest, pred, additional)
	scopeBytes, err := cmd.Output()
	require.NoError(t, err)
	scopePath := filepath.Join(runDir, "scope.json")
	require.NoError(t, os.WriteFile(scopePath, scopeBytes, 0600))
	return finishRiderHostReport(t, x, runDir, scopePath, scopeBytes, planDigest, omitPath, resultPath)
}

func finishRiderHostReport(t *testing.T, x *tc004Lifecycle, runDir, scopePath string, scopeBytes []byte, planDigest, omitPath, resultPath string) string {
	t.Helper()
	identity, diffPath, paths := parseHostScopeSummary(t, scopeBytes)
	fullPacket := map[string]any{"review_contract_version": 3, "candidate_identity": identity, "reviewed_files": dedupeOmitPaths(paths, ""), "findings": []any{}}
	fullAngles := map[string]any{}
	for _, a := range []string{"a", "b", "c", "d", "e", "f"} {
		fullAngles[a] = fullPacket
	}
	anglesPath, decisionsPath, bodyPath, reportPath := filepath.Join(runDir, "angles.json"), filepath.Join(runDir, "decisions.json"), filepath.Join(runDir, "body.md"), filepath.Join(runDir, "report.md")
	anglesBytes, err := json.Marshal(fullAngles)
	require.NoError(t, err)
	decisionsBytes, err := json.Marshal(fullPacket)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(anglesPath, anglesBytes, 0600))
	require.NoError(t, os.WriteFile(decisionsPath, decisionsBytes, 0600))
	require.NoError(t, os.WriteFile(bodyPath, []byte("Scope: all assigned candidate paths and their related callers were inspected. Findings: no defects were found in this complete review. VERDICT: PASS\n"), 0600))
	writer := exec.Command("python3", filepath.Join(x.skill, "scripts", "adaptive_review.py"), "write-report",
		"--scope-file", scopePath, "--base-commit", x.f.baseline, "--diff-path", diffPath,
		"--angle-results", anglesPath, "--review-decisions", decisionsPath, "--body-file", bodyPath,
		"--review-output-path", reportPath, "--runner-mode", "dispatched-six-angle",
		"--specialists-completed", "6", "--consolidator-completed", "true",
		"--fallback-reason", "native Workflow unavailable", "--verdict", "PASS",
		"--project-root", x.f.project, "--source-root", x.f.project)
	writerOut, writerErr := writer.CombinedOutput()
	require.NoError(t, writerErr, string(writerOut))
	if omitPath != "" {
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
		oldA := fmt.Sprintf("%x", sha256.Sum256(origAngles))
		newA := fmt.Sprintf("%x", sha256.Sum256(omittedAnglesBytes))
		oldD := fmt.Sprintf("%x", sha256.Sum256(origDecisions))
		newD := fmt.Sprintf("%x", sha256.Sum256(omittedDecisionsBytes))
		updated := strings.ReplaceAll(strings.ReplaceAll(string(reportBytes), oldA, newA), oldD, newD)
		require.NoError(t, os.WriteFile(reportPath, []byte(updated), 0600))
	}
	return writeHostGateEnvelope(t, x, reportPath, planDigest, resultPath)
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
