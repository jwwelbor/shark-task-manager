package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

func TestB108MaterialApplicabilityAtReviewAdmissionAndQAReplay(t *testing.T) {
	fixture := newB108MaterialAdmissionFixture(t)
	for _, gate := range []string{"admission", "QA replay"} {
		t.Run(gate, func(t *testing.T) {
			assertB108MissingMaterialPacketsAndUnrelatedControl(t, fixture, gate)
			assertB108CompleteMaterialPackets(t, fixture, gate)
			assertB108DecisionOmissions(t, fixture, gate)
			assertB108MemberOmissions(t, fixture, gate)
		})
	}
}

func assertB108MissingMaterialPacketsAndUnrelatedControl(t *testing.T, fixture b108MaterialAdmissionFixture, gate string) {
	t.Helper()
	t.Run("rejects both packets absent", func(t *testing.T) {
		assertB108MaterialGate(t, fixture, "B108", gate, "missing", "frozen source declares material decisions")
	})
	for _, packet := range []string{"missing-impacts", "missing-dispositions"} {
		t.Run("rejects "+packet, func(t *testing.T) {
			assertB108MaterialGate(t, fixture, "B108", gate, packet, "material decision evidence requires both")
		})
	}
	t.Run("ignores B108 source for unrelated bug", func(t *testing.T) {
		assertB108MaterialGate(t, fixture, "B119", gate, "missing", "")
	})
}

func assertB108CompleteMaterialPackets(t *testing.T, fixture b108MaterialAdmissionFixture, gate string) {
	t.Helper()
	t.Run("accepts complete approved packets", func(t *testing.T) {
		assertB108MaterialGate(t, fixture, "B108", gate, "complete", "")
	})
}

func assertB108DecisionOmissions(t *testing.T, fixture b108MaterialAdmissionFixture, gate string) {
	t.Helper()
	for _, decision := range []string{"B108-E40-F04-AC-T4-7096", "B108-E40-F04-AC-T2-7094"} {
		t.Run("rejects omitted expected decision "+decision, func(t *testing.T) {
			assertB108MaterialGate(t, fixture, "B108", gate, "expected.decision:"+decision, "declares material decision "+decision+" that the expected impacts omit")
		})
		t.Run("rejects omitted submitted decision "+decision, func(t *testing.T) {
			assertB108MaterialGate(t, fixture, "B108", gate, "submitted.decision:"+decision, "material decision disposition set is incomplete")
		})
	}
}

func assertB108MemberOmissions(t *testing.T, fixture b108MaterialAdmissionFixture, gate string) {
	t.Helper()
	for decision, artifacts := range approvedMaterialArtifacts {
		for _, artifact := range artifacts {
			name := decision + ":" + artifact
			t.Run("rejects omitted expected artifact "+name, func(t *testing.T) {
				assertB108MaterialGate(t, fixture, "B108", gate, "expected.artifact:"+name, "frozen source declares artifact "+artifact+" that the expected impacts omit")
			})
			t.Run("rejects omitted submitted artifact "+name, func(t *testing.T) {
				assertB108MaterialGate(t, fixture, "B108", gate, "submitted.artifact:"+name, "missing artifact disposition for "+artifact)
			})
		}
	}
	for decision, criteria := range approvedMaterialCriteria {
		for _, criterion := range criteria {
			name := decision + ":" + criterion.String()
			t.Run("rejects omitted expected criterion "+name, func(t *testing.T) {
				assertB108MaterialGate(t, fixture, "B108", gate, "expected.criterion:"+name, "frozen source declares criterion "+criterion.String()+" that the expected impacts omit")
			})
			t.Run("rejects omitted submitted criterion "+name, func(t *testing.T) {
				assertB108MaterialGate(t, fixture, "B108", gate, "submitted.criterion:"+name, "missing criterion disposition for "+criterion.String())
			})
		}
	}
}

func assertB108MaterialGate(t *testing.T, fixture b108MaterialAdmissionFixture, entity, gate, omission, wantErr string) {
	t.Helper()
	req, evidence := fixture.reviewRequest(t, entity, omission)
	var err error
	if gate == "admission" {
		approval := fixture.approvals[entity]
		err = admitBugDownstream(context.Background(), req, approval.notes, approval.history, func(value string) string { return value }, defaultBugSuccessTarget)
	} else {
		err = replayReviewForQA(context.Background(), req, gateresult.RoleSuccess, evidence, evidence, nil)
	}
	if wantErr == "" {
		require.NoError(t, err)
	} else {
		require.ErrorContains(t, err, wantErr)
	}
}

