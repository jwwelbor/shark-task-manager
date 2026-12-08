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

func TestTC001V3IncompleteAndMismatchedReviewsRouteWithoutCredit(t *testing.T) {
	for _, mode := range []string{"missing-angle", "early-stop", "single-reviewer", "empty-version", "unknown-version", "candidate-swap", "plan-swap", "missing-angles", "corrupt-angles"} {
		t.Run(mode, func(t *testing.T) {
			f := prepareTC001CompleteReview(t)
			writeTC001ReviewResult(t, f, "fail", true)
			tc003MutateGateEvidence(t, f, mode)
			run := "v3-negative-" + mode
			out := f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", run, "--session", "fixture-session")
			var applied struct {
				ToStatus string `json:"to_status"`
			}
			require.NoError(t, json.Unmarshal(out, &applied))
			require.Equal(t, "development", applied.ToStatus)
			dir, err := gaterun.RunDir(f.project, run)
			require.NoError(t, err)
			_, exists, err := gaterun.ReadReviewCoverage(dir)
			require.NoError(t, err)
			require.False(t, exists)
		})
	}
}

func tc003MutateGateEvidence(t *testing.T, f *bugPlanApprovalFixture, mode string) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(data, &envelope))
	refs := envelope["evidence"].([]any)
	angleRef := tc003Ref(t, refs, "bug_review_angles")
	decisionRef := tc003Ref(t, refs, "bug_review_decisions")
	reportRef := tc003Ref(t, refs, "bug_review_report")
	anglePath := filepath.Join(f.project, angleRef["pointer"].(string))
	decisionPath := filepath.Join(f.project, decisionRef["pointer"].(string))
	reportPath := filepath.Join(f.project, reportRef["pointer"].(string))
	angles := tc003ReadJSON(t, anglePath)
	decisions := tc003ReadJSON(t, decisionPath)
	report, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	report = tc003MutatePackets(mode, angles, decisions, report)
	angleData, _ := json.Marshal(angles)
	decisionData, _ := json.Marshal(decisions)
	angleHash := tc003WriteArtifact(t, anglePath, angleData, angleRef)
	decisionHash := tc003WriteArtifact(t, decisionPath, decisionData, decisionRef)
	text := regexp.MustCompile(`(\*\*Angle results SHA-256:\*\* `+"`"+`)[0-9a-f]{64}`).ReplaceAllString(string(report), "${1}"+angleHash)
	text = regexp.MustCompile(`(\*\*Review decisions SHA-256:\*\* `+"`"+`)[0-9a-f]{64}`).ReplaceAllString(text, "${1}"+decisionHash)
	tc003WriteArtifact(t, reportPath, []byte(text), reportRef)
	data, err = json.Marshal(envelope)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
	if mode == "missing-angles" {
		require.NoError(t, os.Remove(anglePath))
	}
	if mode == "corrupt-angles" {
		require.NoError(t, os.WriteFile(anglePath, []byte("{"), 0600))
	}
}

func tc003MutatePackets(mode string, angles, decisions map[string]any, report []byte) []byte {
	switch mode {
	case "missing-angle":
		delete(angles, "f")
	case "early-stop":
		report = []byte(strings.Replace(string(report), "specialists_completed=6", "specialists_completed=5", 1))
	case "single-reviewer":
		report = []byte(strings.Replace(string(report), "runner_mode=canonical-six-angle", "runner_mode=adversarial-cli", 1))
	case "empty-version":
		for _, item := range angles {
			delete(item.(map[string]any), "review_contract_version")
		}
		delete(decisions, "review_contract_version")
	case "unknown-version":
		for _, item := range angles {
			item.(map[string]any)["review_contract_version"] = 99
		}
		decisions["review_contract_version"] = 99
	case "candidate-swap":
		angles["a"].(map[string]any)["candidate_identity"].(map[string]any)["commit"] = strings.Repeat("a", 40)
	case "plan-swap":
		decisions["candidate_identity"].(map[string]any)["repair_plan_sha256"] = strings.Repeat("a", 64)
	}
	return report
}

