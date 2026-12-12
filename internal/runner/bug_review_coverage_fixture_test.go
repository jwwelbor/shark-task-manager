package runner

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

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func recordFailedReviewCoverage(ctx context.Context, req gatepersist.Request, credit *bugCredit) error {
	record, err := buildFailedReviewCoverage(ctx, req, credit)
	if err != nil {
		return err
	}
	_, err = gaterun.CreateReviewCoverage(req.RunDir, record)
	return err
}

func tc001CoverageFixture(t *testing.T) gatepersist.Request {
	t.Helper()
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	return tc001CoverageFixtureIn(t, t.TempDir(), scope)
}

func tc001CoverageFixtureIn(t *testing.T, root string, scope bugCandidateScope, extra ...map[string]string) gatepersist.Request {
	return tc001CoverageFixtureSetup(t, root, scope, false, extra...)
}

func tc001CoverageFixtureSetup(t *testing.T, root string, scope bugCandidateScope, withFinding bool, extra ...map[string]string) gatepersist.Request {
	return tc001CoverageFixtureResult(t, root, scope, withFinding, "fail", extra...)
}

func tc001CoverageFixtureResult(t *testing.T, root string, scope bugCandidateScope, withFinding bool, outcome string, extra ...map[string]string) gatepersist.Request {
	return tc001CoverageFixtureCarried(t, root, scope, withFinding, outcome, nil, extra...)
}

func tc001CoverageFixtureCarried(t *testing.T, root string, scope bugCandidateScope, withFinding bool, outcome string, unit *bugCarriedUnit, extra ...map[string]string) gatepersist.Request {
	return tc001CoverageFixtureRun(t, root, "review-fail", scope, withFinding, outcome, unit, extra...)
}

// tc001CoverageFixtureRun writes one review run under its own run id; a run
// other than the default keeps its evidence files apart from the default run's.
func tc001CoverageFixtureRun(t *testing.T, root, run string, scope bugCandidateScope, withFinding bool, outcome string, unit *bugCarriedUnit, extra ...map[string]string) gatepersist.Request {
	t.Helper()
	runDir, err := gaterun.RunDir(root, run)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(runDir, 0700))
	version, outcome := tc001PacketVersion(outcome)
	identity := bugReviewIdentity{scope.CandidateCommit, scope.CandidateTree, scope.DiffSHA256, scope.RepairPlanSHA256}
	angles := map[string]bugAngle{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		angles[name] = bugAngle{ReviewContractVersion: version, CandidateIdentity: identity, ReviewedFiles: scope.ChangedFiles, Findings: []bugAngleFinding{}}
	}
	if unit != nil {
		for name, angle := range angles {
			angle.ReviewedFiles = reviewGitPaths{"leaf-b.md"}
			angle.CarriedUnits, angle.CrossFileFresh = []bugCarriedUnit{*unit}, true
			angles[name] = angle
		}
	}
	decisions := bugReviewDecisions{ReviewContractVersion: version, CandidateIdentity: identity, ReviewedFiles: scope.ChangedFiles, Findings: []bugReviewDecision{}}
	if withFinding {
		tc001AddFinding(angles, &decisions, scope, version)
	}
	scopeData, _ := json.Marshal(scope)
	angleData, _ := json.Marshal(angles)
	decisionData, _ := json.Marshal(decisions)
	hash := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	verdict := strings.ToUpper(outcome)
	report := fmt.Sprintf("# Overall Code Review\n**Runner metadata:** `runner_mode=canonical-six-angle` `specialists_completed=6` `consolidator_completed=True`\n**Base commit:** `%s`\n**Candidate:** `%s` · **Tree:** `%s` · **Diff SHA-256:** `%s`\n**Repair plan SHA-256:** `%s`\n**Retained scope SHA-256:** `%s`\n**Review decisions SHA-256:** `%s` · **Angle results SHA-256:** `%s`\n**Verdict:** %s\n---\nScope: all candidate files and their related callers were inspected in this review. Findings: the consolidated decision packet records the review outcome. VERDICT: %s\n", scope.BaseCommit, scope.CandidateCommit, scope.CandidateTree, scope.DiffSHA256, scope.RepairPlanSHA256, hash(scopeData), hash(decisionData), hash(angleData), verdict, verdict)
	refs := append([]map[string]string{}, extra...)
	for _, item := range []struct {
		kind, file string
		data       []byte
	}{{"bug_review_scope", "scope.json", scopeData}, {"bug_review_report", "report.md", []byte(report)}, {"bug_review_angles", "angles.json", angleData}, {"bug_review_decisions", "decisions.json", decisionData}} {
		file := filepath.Join(".shark", item.file)
		if run != "review-fail" {
			file = filepath.Join(".shark", run+"-"+item.file)
		}
		require.NoError(t, os.WriteFile(filepath.Join(root, file), item.data, 0600))
		refs = append(refs, map[string]string{"kind": item.kind, "pointer": filepath.ToSlash(file), "summary": "sha256:" + hash(item.data)})
	}
	envelope, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": outcome, "evidence": refs, "gate_result": map[string]any{"schema_version": 1, "summary": "checked"}})
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", envelope)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(runDir, gaterun.RunIdentity{RunID: run, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	role := gateresult.RoleRouteRework
	if outcome == "pass" {
		role = gateresult.RoleSuccess
	}
	return gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", Gate: "code_review", SourceStatus: "code_review", Role: role, OutcomeKey: outcome, RunID: run, RunDir: runDir, EnvelopeJSON: envelope}
}

