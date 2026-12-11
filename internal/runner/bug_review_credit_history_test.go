package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func tc002Fixture(t *testing.T) *creditFixture {
	t.Helper()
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
	metadata, from := string(meta), "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "fail", req.RunID, digest)
	f.run, f.digest = req.RunID, digest
	f.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &metadata}}}
	f.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 2, FromStatus: &from, ToStatus: "development", Notes: &reason}}}
	tc004BindSummary(t, f)
	return f
}

func TestTC002ReasonedResumeInvalidatesEarlierPredecessor(t *testing.T) {
	f := tc002Fixture(t)
	marker := services.ReworkResumeMarker{RecordKind: services.ReworkResumeRecordKind, MarkerVersion: 1, EntityType: "bug", EntityKey: "B001", Status: "development", Reason: "review goal clarified", AuthorizesThroughNoteID: 1}
	raw, err := json.Marshal(marker)
	require.NoError(t, err)
	metadata, status, reason := string(raw), "development", "Human resumed automatic rework: review goal clarified"
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 3, NoteType: models.NoteTypeDecision, Content: reason, Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 3, FromStatus: &status, ToStatus: status, Notes: &reason})
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.ErrorContains(t, f.check(packet, f.credit(0)), "resume")
}

// Admission, not only the preview selector, must refuse a receipt that a later
// force postdates.
func TestTC002ForceAfterPredecessorReopensAtAdmission(t *testing.T) {
	f := tc002Fixture(t)
	status := "development"
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 3, FromStatus: &status, ToStatus: status, Forced: true})
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.ErrorContains(t, f.check(packet, f.credit(0)), "forced transition after predecessor")
}

func TestTC002ResumeBoundaryRespectsReviewCutoff(t *testing.T) {
	f := tc002Fixture(t)
	marker := services.ReworkResumeMarker{RecordKind: services.ReworkResumeRecordKind, MarkerVersion: 1, EntityType: "bug", EntityKey: "B001", Status: "development", Reason: "later", AuthorizesThroughNoteID: 1}
	raw, err := json.Marshal(marker)
	require.NoError(t, err)
	metadata, status, reason := string(raw), "development", "Human resumed automatic rework: later"
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 3, NoteType: models.NoteTypeDecision, Content: reason, Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 4, FromStatus: &status, ToStatus: status, Notes: &reason})
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.NoError(t, f.check(packet, f.acceptSuccessor(3, 2)))
	f.history.items, f.notes.items = f.history.items[:2], f.notes.items[:2]
	require.ErrorContains(t, f.check(packet, f.credit(0)), "resume")
	f.history.items = f.history.items[:1]
	require.ErrorContains(t, f.check(packet, f.credit(0)), "unbound")
}

func TestTC002UnrelatedBoundFailureWithoutFindingsPreservesCredit(t *testing.T) {
	for _, gate := range []string{"qa", "development"} {
		t.Run(gate, func(t *testing.T) {
			f := tc002Fixture(t)
			state, dir, digest := tc002AppendGateFailure(t, f, gate)
			packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
			require.NoError(t, f.check(packet, f.credit(0)))
			entry := f.history.items[1]
			f.history.items = f.history.items[:1]
			credit := f.credit(0)
			credit.route = func(source, outcome string) (string, gateresult.OutcomeRole, bool) {
				if source == "development" && outcome == "fail" {
					return "development", gateresult.RoleRouteRework, true
				}
				if source == "code_review" {
					return fixtureBugRoute(source, outcome)
				}
				return "", "", false
			}
			if gate == "development" {
				tc002CheckNoTransition(t, f, credit, packet, state, dir, digest)
			} else {
				require.Error(t, f.check(packet, credit))
			}
			f.history.items = append(f.history.items, entry)
			f.history.items[1].Notes = ptr(gatepersist.BoundTransitionReason(gate, "fail", gate+"-fail", strings.Repeat("0", 64)))
			require.Error(t, f.check(packet, f.credit(0)))
		})
	}
}

