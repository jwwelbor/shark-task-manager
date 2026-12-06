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
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

type bugApprovalNotes struct{ items []*models.EntityNote }

func (n bugApprovalNotes) ListNotes(context.Context, models.EntityType, string, []string) ([]*models.EntityNote, error) {
	return n.items, nil
}

type bugApprovalHistory struct{ items []*models.EntityHistory }

type bugApprovalDocuments struct{ items []*models.Document }

func (d bugApprovalDocuments) ListRelatedDocumentsByKey(context.Context, string) ([]*models.Document, error) {
	return d.items, nil
}

func TestPrepareBugPlanApprovalRequiresLinkedDigestBoundReport(t *testing.T) {
	root := t.TempDir()
	plan := []byte("reviewed plan")
	planHash := sha256.Sum256(plan)
	report := []byte(fmt.Sprintf("plan_path: docs/plan/plan.md\nplan_sha256: sha256:%x\nindependent review\n", planHash))
	commitTestBugPlan(t, root, "docs/plan/plan.md", plan)
	require.NoError(t, os.WriteFile(filepath.Join(root, "review.md"), report, 0600))
	reportHash := sha256.Sum256(report)
	dir, err := gaterun.RunDir(root, "approval")
	require.NoError(t, err)
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", Gate: "plan_review", Role: gateresult.RoleSuccess, RunDir: dir,
		EnvelopeJSON: []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[{"kind":"bug_repair_plan","pointer":"docs/plan/plan.md","summary":"sha256:%x"},{"kind":"plan_review_report","pointer":"review.md","summary":"sha256:%x"}],"gate_result":{"schema_version":1,"summary":"approved"}}`, planHash, reportHash))}
	req.PlanRoot, req.PlanCommit, req.PlanBlob, err = bugPlanProvenance(context.Background(), req)
	require.NoError(t, err)
	req.RunID = "approval"
	require.ErrorContains(t, PrepareBugPlanApproval(context.Background(), req, bugApprovalDocuments{}), "not linked")
	linked := bugApprovalDocuments{items: []*models.Document{{FilePath: "review.md"}}}
	staleReport := []byte("plan_path: docs/plan/old.md\nplan_sha256: sha256:0000000000000000000000000000000000000000000000000000000000000000\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "review.md"), staleReport, 0600))
	staleHash := sha256.Sum256(staleReport)
	staleReq := req
	staleReq.EnvelopeJSON = []byte(strings.Replace(string(req.EnvelopeJSON), fmt.Sprintf("%x", reportHash), fmt.Sprintf("%x", staleHash), 1))
	require.ErrorContains(t, PrepareBugPlanApproval(context.Background(), staleReq, linked), "identify exactly the approved plan")
	require.NoError(t, os.WriteFile(filepath.Join(root, "review.md"), []byte("changed"), 0600))
	require.ErrorContains(t, PrepareBugPlanApproval(context.Background(), req, linked), "digest is stale")
	require.NoError(t, os.WriteFile(filepath.Join(root, "review.md"), report, 0600))
	require.NoError(t, PrepareBugPlanApproval(context.Background(), req, linked))
	retained, exists, err := gaterun.ReadApprovedPlan(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, plan, retained)
}

func validBugApprovalMode(mode string) bool {
	return mode == "valid" || mode == "renamed" || mode == "later_incomplete" || mode == "digest_case" || mode == "custom_target"
}

func bugApprovalEnvelopeCase(mode string, hash [32]byte, envelope []byte) []byte {
	if mode != "digest_case" {
		return envelope
	}
	digest := fmt.Sprintf("%x", hash)
	return []byte(strings.Replace(string(envelope), digest, strings.ToUpper(digest), 1))
}

func appendLaterIncompleteApproval(t *testing.T, mode string, notes *bugApprovalNotes) {
	t.Helper()
	if mode != "later_incomplete" {
		return
	}
	data, err := json.Marshal(map[string]string{"gate": "plan_review", "role": "success", "outcome_key": "pass", "run_id": "unapplied-run", "operation_digest": strings.Repeat("f", 64)})
	require.NoError(t, err)
	metadata := string(data)
	notes.items = append(notes.items, &models.EntityNote{ID: 2, Metadata: &metadata})
}

func (h bugApprovalHistory) GetHistory(context.Context, models.EntityType, string) ([]*models.EntityHistory, error) {
	return h.items, nil
}

func TestBugApprovalRequiresCommittedCurrentUninvalidatedReview(t *testing.T) {
	for _, mode := range []string{"valid", "custom_target", "wrong_target", "renamed", "later_incomplete", "digest_case", "source_changed", "snapshot_tampered", "snapshot_missing", "baseline_changed", "missing", "unapproved", "invalidated", "partial", "tampered", "provenance_tampered"} {
		t.Run(mode, func(t *testing.T) {
			runBugApprovalMode(t, mode)
		})
	}
}

func runBugApprovalMode(t *testing.T, mode string) {
	scenario := prepareBugApprovalScenario(t, mode)
	verifyModeSpecificPlan(t, mode, scenario)
	status, writer, coordinator := newBugApprovalCoordinator(t, mode, scenario)
	result, err := ingestBugApprovalResult(mode, scenario, coordinator)
	assertBugApprovalOutcome(t, mode, result, err, status, writer)
}

type bugApprovalScenario struct {
	root, dir, baseline, priorOutcome, digest string
	plan                                      []byte
	hash                                      [32]byte
	envelope                                  func([32]byte, string, string) []byte
	notes                                     bugApprovalNotes
	history                                   bugApprovalHistory
}

func prepareBugApprovalScenario(t *testing.T, mode string) *bugApprovalScenario {
	t.Helper()
	root := t.TempDir()
	for _, relative := range []string{"Makefile", "go.mod", filepath.Join("scripts", "check_file_length.go")} {
		copyPrecheckProjectFile(t, root, relative)
	}
	scenario := &bugApprovalScenario{root: root, plan: []byte("plan v1\n"), priorOutcome: bugApprovalOutcome(mode)}
	commitTestBugPlan(t, root, "docs/plan/plan.md", scenario.plan)
	baselineBytes, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	scenario.baseline = strings.TrimSpace(string(baselineBytes))
	scenario.hash = sha256.Sum256(scenario.plan)
	scenario.envelope = approvedPlanEnvelope
	prepareApprovedRunReceipt(t, mode, scenario)
	prepareApprovedPlanEvidence(t, mode, scenario)
	return scenario
}

func bugApprovalOutcome(mode string) string {
	if mode == "renamed" {
		return "approved"
	}
	return "pass"
}

func approvedPlanEnvelope(hash [32]byte, outcome, baseline string) []byte {
	return []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"%s","evidence":[{"kind":"bug_repair_plan","pointer":"docs/plan/plan.md","summary":"sha256:%x"},{"kind":"bug_review_baseline","pointer":"%s"}],"gate_result":{"schema_version":1,"summary":"approved"}}`, outcome, hash, baseline))
}