func tc001AddFinding(angles map[string]bugAngle, decisions *bugReviewDecisions, scope bugCandidateScope, version int) {
	angle := angles["a"]
	angle.Findings = []bugAngleFinding{{File: reviewGitPath(scope.ChangedFiles[0]), Line: 1, Rule: "BUG", Summary: "broken", Diagnosis: "incorrect", Severity: "blocker", Impact: "failure", Evidence: "observed"}}
	angles["a"] = angle
	decisions.Findings = []bugReviewDecision{{Origin: json.RawMessage(`"a"`), FindingID: "F-1", File: reviewGitPath(scope.ChangedFiles[0]), Line: 1, Rule: "BUG", Summary: "broken", Diagnosis: "incorrect", Severity: "blocker", Impact: "failure", Evidence: "observed", Disposition: "open", Reason: "unresolved"}}
	if version == 3 {
		angle := angles["a"]
		angle.Findings[0].RelatedFiles = json.RawMessage(`[]`)
		angles["a"] = angle
		decisions.Findings[0].RelatedFiles = json.RawMessage(`[]`)
	}
}

func tc001PacketVersion(outcome string) (int, string) {
	switch outcome {
	case "pass":
		return 2, outcome
	case "v2fail":
		return 2, "fail"
	default:
		return 3, outcome
	}
}

func TestTC001CompleteFailedReviewProducesBoundCoverage(t *testing.T) {
	req := tc001CoverageFixture(t)
	record, err := buildFailedReviewCoverage(context.Background(), req, nil)
	require.NoError(t, err)
	require.Equal(t, req.RunID, record.RunID)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	require.Equal(t, digest, record.OperationDigest)
	require.Equal(t, "B001", record.EntityKey)
	require.Equal(t, "fail", record.Outcome)
}

func TestTC001RecordFailedCoverageIsCreateOnce(t *testing.T) {
	req := tc001CoverageFixture(t)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	record, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, req.RunID, record.RunID)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
}

func TestTC001FailedCoverageRejectsOtherRunIdentity(t *testing.T) {
	req := tc001CoverageFixture(t)
	req.EntityKey = "B002"
	_, err := buildFailedReviewCoverage(context.Background(), req, nil)
	require.ErrorContains(t, err, "identity")
}

func TestTC001FailedCoverageRejectsOutcomeMismatch(t *testing.T) {
	req := tc001CoverageFixture(t)
	req.OutcomeKey = "pass"
	_, err := buildFailedReviewCoverage(context.Background(), req, nil)
	require.ErrorContains(t, err, "outcome")
}

func TestTC001FailedCoverageReceiptMustMatchRetainedReview(t *testing.T) {
	req := tc001CoverageFixture(t)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	require.NoError(t, verifyFailedCoverageReceipt(context.Background(), req))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir))), ".shark", "angles.json"), []byte("{}"), 0600))
	require.Error(t, verifyFailedCoverageReceipt(context.Background(), req))
}