var approvedMaterialArtifacts = map[string][]string{
	"B108-E40-F04-AC-T4-7096": {"docs/plan/bugs/B108.repair-plan-r39.md", "docs/plan/bugs/B108.repair-plan-evidence.md", "tests/contracts/b108_cleanup_test.go"},
	"B108-E40-F04-AC-T2-7094": {"docs/plan/bugs/B108.repair-plan-r39.md", "docs/plan/bugs/B108.repair-plan-evidence.md", "tests/contracts/b108_liveness_test.go"},
}

var approvedMaterialCriteria = map[string][]materialCriterionKey{
	"B108-E40-F04-AC-T4-7096": {{"T-E40-F04-005", "internal/cli/commands/run_checkout.go", "AC-T4"}, {"E40-F04", "internal/cli/commands/run_checkout.go", "TC-013"}, {"B119", "internal/runner/worktree_owned.go", "R11"}},
	"B108-E40-F04-AC-T2-7094": {{"T-E40-F04-005", "internal/cli/commands/run_session.go", "AC-T2"}, {"E40-F04", "internal/cli/commands/run_session.go", "TC-018"}, {"E40-F04", "internal/runner/liveness.go", "TC-016a"}, {"E40-F04", "internal/cli/commands/run_session.go", "TC-016b"}},
}

func TestB108MalformedFrozenApplicabilityRejectedAtReviewAdmissionAndQAReplay(t *testing.T) {
	decisionPath := filepath.Join("..", "..", "docs", "plan", "bugs", "B108.material-decisions-r39.md")
	source, err := os.ReadFile(decisionPath)
	require.NoError(t, err)
	malformed := []byte(strings.Replace(string(source), "\nMATERIAL_APPLIES_TO: B108\n", "\nMATERIAL_APPLIES_TO: B108,\n", 1))
	parsed := map[string]*frozenMaterialDecision{}
	require.ErrorContains(t, parseFrozenMaterialSource("decision.md", string(malformed), parsed), "invalid or repeated applicability")
	fixture := newB108MaterialAdmissionFixtureWithSource(t, malformed)
	frozen, err := exec.Command("git", "-C", fixture.root, "show", fixture.scope.CandidateCommit+":docs/plan/bugs/B108.material-decisions-r39.md").Output()
	require.NoError(t, err)
	require.Contains(t, string(frozen), "MATERIAL_APPLIES_TO: B108,")
	_, err = enumerateFrozenMaterialDecisions(context.Background(), fixture.scope)
	require.ErrorContains(t, err, "invalid or repeated applicability")
	for _, gate := range []string{"admission", "QA replay"} {
		t.Run(gate, func(t *testing.T) {
			req, evidence := fixture.reviewRequest(t, "B108", "missing")
			var err error
			if gate == "admission" {
				approval := fixture.approvals["B108"]
				err = admitBugDownstream(context.Background(), req, approval.notes, approval.history, func(value string) string { return value }, defaultBugSuccessTarget)
			} else {
				err = replayReviewForQA(context.Background(), req, gateresult.RoleSuccess, evidence, evidence, nil)
			}
			require.ErrorContains(t, err, "invalid or repeated applicability")
		})
	}
}

type b108MaterialAdmissionFixture struct {
	root      string
	scope     bugCandidateScope
	planHash  string
	approvals map[string]struct {
		notes   bugApprovalNotes
		history bugApprovalHistory
	}
}

func newB108MaterialAdmissionFixture(t *testing.T) b108MaterialAdmissionFixture {
	decisionPath := filepath.Join("..", "..", "docs", "plan", "bugs", "B108.material-decisions-r39.md")
	decision, err := os.ReadFile(decisionPath)
	require.NoError(t, err)
	return newB108MaterialAdmissionFixtureWithSource(t, decision)
}