// tc002AppendGateFailure records an applied, finding-free failure of gate that
// returned the bug to development.
func tc002AppendGateFailure(t *testing.T, f *creditFixture, gate string) (*gaterun.OperationState, string, string) {
	t.Helper()
	data := []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"no findings"}}`)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", gate, gate, data)
	require.NoError(t, err)
	dir, err := gaterun.RunDir(f.root, gate+"-fail")
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: gate + "-fail", EntityKey: "B001", EntityType: "bug", SourceStatus: gate, Gate: gate, OperationDigest: digest})
	require.NoError(t, err)
	_, err = gaterun.CreateResult(dir, data)
	require.NoError(t, err)
	state := gaterun.NewOperationState(gate+"-fail", "B001", "bug", gate, gate, digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	sub := gaterun.DeriveSuboperationID(digest, "gate_summary", "gate_summary")
	state.AddCompletedSuboperation(sub)
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	content := "[" + gate + "] no findings"
	hash := sha256.Sum256([]byte("gate_summary\x00gate_summary\x00review\x00" + content + `{"record_kind":"gate_summary"}`))
	meta, err := json.Marshal(map[string]string{"record_kind": "gate_summary", "gate": gate, "role": "route_rework", "outcome_key": "fail", "run_id": gate + "-fail", "operation_digest": digest, "suboperation_id": sub, "content_digest": fmt.Sprintf("%x", hash)})
	require.NoError(t, err)
	metadata, from, reason := string(meta), gate, gatepersist.BoundTransitionReason(gate, "fail", gate+"-fail", digest)
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 3, NoteType: models.NoteType("review"), Content: content, Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 3, FromStatus: &from, ToStatus: "development", Notes: &reason})
	return state, dir, digest
}

func tc002CheckNoTransition(t *testing.T, f *creditFixture, credit *bugCredit, packet []byte, state *gaterun.OperationState, dir, digest string) {
	t.Helper()
	note := f.notes.items[1]
	metadata, content := *note.Metadata, note.Content
	require.NoError(t, f.check(packet, credit))
	credit.route = nil
	require.Error(t, f.check(packet, credit), "unknown route")
	credit.route = func(string, string) (string, gateresult.OutcomeRole, bool) {
		return "development", gateresult.RoleRouteRework, true
	}
	note.Content = "altered"
	require.Error(t, f.check(packet, credit), "wrong summary content")
	note.Content = content
	badRole := strings.Replace(metadata, `"role":"route_rework"`, `"role":"success"`, 1)
	note.Metadata = &badRole
	require.Error(t, f.check(packet, credit), "wrong role")
	badDigest := strings.Replace(metadata, digest, strings.Repeat("0", 64), 1)
	note.Metadata = &badDigest
	require.Error(t, f.check(packet, credit), "wrong digest")
	note.Metadata = &metadata
	f.notes.items = append(f.notes.items, note)
	credit.notes = f.notes
	require.Error(t, f.check(packet, credit), "duplicate summary")
	f.notes.items = f.notes.items[:2]
	credit.notes = f.notes
	state.PersistenceState = gaterun.PersistenceStateComplete
	require.NoError(t, state.Save(dir))
	require.NoError(t, f.check(packet, credit), "unapplied operation is ignored")
	state.OperationDigest = strings.Repeat("0", 64)
	require.NoError(t, state.Save(dir))
	require.Error(t, f.check(packet, credit), "unbound pending operation")
	state.OperationDigest = digest
	state.PersistenceState = gaterun.PersistenceStateTransitioned
	require.NoError(t, state.Save(dir))
}

func TestTC002ApprovedPlanDigestValidation(t *testing.T) {
	scenario := prepareBugApprovalScenario(t, "valid")
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", RunDir: filepath.Join(scenario.root, ".shark", "runs", "current")}
	summary := bugIntervalSummary{Gate: "plan_review", Role: "success", Outcome: scenario.priorOutcome, RunID: "approved-run", Digest: scenario.digest}
	data := scenario.envelope(scenario.hash, scenario.priorOutcome, scenario.baseline)
	same := fmt.Sprintf("%x", scenario.hash)
	require.NoError(t, checkIntervalPlan(context.Background(), req, scenario.dir, data, summary, same))
	require.ErrorContains(t, checkIntervalPlan(context.Background(), req, scenario.dir, data, summary, strings.Repeat("0", 64)), "plan changed")
}

func TestTC002UnscopedLaterGateFindingReopensCredit(t *testing.T) {
	data := []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"failure","findings":[{"severity":"major","class_key":"C","class_statement":"problem","fingerprint":"f","disposition":"open"}]}}`)
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001"}
	summary := bugIntervalSummary{Gate: "qa", Role: "route_rework", Outcome: "fail"}
	require.ErrorContains(t, (&bugCredit{}).checkIntervalResult(context.Background(), req, "", data, summary, ""), "finding scope")
}