func prepareApprovedRunReceipt(t *testing.T, mode string, scenario *bugApprovalScenario) {
	t.Helper()
	prior := scenario.envelope(scenario.hash, scenario.priorOutcome, scenario.baseline)
	dir, err := gaterun.RunDir(scenario.root, "approved-run")
	require.NoError(t, err)
	scenario.dir = dir
	lock, err := gaterun.AcquireRunLock(dir, 0)
	require.NoError(t, err)
	require.NoError(t, lock.Release())
	planRoot, planCommit, planBlob, err := bugPlanProvenance(context.Background(), gatepersist.Request{RunDir: dir, EnvelopeJSON: prior})
	require.NoError(t, err)
	scenario.digest, err = gaterun.ComputeBoundOperationDigest("B001", "bug", "plan_review", "plan_review", prior, planRoot, planCommit, planBlob)
	require.NoError(t, err)
	createApprovedRunArtifacts(t, mode, scenario, planRoot, planCommit, planBlob, prior)
}

func createApprovedRunArtifacts(t *testing.T, mode string, scenario *bugApprovalScenario, planRoot, planCommit, planBlob string, prior []byte) {
	t.Helper()
	require.NoError(t, retainBugPlanCommit(context.Background(), gatepersist.Request{RunDir: scenario.dir, RunID: "approved-run", PlanCommit: planCommit}))
	_, err := gaterun.CreateIdentity(scenario.dir, gaterun.RunIdentity{RunID: "approved-run", EntityKey: "B001", EntityType: "bug", SourceStatus: "plan_review", Gate: "plan_review", OperationDigest: scenario.digest, PlanRoot: planRoot, PlanCommit: planCommit, PlanBlob: planBlob})
	require.NoError(t, err)
	_, err = gaterun.CreateResult(scenario.dir, prior)
	require.NoError(t, err)
	_, err = gaterun.CreateApprovedPlan(scenario.dir, scenario.plan)
	require.NoError(t, err)
	mutateApprovedRunFiles(t, mode, scenario.dir)
	state := gaterun.NewOperationState("approved-run", "B001", "bug", "plan_review", "plan_review", scenario.digest)
	state.AdmissionVersion = gatepersist.BoundAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	markApprovedRunTransition(t, mode, state)
	require.NoError(t, state.Save(scenario.dir))
	corruptApprovedRunResult(t, mode, scenario.dir)
}

