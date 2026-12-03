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
	for _, tc := range []struct {
		name       string
		entity     string
		packetMode string
		wantErr    string
	}{
		{name: "B108 missing packet at admission", entity: "B108", wantErr: "frozen source declares material decisions"},
		{name: "B108 missing packet at QA replay", entity: "B108", wantErr: "frozen source declares material decisions"},
		{name: "unrelated bug ignores B108 source at admission", entity: "B119"},
		{name: "unrelated bug ignores B108 source at QA replay", entity: "B119"},
		{name: "B108 omitted member at admission", entity: "B108", packetMode: "omitted", wantErr: "missing artifact disposition"},
		{name: "B108 omitted member at QA replay", entity: "B108", packetMode: "omitted", wantErr: "missing artifact disposition"},
		{name: "B108 complete packet at admission", entity: "B108", packetMode: "complete"},
		{name: "B108 complete packet at QA replay", entity: "B108", packetMode: "complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := "missing"
			if tc.packetMode != "" {
				mode = tc.packetMode
			}
			req, evidence := fixture.reviewRequest(t, tc.entity, mode)
			var err error
			if strings.Contains(tc.name, "admission") {
				approval := fixture.approvals[tc.entity]
				err = admitBugDownstream(context.Background(), req, approval.notes, approval.history, func(value string) string { return value }, defaultBugSuccessTarget)
			} else {
				err = replayReviewForQA(context.Background(), req, gateresult.RoleSuccess, evidence, evidence, nil)
			}
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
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
	t.Helper()
	root, base, candidate, tree, diff, changed, plan := createB108MaterialCandidate(t)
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
	decision := []byte("MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\nMATERIAL_AFFECTS_ARTIFACT: docs/plan/repair-plan.md\n")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs", "plan"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "plan", "repair-plan.md"), plan, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "decision.md"), decision, 0o600))
	git("add", "docs/plan/repair-plan.md", "docs/decision.md")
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
	runID := "review-" + strings.ToLower(entity) + "-" + mode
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
		body += "\nMATERIAL_DECISION: DEC-1"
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
	decisionSource := []byte("MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\nMATERIAL_AFFECTS_ARTIFACT: docs/plan/repair-plan.md\n")
	expected := bugReviewMaterialImpacts{CandidateIdentity: identity, Decisions: []bugReviewMaterialDecision{{
		DecisionID: "DEC-1", SourcePointer: "docs/decision.md", SourceSHA256: fmt.Sprintf("%x", sha256.Sum256(decisionSource)),
		AffectedArtifacts: []bugReviewMaterialArtifact{{Path: "docs/plan/repair-plan.md", InvalidatedText: "obsolete plan text"}},
	}}}
	artifacts := []bugReviewArtifactDisposition{{Path: "docs/plan/repair-plan.md", Disposition: "tracked_follow_up", EvidencePointer: "TD-TEST"}}
	if mode == "omitted" {
		artifacts = nil
	}
	submitted := bugReviewMaterialDispositions{CandidateIdentity: identity, Decisions: []bugReviewMaterialDisposition{{DecisionID: "DEC-1", Artifacts: artifacts, Criteria: []bugReviewCriterionDisposition{}}}}
	expectedBytes, err := json.Marshal(expected)
	require.NoError(t, err)
	expectedHash, expectedRef := writeB108ReviewEvidence(t, root, "material-expected.json", expectedBytes)
	expectedRef.Kind = "bug_review_material_impacts"
	submittedBytes, err := json.Marshal(submitted)
	require.NoError(t, err)
	submittedHash, submittedRef := writeB108ReviewEvidence(t, root, "material-dispositions.json", submittedBytes)
	submittedRef.Kind = "bug_review_material_dispositions"
	return []workercontrol.EvidenceRef{expectedRef, submittedRef}, fmt.Sprintf("\n**Expected material impacts SHA-256:** `%s`\n**Material dispositions SHA-256:** `%s`", expectedHash, submittedHash)
}

func writeB108ReviewEvidence(t *testing.T, root, name string, data []byte) (string, workercontrol.EvidenceRef) {
	t.Helper()
	path := ".shark/" + name
	require.NoError(t, os.WriteFile(filepath.Join(root, path), data, 0o600))
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), workercontrol.EvidenceRef{Pointer: path, Summary: "sha256:" + hex.EncodeToString(hash[:])}
}