func TestTC002ReplayIgnoresMalformedResumeAfterReviewCutoff(t *testing.T) {
	f := tc002Fixture(t)
	metadata := `{"record_kind":"human_rework_resume","marker_version":1,"entity_type":"bug","entity_key":"B001","status":"development","reason":"","authorizes_through_note_id":1}`
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 3, NoteType: models.NoteTypeDecision, Metadata: &metadata})
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.NoError(t, f.check(packet, f.acceptSuccessor(3, 2)))
	require.Error(t, f.check(packet, f.credit(0)))
}

func TestTC002ReplayRejectsMalformedMetadataBeforeAcceptedReview(t *testing.T) {
	f := tc002Fixture(t)
	metadata := `{"gate":5}`
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 2, NoteType: models.NoteType("review"), Metadata: &metadata})
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.ErrorContains(t, f.check(packet, f.acceptSuccessor(3, 3)), "invalid interval note")
}

// replayReq is the QA replay request the production caller builds.
func (f *creditFixture) replayReq() gatepersist.Request {
	return f.fixtureCurrentCapture(f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 }))
}

// addLaterResume records a human resume before the accepted review and the
// same-reason resume after it (the shape that made replay "ambiguous").
func (f *creditFixture) addResumes(t *testing.T, earlyHistoryID, laterHistoryID int64) {
	t.Helper()
	marker := services.ReworkResumeMarker{RecordKind: services.ReworkResumeRecordKind, MarkerVersion: 1, EntityType: "bug", EntityKey: "B001", Status: "development", Reason: "again", AuthorizesThroughNoteID: 1}
	raw, err := json.Marshal(marker)
	require.NoError(t, err)
	metadata, status, reason := string(raw), "development", "Human resumed automatic rework: again"
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: 3, NoteType: models.NoteTypeDecision, Content: reason, Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: earlyHistoryID, FromStatus: &status, ToStatus: status, Notes: &reason})
	if laterHistoryID != 0 {
		f.history.items = append(f.history.items, &models.EntityHistory{ID: laterHistoryID, FromStatus: &status, ToStatus: status, Notes: &reason})
	}
}

// TC-002 replay-window contract: the QA replay of an admitted carry must give
// the same answer whatever is recorded after the accepted review. Driven
// through reviewHistory/activeFindingHistory with the real index builder.
func TestTC002ReplayWindowContractThroughActiveFindingHistory(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		laterSummary, laterResume bool
	}{
		{"later summary application", true, false},
		{"later same-reason resume", false, true},
		{"both", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc002Fixture(t)
			if tc.laterResume {
				f.addResumes(t, 3, 9)
			}
			credit := f.acceptSuccessor(6, 5)
			if tc.laterSummary {
				f.history.items[0].ID = 7 // summary 1 applied only after the accepted review
			}
			_, err := credit.activeFindingHistory(context.Background(), f.replayReq())
			require.NoError(t, err)
		})
	}
}

// The admission-side consumer (requireSummaryTransition) must also accept a
// gate summary whose operation was applied only after the accepted review.
func TestTC002AdmissionAcceptsSummaryAppliedAfterAcceptedReview(t *testing.T) {
	f := tc002Fixture(t)
	tc002AppendGateFailure(t, f, "qa")
	credit := f.acceptSuccessor(6, 5)
	f.history.items[1].ID = 7
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.NoError(t, f.check(packet, credit))
}