func mutateApprovedRunFiles(t *testing.T, mode, dir string) {
	t.Helper()
	if mode == "provenance_tampered" {
		path := filepath.Join(dir, "identity.json")
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var identity map[string]any
		require.NoError(t, json.Unmarshal(data, &identity))
		identity["plan_commit"] = strings.Repeat("b", 40)
		data, err = json.Marshal(identity)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0600))
	}
	if mode == "snapshot_tampered" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "approved-plan.md"), []byte("different plan"), 0o600))
	}
	if mode == "snapshot_missing" {
		require.NoError(t, os.Remove(filepath.Join(dir, "approved-plan.md")))
	}
}

func markApprovedRunTransition(t *testing.T, mode string, state *gaterun.OperationState) {
	t.Helper()
	if mode != "partial" {
		require.NoError(t, state.MarkTransitionApplied())
	}
}

func corruptApprovedRunResult(t *testing.T, mode, dir string) {
	t.Helper()
	if mode == "tampered" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "result.json"), []byte(`{"kind":"final"}`), 0o600))
	}
}

func prepareApprovedPlanEvidence(t *testing.T, mode string, scenario *bugApprovalScenario) {
	t.Helper()
	metadata, err := json.Marshal(map[string]string{"gate": "plan_review", "role": "success", "outcome_key": scenario.priorOutcome, "run_id": "approved-run", "operation_digest": scenario.digest})
	require.NoError(t, err)
	meta := string(metadata)
	scenario.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &meta}}}
	appendLaterIncompleteApproval(t, mode, &scenario.notes)
	if mode == "missing" {
		scenario.notes.items = nil
	}
	from, reason := "plan_review", gatepersist.BoundTransitionReason("plan_review", scenario.priorOutcome, "approved-run", scenario.digest)
	scenario.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 1, FromStatus: &from, ToStatus: "development", Notes: &reason}}}
	mutateApprovalHistory(mode, &scenario.history)
	mutateApprovedPlanSource(t, mode, scenario)
}

func mutateApprovalHistory(mode string, history *bugApprovalHistory) {
	if mode == "wrong_target" {
		history.items[0].ToStatus = "blocked"
	}
	if mode == "custom_target" {
		history.items[0].ToStatus = "triaged"
		intermediate := "triaged"
		history.items = append(history.items, &models.EntityHistory{ID: 2, FromStatus: &intermediate, ToStatus: "development"})
	}
	if mode == "invalidated" {
		history.items = append(history.items, &models.EntityHistory{ID: 2, ToStatus: "research"})
	}
}

