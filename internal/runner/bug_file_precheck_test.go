package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func TestRunBugFileLengthCheckCapturesPassAndFailureIdentity(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	passed, err := runBugFileLengthCheck(context.Background(), root, baseline)
	if err != nil || !passed.Passed || passed.CandidateTree == "unavailable" {
		t.Fatalf("clean candidate precheck failed: result=%+v err=%v", passed, err)
	}
	writePrecheckFile(t, root, "too-large.go", strings.Repeat("package p\n", 501))
	failed, err := runBugFileLengthCheck(context.Background(), root, baseline)
	if err == nil || failed.Passed {
		t.Fatalf("oversized candidate passed: result=%+v", failed)
	}
	if failed.CandidateTree == "unavailable" || !strings.Contains(failed.Output, "reason=file_length_exceeded") || !strings.Contains(failed.Output, "line_counts=baseline:0,candidate:501,limit:500") || !strings.Contains(failed.Output, "changed_path_hex=746f6f2d6c617267652e676f") {
		t.Fatalf("failure did not retain candidate identity and bounded diagnostic: %+v", failed)
	}
}

func TestRunBugFileLengthCheckIgnoresCandidateMakefile(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	writePrecheckFile(t, root, "Makefile", "check-file-length:\n\t@true\n")
	writePrecheckFile(t, root, "too-large.go", strings.Repeat("package p\n", 501))
	checked, err := runBugFileLengthCheck(context.Background(), root, baseline)
	if err == nil || checked.Passed || !strings.Contains(checked.Output, "reason=file_length_exceeded") {
		t.Fatalf("candidate Makefile bypassed trusted checker: result=%+v err=%v", checked, err)
	}
}

func TestFileCheckPersistenceOmitsUntrustedDiagnosticsAndKeepsStructuredFields(t *testing.T) {
	const sentinel = "tc006-secret-sentinel"
	checked := filelength.Result{
		Baseline: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40),
		ChangedFiles: 1, ChangedPaths: []string{"APİ_KEY.go"}, InventoryComplete: true,
	}
	formatted, err := formatBugFileCheck(bugFileCheckResult{}, checked, errors.New("password="+sentinel+" Authorization: Bearer other-secret unlabeled-secret"))
	if err == nil {
		t.Fatal("synthetic checker failure was not preserved")
	}
	for _, value := range []string{sentinel, "other-secret", "unlabeled-secret", "APİ_KEY.go"} {
		if strings.Contains(formatted.Output, value) {
			t.Fatalf("untrusted diagnostic value %q was persisted in %q", value, formatted.Output)
		}
	}
	if !strings.Contains(formatted.Output, "reason=local_check_unavailable") || !strings.Contains(formatted.Output, "changed_path_hex=4150c4b05f4b45592e676f") {
		t.Fatalf("fixed reason or encoded path missing: %q", formatted.Output)
	}
	assertFileCheckPersistence(t, formatted, sentinel)
}

func TestLongViolationPathPersistenceKeepsBoundedIdentityAndCounts(t *testing.T) {
	path := strings.Repeat("nested/", 20) + "oversized.go"
	checked := filelength.Result{
		Baseline: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40),
		ChangedFiles: 1, ChangedPaths: []string{path}, InventoryComplete: true,
	}
	violation := &filelength.LimitExceededError{Path: path, BaselineLines: 0, CandidateLines: 501, Limit: 500}
	formatted, err := formatBugFileCheck(bugFileCheckResult{RunID: "tc006-long-path"}, checked, violation)
	if err == nil || formatted.Passed {
		t.Fatalf("oversized violation unexpectedly passed: result=%+v err=%v", formatted, err)
	}
	if !strings.Contains(formatted.Output, "violation_path_truncated=true") || strings.Contains(formatted.Output, "violation_path_hex=") || !strings.Contains(formatted.Output, "line_counts=baseline:0,candidate:501,limit:500") {
		t.Fatalf("bounded violation identity or counts missing: %q", formatted.Output)
	}

	summaries := persistedFileCheckSummaries(t, formatted, formatted.RunID)
	assertBoundedViolationSummaries(t, summaries, checked.CandidateTree, path)
}