func newB108MaterialAdmissionFixtureWithSource(t *testing.T, decision []byte) b108MaterialAdmissionFixture {
	t.Helper()
	root, base, candidate, tree, diff, changed, plan := createB108MaterialCandidateWithSource(t, decision)
	planHash := sha256.Sum256(plan)
	ignoreB108FixtureRunArtifacts(t, root)
	planRef := fmt.Sprintf(`{"kind":"bug_repair_plan","pointer":"docs/plan/repair-plan.md","summary":"sha256:%x"},{"kind":"bug_review_baseline","pointer":"%s"}`, planHash, base)
	approvals := make(map[string]struct {
		notes   bugApprovalNotes
		history bugApprovalHistory
	})
	for _, entity := range []string{"B108", "B119"} {
		approvals[entity] = seedB108MaterialPlanApproval(t, root, entity, plan, planRef)
	}
	return b108MaterialAdmissionFixture{
		root: root, planHash: fmt.Sprintf("%x", planHash), approvals: approvals,
		scope: bugCandidateScope{
			ProjectRoot: root, RuntimeProject: ".", BaseCommit: base, CandidateCommit: candidate,
			CandidateTree: tree, DiffSHA256: fmt.Sprintf("%x", sha256.Sum256(diff)), RepairPlanSHA256: fmt.Sprintf("%x", planHash),
			ChangedFiles: changed, ChangedFileCount: len(changed),
		},
	}
}

func createB108MaterialCandidate(t *testing.T) (string, string, string, string, []byte, reviewGitPaths, []byte) {
	t.Helper()
	decisionPath := filepath.Join("..", "..", "docs", "plan", "bugs", "B108.material-decisions-r39.md")
	decision, err := os.ReadFile(decisionPath)
	require.NoError(t, err)
	return createB108MaterialCandidateWithSource(t, decision)
}

func createB108MaterialCandidateWithSource(t *testing.T, decision []byte) (string, string, string, string, []byte, reviewGitPaths, []byte) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) []byte {
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return out
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	git("commit", "--allow-empty", "-m", "baseline")
	base := strings.TrimSpace(string(git("rev-parse", "HEAD")))
	plan := []byte("approved R39 test plan\n")
	var err error
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs", "plan", "bugs"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "plan", "repair-plan.md"), plan, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "plan", "bugs", "B108.material-decisions-r39.md"), decision, 0o600))
	git("add", "docs/plan/repair-plan.md", "docs/plan/bugs/B108.material-decisions-r39.md")
	git("commit", "-m", "approved plan and material source")
	candidate := strings.TrimSpace(string(git("rev-parse", "HEAD")))
	tree := strings.TrimSpace(string(git("rev-parse", "HEAD^{tree}")))
	diff, err := exec.Command("git", "-C", root, "diff", "--no-ext-diff", "--binary", base, candidate).Output()
	require.NoError(t, err)
	names, err := exec.Command("git", "-C", root, "diff", "--name-only", "-z", base, candidate).Output()
	require.NoError(t, err)
	changed := reviewGitPaths{}
	for _, name := range strings.Split(strings.TrimSuffix(string(names), "\x00"), "\x00") {
		if name != "" {
			changed = append(changed, name)
		}
	}
	return root, base, candidate, tree, diff, changed, plan
}