func TestTC001FailedPredecessorRequiresAppliedMatchingTransition(t *testing.T) {
	req := tc001CoverageFixture(t)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	_, err := gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	from := "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "fail", req.RunID, digest)
	entry := &models.EntityHistory{ID: 5, FromStatus: &from, ToStatus: "development", Notes: &reason}
	meta := bugApprovalNote{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID, Digest: digest}
	credit := &bugCredit{normalize: func(status string) string { return status }, route: fixtureBugRoute}
	require.NoError(t, credit.verifyFailedPredecessor(context.Background(), req, meta, entry))
	entry.ToStatus = "qa"
	require.Error(t, credit.verifyFailedPredecessor(context.Background(), req, meta, entry), "wrong destination")
	entry.ToStatus, entry.Forced = "development", true
	require.Error(t, credit.verifyFailedPredecessor(context.Background(), req, meta, entry))
}

func TestTC001V2CarriesOnlyAfterParentAppliedFailedReview(t *testing.T) {
	f := newCreditFixture(t, nil)
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	f.scope.RepairPlanSHA256 = scope.RepairPlanSHA256
	req := tc001CoverageFixtureIn(t, f.root, scope)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	_, err := gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	meta, err := json.Marshal(bugApprovalNote{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID, Digest: digest})
	require.NoError(t, err)
	metadata := string(meta)
	from := "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "fail", req.RunID, digest)
	f.run, f.digest = req.RunID, digest
	f.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &metadata}}}
	f.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 2, FromStatus: &from, ToStatus: "development", Notes: &reason}}}
	tc004BindSummary(t, f)
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.NoError(t, f.check(packet, f.credit(0)))
	f.scope.RepairPlanSHA256 = strings.Repeat("9", 64)
	require.ErrorContains(t, f.check(f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 }), f.credit(0)), "plan")
	f.scope.RepairPlanSHA256 = scope.RepairPlanSHA256
	f.history.items[0].Forced = true
	require.Error(t, f.check(packet, f.credit(0)))
	f.history.items[0].Forced = false
	from = "code_review_old"
	credit := f.credit(0)
	credit.normalize = func(status string) string {
		if status == "code_review_old" {
			return "code_review"
		}
		return status
	}
	require.NoError(t, f.check(packet, credit), "configured same-step history alias must qualify")
	from = "unknown_review"
	require.Error(t, f.check(packet, credit), "unknown source status must fail closed")
}

func TestTC001FailedReviewWithV2FindingsCannotProduceCoverage(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	req := tc001CoverageFixtureResult(t, t.TempDir(), scope, true, "v2fail")
	require.ErrorContains(t, recordFailedReviewCoverage(context.Background(), req, nil), "version 3")
	_, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	require.NoError(t, err)
	require.False(t, exists)
}

func TestTC001CompleteSuccessfulReviewProducesBoundCoverage(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	req := tc001CoverageFixtureResult(t, t.TempDir(), scope, false, "pass")
	record, err := buildSuccessfulReviewCoverage(context.Background(), req, nil)
	require.NoError(t, err)
	require.Equal(t, "pass", record.Outcome)
	require.Equal(t, req.RunID, record.RunID)
}

func TestTC001V2CarriesAfterCompleteSuccessfulReview(t *testing.T) {
	f := newCreditFixture(t, nil)
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	f.scope.RepairPlanSHA256 = scope.RepairPlanSHA256
	req := tc001CoverageFixtureResult(t, f.root, scope, false, "pass")
	record, err := buildSuccessfulReviewCoverage(context.Background(), req, nil)
	require.NoError(t, err)
	_, err = gaterun.CreateReviewCoverage(req.RunDir, record)
	require.NoError(t, err)
	_, err = gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	meta, err := json.Marshal(bugApprovalNote{Gate: "code_review", Role: "success", Outcome: "pass", RunID: req.RunID, Digest: digest})
	require.NoError(t, err)
	metadata, from := string(meta), "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "pass", req.RunID, digest)
	f.run, f.digest = req.RunID, digest
	f.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &metadata}}}
	f.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 2, FromStatus: &from, ToStatus: "qa", Notes: &reason}}}
	tc004BindSummary(t, f)
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.NoError(t, f.check(packet, f.credit(0)))
}