func TestTC002ChangedPlanThenRevertedStillReopens(t *testing.T) {
	root := t.TempDir()
	planA, planB := []byte("original plan"), []byte("changed plan")
	commitTestBugPlan(t, root, "docs/plan/plan.md", planA)
	base := tc002GitHead(t, root)
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", RunDir: filepath.Join(root, ".shark", "runs", "current")}
	changedNote, changedEntry := tc002ApprovedPlan(t, req, "changed", 2, planB, base)
	revertedNote, revertedEntry := tc002ApprovedPlan(t, req, "reverted", 3, planA, base)
	credit := &bugCredit{normalize: func(s string) string { return s }}
	entries := []*models.EntityHistory{changedEntry, revertedEntry}
	notes := []*models.EntityNote{changedNote, revertedNote}
	hash := sha256.Sum256(planA)
	err := credit.checkIntervalEntries(context.Background(), req, &models.EntityHistory{ID: 1}, entries, notes, fmt.Sprintf("%x", hash))
	require.ErrorContains(t, err, "plan")
}

func tc002GitHead(t *testing.T, root string) string {
	t.Helper()
	data, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

func tc002ApprovedPlan(t *testing.T, req gatepersist.Request, run string, id int64, plan []byte, base string) (*models.EntityNote, *models.EntityHistory) {
	t.Helper()
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	commitTestBugPlan(t, root, "docs/plan/plan.md", plan)
	hash := sha256.Sum256(plan)
	data := approvedPlanEnvelope(hash, "pass", base)
	dir, err := gaterun.RunDir(root, run)
	require.NoError(t, err)
	planRoot, commit, blob, err := bugPlanProvenance(context.Background(), gatepersist.Request{RunDir: dir, EnvelopeJSON: data})
	require.NoError(t, err)
	digest, err := gaterun.ComputeBoundOperationDigest("B001", "bug", "plan_review", "plan_review", data, planRoot, commit, blob)
	require.NoError(t, err)
	require.NoError(t, retainBugPlanCommit(context.Background(), gatepersist.Request{RunDir: dir, RunID: run, PlanCommit: commit}))
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: run, EntityKey: "B001", EntityType: "bug", SourceStatus: "plan_review", Gate: "plan_review", OperationDigest: digest, PlanRoot: planRoot, PlanCommit: commit, PlanBlob: blob})
	require.NoError(t, err)
	_, err = gaterun.CreateResult(dir, data)
	require.NoError(t, err)
	_, err = gaterun.CreateApprovedPlan(dir, plan)
	require.NoError(t, err)
	state := gaterun.NewOperationState(run, "B001", "bug", "plan_review", "plan_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	meta, err := json.Marshal(bugIntervalSummary{RecordKind: "gate_summary", Gate: "plan_review", Role: "success", Outcome: "pass", RunID: run, Digest: digest})
	require.NoError(t, err)
	metadata, from, reason := string(meta), "plan_review", gatepersist.BoundTransitionReason("plan_review", "pass", run, digest)
	return &models.EntityNote{ID: id, Metadata: &metadata}, &models.EntityHistory{ID: id, FromStatus: &from, ToStatus: "development", Notes: &reason}
}

func TestTC002LaterV2PacketFindingReopensCredit(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	req := tc001CoverageFixtureResult(t, t.TempDir(), scope, true, "v2fail")
	require.ErrorContains(t, recordFailedReviewCoverage(context.Background(), req, nil), "version 3")
	summary := bugIntervalSummary{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID}
	require.Error(t, (&bugCredit{}).checkIntervalResult(context.Background(), req, req.RunDir, req.EnvelopeJSON, summary, scope.RepairPlanSHA256))
}

func TestTC002UnvalidatedLaterReviewCannotProveFindingAbsence(t *testing.T) {
	req := tc001CoverageFixture(t)
	summary := bugIntervalSummary{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID}
	err := (&bugCredit{}).checkIntervalResult(context.Background(), req, req.RunDir, req.EnvelopeJSON, summary, "")
	require.Error(t, err)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	require.NoError(t, (&bugCredit{}).checkIntervalResult(context.Background(), req, req.RunDir, req.EnvelopeJSON, summary, ""))
}