func ignoreB108FixtureRunArtifacts(t *testing.T, root string) {
	t.Helper()
	exclude := filepath.Join(root, ".git", "info", "exclude")
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteString("\n.shark/\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

func seedB108MaterialPlanApproval(t *testing.T, root, entity string, plan []byte, planRef string) struct {
	notes   bugApprovalNotes
	history bugApprovalHistory
} {
	t.Helper()
	prior := []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[%s],"gate_result":{"schema_version":1,"summary":"approved plan"}}`, planRef))
	runID := "approved-plan-" + strings.ToLower(entity)
	dir, err := gaterun.RunDir(root, runID)
	require.NoError(t, err)
	lock, err := gaterun.AcquireRunLock(dir, 0)
	require.NoError(t, err)
	require.NoError(t, lock.Release())
	request := gatepersist.Request{RunDir: dir, EnvelopeJSON: prior}
	planRoot, planCommit, planBlob, err := bugPlanProvenance(context.Background(), request)
	require.NoError(t, err)
	digest, err := gaterun.ComputeBoundOperationDigest(entity, "bug", "plan_review", "plan_review", prior, planRoot, planCommit, planBlob)
	require.NoError(t, err)
	require.NoError(t, retainBugPlanCommit(context.Background(), gatepersist.Request{RunDir: dir, RunID: runID, PlanCommit: planCommit}))
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: entity, EntityType: "bug", SourceStatus: "plan_review", Gate: "plan_review", OperationDigest: digest, PlanRoot: planRoot, PlanCommit: planCommit, PlanBlob: planBlob})
	require.NoError(t, err)
	_, err = gaterun.CreateResult(dir, prior)
	require.NoError(t, err)
	_, err = gaterun.CreateApprovedPlan(dir, plan)
	require.NoError(t, err)
	state := gaterun.NewOperationState(runID, entity, "bug", "plan_review", "plan_review", digest)
	state.AdmissionVersion = gatepersist.BoundAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	metadata, err := json.Marshal(bugApprovalNote{Gate: "plan_review", Role: "success", Outcome: "pass", RunID: runID, Digest: digest})
	require.NoError(t, err)
	meta := string(metadata)
	from, reason := "plan_review", gatepersist.BoundTransitionReason("plan_review", "pass", runID, digest)
	return struct {
		notes   bugApprovalNotes
		history bugApprovalHistory
	}{
		notes:   bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &meta}}},
		history: bugApprovalHistory{items: []*models.EntityHistory{{ID: 1, FromStatus: &from, ToStatus: "development", Notes: &reason}}},
	}
}

func (f b108MaterialAdmissionFixture) reviewRequest(t *testing.T, entity, mode string) (gatepersist.Request, []workercontrol.EvidenceRef) {
	t.Helper()
	runHash := sha256.Sum256([]byte(t.Name()))
	runID := fmt.Sprintf("review-%s-%x", strings.ToLower(entity), runHash[:8])
	runDir, err := gaterun.RunDir(f.root, runID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, ".shark"), 0o700))
	scopeBytes, err := json.Marshal(f.scope)
	require.NoError(t, err)
	_, scopeRef := writeB108ReviewEvidence(t, f.root, "scope.json", scopeBytes)
	scopeRef.Kind = "bug_review_scope"
	identity := bugReviewIdentity{Commit: f.scope.CandidateCommit, Tree: f.scope.CandidateTree, Diff: f.scope.DiffSHA256, Plan: f.scope.RepairPlanSHA256}
	decisionHash, angleHash, decisionRef, angleRef := writeB108ReviewPackets(t, f.root, f.scope, identity)
	refs := []workercontrol.EvidenceRef{
		{Kind: "bug_repair_plan", Pointer: "docs/plan/repair-plan.md", Summary: "sha256:" + f.planHash},
		{Kind: "bug_review_baseline", Pointer: f.scope.BaseCommit},
		scopeRef, decisionRef, angleRef,
	}
	body := "Scope: all changed candidate files were reviewed. Findings: no defects were found. VERDICT: PASS."
	header := fmt.Sprintf("**Base commit:** `%s`\n**Candidate:** `%s`\n**Tree:** `%s`\n**Diff SHA-256:** `%s`\n**Repair plan SHA-256:** `%s`\n**Verdict:** PASS\n**Retained scope SHA-256:** `%x`\n**Review decisions SHA-256:** `%s`\n**Angle results SHA-256:** `%s`\n**Runner metadata:** `runner_mode=canonical-six-angle` `specialists_completed=6` `consolidator_completed=True`", f.scope.BaseCommit, f.scope.CandidateCommit, f.scope.CandidateTree, f.scope.DiffSHA256, f.scope.RepairPlanSHA256, sha256.Sum256(scopeBytes), decisionHash, angleHash)
	if mode != "missing" {
		materialRefs, materialHeader := b108MaterialEvidence(t, f.root, identity, mode)
		refs = append(refs, materialRefs...)
		header += materialHeader
		body += "\nMATERIAL_DECISION: B108-E40-F04-AC-T4-7096\nMATERIAL_DECISION: B108-E40-F04-AC-T2-7094"
	}
	report := []byte(header + "\n---\n" + body)
	_, reportRef := writeB108ReviewEvidence(t, f.root, "report.md", report)
	reportRef.Kind = "bug_review_report"
	refs = append(refs, reportRef)
	encoded, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "pass", "evidence": refs, "gate_result": map[string]any{"schema_version": 1, "summary": "fixture review", "findings": []any{}, "kickbacks": []any{}}})
	require.NoError(t, err)
	request := gatepersist.Request{EntityKey: entity, EntityType: models.EntityTypeBug, Gate: "code_review", SourceStatus: "code_review", Role: gateresult.RoleSuccess, RunDir: runDir, EvidenceRoot: f.root, EnvelopeJSON: encoded}
	return request, refs
}

func writeB108ReviewPackets(t *testing.T, root string, scope bugCandidateScope, identity bugReviewIdentity) (string, string, workercontrol.EvidenceRef, workercontrol.EvidenceRef) {
	t.Helper()
	decision := bugReviewDecisions{ReviewContractVersion: 2, CandidateIdentity: identity, ReviewedFiles: scope.ChangedFiles, Findings: []bugReviewDecision{}}
	decisionBytes, err := json.Marshal(decision)
	require.NoError(t, err)
	decisionHash, decisionRef := writeB108ReviewEvidence(t, root, "decisions.json", decisionBytes)
	decisionRef.Kind = "bug_review_decisions"
	angles := make(map[string]bugAngle, 6)
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		angles[angle] = bugAngle{ReviewContractVersion: 2, CandidateIdentity: identity, ReviewedFiles: scope.ChangedFiles, Findings: []bugAngleFinding{}}
	}
	angleBytes, err := json.Marshal(angles)
	require.NoError(t, err)
	angleHash, angleRef := writeB108ReviewEvidence(t, root, "angles.json", angleBytes)
	angleRef.Kind = "bug_review_angles"
	return decisionHash, angleHash, decisionRef, angleRef
}

func b108MaterialEvidence(t *testing.T, root string, identity bugReviewIdentity, mode string) ([]workercontrol.EvidenceRef, string) {
	t.Helper()
	expected, submitted := newB108MaterialPackets(t, root, identity)
	applyB108MaterialOmission(&expected, &submitted, mode)
	return writeB108MaterialPackets(t, root, expected, submitted, mode)
}

func newB108MaterialPackets(t *testing.T, root string, identity bugReviewIdentity) (bugReviewMaterialImpacts, bugReviewMaterialDispositions) {
	t.Helper()
	const decisionPath = "docs/plan/bugs/B108.material-decisions-r39.md"
	decisionSource, err := os.ReadFile(filepath.Join(root, decisionPath))
	require.NoError(t, err)
	sourceDigest := fmt.Sprintf("%x", sha256.Sum256(decisionSource))
	expected := bugReviewMaterialImpacts{CandidateIdentity: identity}
	submitted := bugReviewMaterialDispositions{CandidateIdentity: identity}
	for id, paths := range approvedMaterialArtifacts {
		decision := bugReviewMaterialDecision{DecisionID: id, SourcePointer: decisionPath, SourceSHA256: sourceDigest}
		actual := bugReviewMaterialDisposition{DecisionID: id}
		for _, path := range paths {
			decision.AffectedArtifacts = append(decision.AffectedArtifacts, bugReviewMaterialArtifact{Path: path, InvalidatedText: "approved R39 artifact text"})
			actual.Artifacts = append(actual.Artifacts, bugReviewArtifactDisposition{Path: path, Disposition: "tracked_follow_up", EvidencePointer: "docs/plan/repair-plan.md"})
		}
		for _, key := range approvedMaterialCriteria[id] {
			decision.AffectedCriteria = append(decision.AffectedCriteria, bugReviewMaterialCriterion{EntityKey: key.owner, ProductionCallerPath: key.caller, AcceptanceCriterionID: key.criterion, Assertion: "approved R39 runtime witness"})
			actual.Criteria = append(actual.Criteria, bugReviewCriterionDisposition{EntityKey: key.owner, ProductionCallerPath: key.caller, AcceptanceCriterionID: key.criterion, Disposition: "tracked_follow_up", EvidencePointer: "docs/plan/repair-plan.md"})
		}
		expected.Decisions = append(expected.Decisions, decision)
		submitted.Decisions = append(submitted.Decisions, actual)
	}
	return expected, submitted
}

func applyB108MaterialOmission(expected *bugReviewMaterialImpacts, submitted *bugReviewMaterialDispositions, mode string) {
	parts := strings.SplitN(mode, ":", 2)
	if len(parts) != 2 {
		return
	}
	target := strings.SplitN(parts[1], ":", 2)
	decisionID := target[0]
	switch parts[0] {
	case "expected.decision":
		expected.Decisions = filterMaterialDecisions(expected.Decisions, func(id string) bool { return id == decisionID })
		submitted.Decisions = filterSubmittedMaterialDecisions(submitted.Decisions, func(id string) bool { return id == decisionID })
	case "submitted.decision":
		submitted.Decisions = filterSubmittedMaterialDecisions(submitted.Decisions, func(id string) bool { return id == decisionID })
	case "expected.artifact":
		updateExpectedMaterialDecision(expected.Decisions, decisionID, func(item *bugReviewMaterialDecision) {
			item.AffectedArtifacts = filterExpectedArtifacts(item.AffectedArtifacts, target[1])
		})
	case "submitted.artifact":
		updateSubmittedMaterialDecision(submitted.Decisions, decisionID, func(item *bugReviewMaterialDisposition) {
			item.Artifacts = filterSubmittedArtifacts(item.Artifacts, target[1])
		})
	case "expected.criterion":
		updateExpectedMaterialDecision(expected.Decisions, decisionID, func(item *bugReviewMaterialDecision) {
			item.AffectedCriteria = filterExpectedCriteria(item.AffectedCriteria, target[1])
		})
	case "submitted.criterion":
		updateSubmittedMaterialDecision(submitted.Decisions, decisionID, func(item *bugReviewMaterialDisposition) {
			item.Criteria = filterSubmittedCriteria(item.Criteria, target[1])
		})
	}
}

func updateExpectedMaterialDecision(values []bugReviewMaterialDecision, id string, update func(*bugReviewMaterialDecision)) {
	for i := range values {
		if values[i].DecisionID == id {
			update(&values[i])
		}
	}
}

func updateSubmittedMaterialDecision(values []bugReviewMaterialDisposition, id string, update func(*bugReviewMaterialDisposition)) {
	for i := range values {
		if values[i].DecisionID == id {
			update(&values[i])
		}
	}
}

func writeB108MaterialPackets(t *testing.T, root string, expected bugReviewMaterialImpacts, submitted bugReviewMaterialDispositions, mode string) ([]workercontrol.EvidenceRef, string) {
	t.Helper()
	expectedBytes, err := json.Marshal(expected)
	require.NoError(t, err)
	expectedHash, expectedRef := writeB108ReviewEvidence(t, root, "material-expected.json", expectedBytes)
	expectedRef.Kind = "bug_review_material_impacts"
	submittedBytes, err := json.Marshal(submitted)
	require.NoError(t, err)
	submittedHash, submittedRef := writeB108ReviewEvidence(t, root, "material-dispositions.json", submittedBytes)
	submittedRef.Kind = "bug_review_material_dispositions"
	refs := []workercontrol.EvidenceRef{expectedRef, submittedRef}
	if mode == "missing-impacts" {
		refs = refs[1:]
	}
	if mode == "missing-dispositions" {
		refs = refs[:1]
	}
	return refs, fmt.Sprintf("\n**Expected material impacts SHA-256:** `%s`\n**Material dispositions SHA-256:** `%s`", expectedHash, submittedHash)
}

func filterMaterialDecisions(values []bugReviewMaterialDecision, remove func(string) bool) []bugReviewMaterialDecision {
	result := values[:0]
	for _, value := range values {
		if !remove(value.DecisionID) {
			result = append(result, value)
		}
	}
	return result
}

func filterSubmittedMaterialDecisions(values []bugReviewMaterialDisposition, remove func(string) bool) []bugReviewMaterialDisposition {
	result := values[:0]
	for _, value := range values {
		if !remove(value.DecisionID) {
			result = append(result, value)
		}
	}
	return result
}

func filterExpectedArtifacts(values []bugReviewMaterialArtifact, remove string) []bugReviewMaterialArtifact {
	result := values[:0]
	for _, value := range values {
		if value.Path != remove {
			result = append(result, value)
		}
	}
	return result
}

func filterSubmittedArtifacts(values []bugReviewArtifactDisposition, remove string) []bugReviewArtifactDisposition {
	result := values[:0]
	for _, value := range values {
		if value.Path != remove {
			result = append(result, value)
		}
	}
	return result
}

func filterExpectedCriteria(values []bugReviewMaterialCriterion, remove string) []bugReviewMaterialCriterion {
	result := values[:0]
	for _, value := range values {
		key := materialCriterionKey{value.EntityKey, value.ProductionCallerPath, value.AcceptanceCriterionID}
		if key.String() != remove {
			result = append(result, value)
		}
	}
	return result
}

func filterSubmittedCriteria(values []bugReviewCriterionDisposition, remove string) []bugReviewCriterionDisposition {
	result := values[:0]
	for _, value := range values {
		key := materialCriterionKey{value.EntityKey, value.ProductionCallerPath, value.AcceptanceCriterionID}
		if key.String() != remove {
			result = append(result, value)
		}
	}
	return result
}

func writeB108ReviewEvidence(t *testing.T, root, name string, data []byte) (string, workercontrol.EvidenceRef) {
	t.Helper()
	path := ".shark/" + name
	require.NoError(t, os.WriteFile(filepath.Join(root, path), data, 0o600))
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), workercontrol.EvidenceRef{Pointer: path, Summary: "sha256:" + hex.EncodeToString(hash[:])}
}