func tc003Ref(t *testing.T, refs []any, kind string) map[string]any {
	t.Helper()
	for _, item := range refs {
		ref := item.(map[string]any)
		if ref["kind"] == kind {
			return ref
		}
	}
	t.Fatalf("missing %s", kind)
	return nil
}
func tc003ReadJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var packet map[string]any
	require.NoError(t, json.Unmarshal(data, &packet))
	return packet
}
func tc003WriteArtifact(t *testing.T, path string, data []byte, ref map[string]any) string {
	t.Helper()
	require.NoError(t, os.WriteFile(path, data, 0600))
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	ref["summary"] = "sha256:" + hash
	return hash
}

func TestTC001V3WrongRunEntityOrDigestCannotEarnCredit(t *testing.T) {
	for _, mode := range []string{"run", "entity", "digest"} {
		t.Run(mode, func(t *testing.T) {
			f := prepareTC001CompleteReview(t)
			writeTC001ReviewResult(t, f, "fail", true)
			run := "v3-bound-" + mode
			dir, err := gaterun.RunDir(f.project, run)
			require.NoError(t, err)
			data, err := os.ReadFile(f.resultPath)
			require.NoError(t, err)
			digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", data)
			require.NoError(t, err)
			identity := gaterun.RunIdentity{RunID: run, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest}
			if mode == "digest" {
				identity.OperationDigest = strings.Repeat("0", 64)
			}
			if mode == "run" {
				identity.RunID = "other-run"
			}
			if mode == "entity" {
				identity.EntityKey = "B002"
			}
			_, err = gaterun.CreateIdentity(dir, identity)
			require.NoError(t, err)
			cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", run, "--session", "fixture-session", "--db", f.dbPath, "--json")
			cmd.Dir = f.project
			output, err := cmd.CombinedOutput()
			require.Error(t, err, string(output))
			require.Contains(t, strings.ToLower(string(output)), "identity")
			_, exists, err := gaterun.ReadReviewCoverage(dir)
			require.NoError(t, err)
			require.False(t, exists)
		})
	}
}

func TestTC001V3EveryReviewArtifactFailsClosed(t *testing.T) {
	for _, kind := range []string{"bug_review_scope", "bug_review_report", "bug_review_angles", "bug_review_decisions"} {
		for _, fault := range []string{"missing", "truncated", "digest", "other-run"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				f := prepareTC001CompleteReview(t)
				writeTC001ReviewResult(t, f, "fail", true)
				tc003DamageReviewArtifact(t, f, kind, fault)
				run := "v3-artifact-" + fault
				out := f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", run, "--session", "fixture-session")
				var result struct {
					ToStatus string `json:"to_status"`
				}
				require.NoError(t, json.Unmarshal(out, &result))
				require.Equal(t, "development", result.ToStatus)
				dir, err := gaterun.RunDir(f.project, run)
				require.NoError(t, err)
				_, exists, err := gaterun.ReadReviewCoverage(dir)
				require.NoError(t, err)
				require.False(t, exists)
			})
		}
	}
}

func tc003DamageReviewArtifact(t *testing.T, f *bugPlanApprovalFixture, kind, fault string) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	ref := tc003Ref(t, env["evidence"].([]any), kind)
	path := filepath.Join(f.project, ref["pointer"].(string))
	switch fault {
	case "missing":
		require.NoError(t, os.Remove(path))
	case "truncated":
		require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
	case "digest":
		ref["summary"] = "sha256:" + strings.Repeat("0", 64)
	case "other-run":
		other := prepareTC001CompleteReview(t)
		require.NoError(t, os.WriteFile(filepath.Join(other.project, "foreign.go"), []byte("package p\n"), 0600))
		commitCC044Files(t, other.project, "foreign.go")
		writeTC001ReviewResult(t, other, "fail", true)
		raw, err := os.ReadFile(other.resultPath)
		require.NoError(t, err)
		var otherEnv map[string]any
		require.NoError(t, json.Unmarshal(raw, &otherEnv))
		otherRef := tc003Ref(t, otherEnv["evidence"].([]any), kind)
		raw, err = os.ReadFile(filepath.Join(other.project, otherRef["pointer"].(string)))
		require.NoError(t, err)
		tc003WriteArtifact(t, path, raw, ref)
	}
	data, err = json.Marshal(env)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
}