func TestTC001DirectUnitCanCarryWhenPredecessorCarriedAnotherUnit(t *testing.T) {
	f := newCreditFixture(t, nil)
	f.scope.DiffSHA256, f.scope.RepairPlanSHA256 = strings.Repeat("e", 64), strings.Repeat("f", 64)
	unit := bugCarriedUnit{Version: 1, Path: "leaf-a.md", Obligation: "file_local", Inputs: reviewGitPaths{}, DynamicLookup: new(bool), PredecessorCommit: f.delta.PredecessorCommit, PredecessorRun: f.run, PredecessorOperation: f.digest}
	req := tc001CoverageFixtureCarried(t, f.root, f.scope, false, "fail", &unit)
	// The real parent validates the previous carried unit before recording this receipt.
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, f.credit(0)))
	_, err := gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	meta, err := json.Marshal(bugApprovalNote{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID, Digest: digest})
	require.NoError(t, err)
	metadata, from := string(meta), "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "fail", req.RunID, digest)
	f.run, f.digest = req.RunID, digest
	// This unit isolates the parent receipt's directly reviewed target; the
	// older synthetic v1 fixture does not contain complete historical evidence.
	f.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 3, Metadata: &metadata}}}
	f.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 3, FromStatus: &from, ToStatus: "development", Notes: &reason}}}
	tc004BindSummary(t, f)
	advanceTC001Successor(t, f)
	packet := f.packet(func(a *bugAngle) {
		a.CarriedUnits[0].Version = 2
		a.CarriedUnits[0].Path = "leaf-b.md"
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-c.md"}
	})
	require.NoError(t, f.check(packet, f.credit(0)))
	carriedTarget := f.packet(func(a *bugAngle) {
		a.CarriedUnits[0].Version = 2
		a.ReviewedFiles = reviewGitPaths{"leaf-b.md", "leaf-c.md"}
	})
	require.ErrorContains(t, f.check(carriedTarget, f.credit(0)), "recursive")
	receipt := filepath.Join(req.RunDir, "review-coverage.json")
	require.NoError(t, os.WriteFile(receipt, []byte("{}"), 0600))
	require.Error(t, f.check(packet, f.credit(0)))
	require.NoError(t, os.Remove(receipt))
	require.Error(t, f.check(packet, f.credit(0)))
}

func advanceTC001Successor(t *testing.T, f *creditFixture) {
	t.Helper()
	oldCommit, oldTree := f.scope.CandidateCommit, f.scope.CandidateTree
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "leaf-c.md"), []byte("new\n"), 0600))
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", f.root}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("add", "leaf-c.md")
	git("commit", "-m", "successor")
	f.scope.CandidateCommit, f.scope.CandidateTree = git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	f.scope.ChangedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md", "leaf-c.md"}
	f.delta = bugSuccessorDelta{PredecessorCommit: oldCommit, PredecessorTree: oldTree, ChangedFiles: reviewGitPaths{"leaf-c.md"}}
	raw, err := json.Marshal(f.delta)
	require.NoError(t, err)
	f.scope.SuccessorDelta = raw
}

func TestTC001GateResultFindingWithoutFileScopePreventsV2Carry(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	req := tc001CoverageFixtureResult(t, t.TempDir(), scope, false, "v2fail")
	require.NoError(t, requireNoV2FindingScope(req))
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(req.EnvelopeJSON, &envelope))
	result := envelope["gate_result"].(map[string]any)
	result["findings"] = []any{map[string]any{"severity": "high", "class_key": "unknown", "class_statement": "unknown reach", "fingerprint": "unknown-1", "disposition": "open"}}
	req.EnvelopeJSON, _ = json.Marshal(envelope)
	require.ErrorContains(t, requireNoV2FindingScope(req), "finding scope is unknown")
}

func TestTC001V2RejectsAppliedGateFindingWithoutScope(t *testing.T) {
	f := newCreditFixture(t, nil)
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	f.scope.RepairPlanSHA256 = scope.RepairPlanSHA256
	req := tc001CoverageFixtureIn(t, f.root, scope)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(req.EnvelopeJSON, &envelope))
	envelope["gate_result"].(map[string]any)["findings"] = []any{map[string]any{"severity": "high", "class_key": "unknown", "class_statement": "unknown reach", "fingerprint": "unknown-1", "disposition": "open"}}
	req.EnvelopeJSON, _ = json.Marshal(envelope)
	require.NoError(t, os.Remove(filepath.Join(req.RunDir, "identity.json")))
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(req.RunDir, gaterun.RunIdentity{RunID: req.RunID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	_, err = gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	meta, err := json.Marshal(bugApprovalNote{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID, Digest: digest})
	require.NoError(t, err)
	metadata, from := string(meta), "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "fail", req.RunID, digest)
	f.run, f.digest = req.RunID, digest
	f.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &metadata}}}
	f.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 2, FromStatus: &from, ToStatus: "development", Notes: &reason}}}
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.ErrorContains(t, f.check(packet, f.credit(0)), "finding scope is unknown")
}