func mutateApprovedPlanSource(t *testing.T, mode string, scenario *bugApprovalScenario) {
	t.Helper()
	if mode == "unapproved" {
		scenario.plan = []byte("plan v2\n")
		require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "docs/plan/plan.md"), scenario.plan, 0o600))
		scenario.hash = sha256.Sum256(scenario.plan)
	}
	if mode == "source_changed" {
		require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "docs/plan/plan.md"), []byte("unreviewed edit"), 0o600))
	}
	if mode == "baseline_changed" {
		scenario.baseline = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	}
}

func verifyModeSpecificPlan(t *testing.T, mode string, scenario *bugApprovalScenario) {
	t.Helper()
	if mode == "valid" {
		approved, err := ApprovedBugPlan(context.Background(), scenario.root, "", "B001", scenario.notes, scenario.history, nil, defaultBugSuccessTarget)
		require.NoError(t, err)
		require.Equal(t, []workercontrol.EvidenceRef{
			{Kind: "bug_repair_plan", Pointer: "docs/plan/plan.md", Summary: fmt.Sprintf("sha256:%x", scenario.hash)},
			{Kind: "bug_review_baseline", Pointer: scenario.baseline},
		}, approved.Evidence)
	}
	if mode == "missing_baseline" {
		_, err := ApprovedBugPlan(context.Background(), scenario.root, "", "B001", scenario.notes, scenario.history, nil, defaultBugSuccessTarget)
		require.Error(t, err)
	}
}

func newBugApprovalCoordinator(t *testing.T, mode string, scenario *bugApprovalScenario) (*fakeTransitioner, *fakeNoteWriter, *gatepersist.Coordinator) {
	t.Helper()
	status := &fakeTransitioner{status: map[string]string{"B001": "development"}}
	written := &fakeNoteWriter{}
	coord := gatepersist.NewCoordinator(written, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"development": true, "code_review": true}}, status, status, &fakeLeaseReleaser{}, status)
	coord.Admission = NewBugGateAdmission(scenario.notes, scenario.history)
	if mode == "custom_target" {
		coord.Admission = customTargetBugAdmission(scenario)
	}
	return status, written, coord
}

func customTargetBugAdmission(scenario *bugApprovalScenario) func(context.Context, gatepersist.Request) error {
	resolve := func(gate, outcome string) (string, bool) {
		if gate == "plan_review" && outcome == "pass" {
			return "triaged", true
		}
		return defaultBugSuccessTarget(gate, outcome)
	}
	return newBugGateAdmission(scenario.notes, scenario.history, func(value string) string { return value }, resolve, nil)
}

func ingestBugApprovalResult(mode string, scenario *bugApprovalScenario, coordinator *gatepersist.Coordinator) (*GateIngestResult, error) {
	currentEnvelope := bugApprovalEnvelopeCase(mode, scenario.hash, scenario.envelope(scenario.hash, "pass", scenario.baseline))
	return IngestGateResult(context.Background(), GateIngestRequest{
		EnvelopeBytes: currentEnvelope, Coordinator: coordinator, ProjectRoot: scenario.root, WorkingDir: scenario.root, RunID: "current-run",
		EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development",
		Session: gatepersist.Session{ID: "parent"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		Outcomes: map[string]string{"pass": "code_review"},
	})
}

func assertBugApprovalOutcome(t *testing.T, mode string, result *GateIngestResult, err error, status *fakeTransitioner, written *fakeNoteWriter) {
	t.Helper()
	if validBugApprovalMode(mode) {
		require.NoError(t, err)
		require.Equal(t, "code_review", result.ToStatus)
		return
	}
	require.Error(t, err)
	require.Equal(t, "development", status.status["B001"])
	require.Empty(t, written.notes)
}

func TestBugApprovalRoutingFailsClosedWithoutWorkflow(t *testing.T) {
	resolve := BugApprovalTargetResolver(nil)
	target, ok := resolve("plan_review", "pass")
	require.False(t, ok)
	require.Empty(t, target)
	admit := NewBugGateAdmissionForWorkflow(nil, nil, nil, nil)
	require.NotPanics(t, func() {
		require.NoError(t, admit(context.Background(), gatepersist.Request{EntityType: models.EntityTypeTask}))
	})
}