func persistedFileCheckSummaries(t *testing.T, formatted bugFileCheckResult, runID string) []string {
	t.Helper()
	gateBytes, err := json.Marshal(parentFileCheckFailure("B001", formatted))
	if err != nil {
		t.Fatal(err)
	}
	decodedGate, err := gateresult.Decode(gateBytes)
	if err != nil {
		t.Fatalf("gate summary failed its reader: %v", err)
	}
	evidence := makeBugFileCheckEvidence(runID, formatted)
	envBytes, err := json.Marshal(&workercontrol.Envelope{
		Kind: workercontrol.KindFinal, RecommendedOutcome: "fail",
		GateResult: gateBytes, Evidence: []workercontrol.EvidenceRef{evidence},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodedEnvelope, err := workercontrol.Decode(envBytes)
	if err != nil {
		t.Fatalf("evidence summary failed its reader: %v", err)
	}
	return []string{decodedGate.Summary, decodedEnvelope.Evidence[0].Summary}
}

func assertBoundedViolationSummaries(t *testing.T, summaries []string, tree, path string) {
	t.Helper()
	for _, summary := range summaries {
		for _, expected := range []string{"run_id=tc006-long-path", "candidate_tree=" + tree, "changed_files=1", "violation_path_truncated=true", "line_counts=baseline:0,candidate:501,limit:500"} {
			if !strings.Contains(summary, expected) {
				t.Fatalf("persisted summary lacks %q: %q", expected, summary)
			}
		}
		if strings.Contains(summary, "violation_path_hex=") || strings.Contains(summary, path) || len(summary) > workercontrol.SummaryMaxBytes {
			t.Fatalf("persisted summary contains a partial or unbounded path: %q", summary)
		}
	}
}

func TestFormatBugFileCheckKeepsUnknownCountWhenInventoryFails(t *testing.T) {
	checked := filelength.Result{Baseline: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40)}
	formatted, err := formatBugFileCheck(bugFileCheckResult{}, checked, errors.New("enumerate failed"))
	if err == nil {
		t.Fatal("inventory failure was not preserved")
	}
	if formatted.Passed || formatted.ChangedFiles != "unknown" || !strings.Contains(formatted.Output, "changed_files=unknown") {
		t.Fatalf("incomplete inventory was represented as a known count: %+v", formatted)
	}
}

func assertFileCheckPersistence(t *testing.T, formatted bugFileCheckResult, sentinel string) {
	t.Helper()
	gate := parentFileCheckFailure("B001", formatted)
	gateBytes, err := json.Marshal(gate)
	if err != nil {
		t.Fatal(err)
	}
	decodedGate, err := gateresult.Decode(gateBytes)
	if err != nil {
		t.Fatalf("gate summary failed its reader: %v", err)
	}
	evidence := makeBugFileCheckEvidence("tc006-safe", formatted)
	envBytes, err := json.Marshal(&workercontrol.Envelope{
		Kind: workercontrol.KindFinal, RecommendedOutcome: "fail",
		GateResult: gateBytes, Evidence: []workercontrol.EvidenceRef{evidence},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodedEnvelope, err := workercontrol.Decode(envBytes)
	if err != nil {
		t.Fatalf("evidence summary failed its reader: %v", err)
	}
	assertNoFileCheckSecrets(t, []string{decodedGate.Summary, decodedEnvelope.Evidence[0].Summary}, sentinel)
}

func assertNoFileCheckSecrets(t *testing.T, summaries []string, sentinel string) {
	t.Helper()
	for _, summary := range summaries {
		for _, value := range []string{sentinel, "other-secret", "unlabeled-secret", "APİ_KEY.go"} {
			if strings.Contains(summary, value) {
				t.Fatalf("freshly decoded summary contains %q: %q", value, summary)
			}
		}
	}
}

func TestRunBugFileLengthCheckRejectsUntrustedBaselineWithoutExecution(t *testing.T) {
	root, _ := newFilePrecheckRepo(t)
	marker := filepath.Join(t.TempDir(), "baseline-command-ran")
	malicious := "$(shell touch " + marker + ")"
	checked, err := runBugFileLengthCheck(context.Background(), root, malicious)
	if err == nil || checked.Passed {
		t.Fatalf("malformed baseline passed: result=%+v err=%v", checked, err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("untrusted baseline executed a command; marker stat error=%v", statErr)
	}
}

func TestBugDevelopmentPrecheckRewritesSuccessToConfiguredFail(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	writePrecheckFile(t, root, "too-large.go", strings.Repeat("package p\n", 501))
	req := bugPrecheckRequest(root, baseline)
	// Candidate differs from the committed baseline but remains under the limit.
	writePrecheckFile(t, root, "small.go", "package small\n")
	env := successfulDevelopmentEnvelope(baseline)
	originalResult, err := gateResultFromEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}

	gotReq, gotEnv, gotResult, role, target, err := enforceBugDevelopmentFileCheck(context.Background(), req, env, originalResult, gateresult.RoleSuccess, "code_review")
	if err != nil {
		t.Fatal(err)
	}
	assertParentFileCheckFailure(t, gotReq, gotEnv, gotResult, role, target, baseline)
}

func assertParentFileCheckFailure(t *testing.T, gotReq GateIngestRequest, gotEnv *workercontrol.Envelope, gotResult *gateresult.GateResult, role gateresult.OutcomeRole, target, baseline string) {
	t.Helper()
	if role != gateresult.RoleRouteRework || target != "development" || gotEnv.RecommendedOutcome != "fail" {
		t.Fatalf("failed parent precheck did not take the configured fail route: role=%s target=%s outcome=%s", role, target, gotEnv.RecommendedOutcome)
	}
	if string(gotReq.EnvelopeBytes) == "" || len(gotResult.Findings) != 1 || gotResult.Findings[0].Fingerprint != bugFileLengthCheckName {
		t.Fatalf("parent failure did not persist the stable check blocker: result=%+v", gotResult)
	}
	if !strings.Contains(gotEnv.Evidence[len(gotEnv.Evidence)-1].Summary, "changed_path_hex=") {
		t.Fatalf("parent evidence omitted changed paths: %+v", gotEnv.Evidence)
	}
	assertParentCheckEvidence(t, gotEnv.Evidence, baseline)
}

func TestBugDevelopmentPrecheckAddsEvidenceOnPassAndSkipsOtherRoutes(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	req := bugPrecheckRequest(root, baseline)
	env := successfulDevelopmentEnvelope(baseline)
	result, err := gateResultFromEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	_, gotEnv, _, role, target, err := enforceBugDevelopmentFileCheck(context.Background(), req, env, result, gateresult.RoleSuccess, "code_review")
	if err != nil || role != gateresult.RoleSuccess || target != "code_review" {
		t.Fatalf("passing candidate was not admitted: role=%s target=%s err=%v", role, target, err)
	}
	assertParentCheckEvidence(t, gotEnv.Evidence, baseline)
	if isBugDevelopmentReviewHandoff(req, role, "development") || isBugDevelopmentReviewHandoff(GateIngestRequest{EntityType: models.EntityTypeTask, Gate: "development"}, role, "code_review") {
		t.Fatal("file precheck applied outside the bug development-to-review edge")
	}
}

func newFilePrecheckRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	precheckGit(t, root, "init", "-q")
	precheckGit(t, root, "config", "user.email", "test@example.com")
	precheckGit(t, root, "config", "user.name", "Test")
	writePrecheckFile(t, root, "baseline.go", "package p\n")
	precheckGit(t, root, "add", "--", ".")
	precheckGit(t, root, "commit", "-qm", "baseline")
	return root, precheckGit(t, root, "rev-parse", "HEAD")
}

func writePrecheckFile(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func precheckGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func bugPrecheckRequest(root, baseline string) GateIngestRequest {
	return GateIngestRequest{
		ProjectRoot: root, WorkingDir: root, RunID: "precheck-run", EntityKey: "B001",
		EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development",
		OutcomeRoles:  map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, "fail": gateresult.RoleRouteRework},
		Outcomes:      map[string]string{"pass": "code_review", "fail": "development"},
		EnvelopeBytes: []byte(baseline),
	}
}

func successfulDevelopmentEnvelope(baseline string) *workercontrol.Envelope {
	nested, _ := json.Marshal(gateresult.GateResult{SchemaVersion: 1, Summary: "development passed"})
	return &workercontrol.Envelope{
		Kind: workercontrol.KindFinal, RecommendedOutcome: "pass", GateResult: nested,
		Evidence: []workercontrol.EvidenceRef{{Kind: "bug_review_baseline", Pointer: baseline}},
	}
}

func gateResultFromEnvelope(env *workercontrol.Envelope) (*gateresult.GateResult, error) {
	return gateresult.Decode(env.GateResult)
}

func assertParentCheckEvidence(t *testing.T, evidence []workercontrol.EvidenceRef, baseline string) {
	t.Helper()
	for _, ref := range evidence {
		if ref.Kind == "deterministic_check" && ref.Pointer == bugFileLengthCheckName && strings.Contains(ref.Summary, "baseline="+baseline) && strings.Contains(ref.Summary, "candidate_tree=") {
			return
		}
	}
	t.Fatalf("missing candidate-bound deterministic check evidence: %+v", evidence)
}
