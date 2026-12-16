package gatepersist

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

const mainEntityKey = "T-E34-F05-999"

// fixtureResult builds a structurally-valid GateResult with one finding and
// one kickback targeting a different task entity — exercising the persisted
// note kinds plus the kickback step in one fixture.
func fixtureResult() *gateresult.GateResult {
	return &gateresult.GateResult{
		SchemaVersion: gateresult.SchemaVersion1,
		Summary:       "two findings found, one fixed via sweep",
		Findings: []gateresult.Finding{
			{
				Severity:       "high",
				ClassKey:       "missing-error-wrap",
				ClassStatement: "errors are dropped instead of wrapped",
				Fingerprint:    "fp-001",
				AffectedIDs:    []string{"AC-1"},
				Disposition:    gateresult.DispositionFixed,
			},
		},
		Kickbacks: []gateresult.Kickback{
			{EntityKey: "T-E34-F05-100", TargetStatus: "blocked", Reason: "needs rework on the caller"},
		},
	}
}

func envelopeFor(result *gateresult.GateResult) json.RawMessage {
	envelope := map[string]interface{}{
		"kind":                "final",
		"recommended_outcome": "fail",
		"gate_result":         result,
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		panic(err)
	}
	return data
}

func baseRequest(t *testing.T, runDir string) Request {
	t.Helper()
	result := fixtureResult()
	return Request{
		RunDir:       runDir,
		RunID:        "run-001",
		EntityKey:    mainEntityKey,
		EntityType:   models.EntityTypeTask,
		SourceStatus: "in_review",
		Gate:         "code_review",
		Session:      Session{ID: "sess-1", Agent: "reviewer-agent"},
		EnvelopeJSON: envelopeFor(result),
		Result:       result,
		Role:         gateresult.RoleKickbackRework,
		OutcomeKey:   "fail",
		TargetStatus: "ready_for_qa",
	}
}

// newTestRunDir builds a run directory in the shape gaterun.AcquireRunLock's
// no-follow ancestor verification requires (<project-root>/.shark/runs/<run
// id>), via gaterun.RunDir itself -- the same primitive every real caller
// (gate_ingest.go) uses to derive RunDir, rather than handing Persist a bare
// t.TempDir() path gaterun's symlink-hardened lock acquisition now rejects
// outright as "not a recognized run directory."
func newTestRunDir(t *testing.T) string {
	t.Helper()
	dir, err := gaterun.RunDir(t.TempDir(), "run-001")
	if err != nil {
		t.Fatalf("gaterun.RunDir: %v", err)
	}
	return dir
}

func newTestCoordinator(w *fakeWorld, v StatusValidator) *Coordinator {
	coordinator := NewCoordinator(w, w, w, v, w, w, w, newFakeIdentityResolver())
	coordinator.QuestionBlocker = newFakeQuestionBlocker()
	if routes, ok := v.(ReworkRouteResolver); ok {
		w.reworkRoutes = routes
	}
	return coordinator
}

func defaultValidator() *fakeStatusValidator {
	return newFakeStatusValidator().allow(models.EntityTypeTask, "todo", "in_review", "ready_for_qa", "completed", "blocked", "development").
		route(models.EntityTypeTask, "todo", "fail", "blocked").
		route(models.EntityTypeTask, "completed", "fail", "blocked").
		route(models.EntityTypeTask, "blocked", "fail", "development")
}

func TestPersist_OrderingAndContent(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, runDir)
	req.RetirementConfirmed = true
	req.RunConcluded = true

	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.PersistenceComplete)
	require.True(t, res.TransitionApplied)
	require.True(t, res.Transitioned)
	require.Equal(t, "ready_for_qa", res.ToStatus)
	require.True(t, res.LeaseReleased)
	require.Len(t, res.CompletedSuboperations, 3)

	assertOrderingNotesAndTransitions(t, world)
}

func assertOrderingNotesAndTransitions(t *testing.T, world *fakeWorld) {
	t.Helper()
	notes := world.notes
	require.Len(t, notes, 2)
	require.Equal(t, models.NoteType(noteTypeReview), notes[0].NoteType)
	require.Equal(t, models.NoteType(noteTypeReviewFinding), notes[1].NoteType)

	findingMeta, _ := decodeMetadata(*notes[1].Metadata)
	for _, want := range []string{metaSeverity, metaClassKey, metaClassStatement, metaFingerprint, metaDisposition, metaParentSession} {
		require.Contains(t, findingMeta, want)
	}
	require.Equal(t, "sess-1", findingMeta[metaParentSession])

	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
	require.Equal(t, "ready_for_qa", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	require.Len(t, world.transitionCalls, 2)
	require.Equal(t, "T-E34-F05-100", world.transitionCalls[0].entityKey)
	require.Equal(t, mainEntityKey, world.transitionCalls[1].entityKey)
	require.Len(t, world.releaseCalls, 1)
}

func TestPersist_KickbackRoutesTerminalChildWithoutForce(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "completed")
	coord := newTestCoordinator(world, defaultValidator())

	_, err := coord.Persist(context.Background(), baseRequest(t, runDir))
	require.NoError(t, err)
	require.NotEmpty(t, world.transitionCalls)
	kickback := world.transitionCalls[0]
	require.Equal(t, "completed", kickback.guard.FromStatus)
	require.Equal(t, "sess-1", kickback.guard.SessionID)
	require.Equal(t, "fail", kickback.guard.Outcome)
}

func TestPersist_KickbackRoutesNonterminalChildFromConfiguredOutcome(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	coord := newTestCoordinator(world, defaultValidator())

	_, err := coord.Persist(context.Background(), baseRequest(t, runDir))
	require.NoError(t, err)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
	require.Equal(t, "fail", world.transitionCalls[0].guard.Outcome)
}

func TestPersist_KickbackDerivesTargetStatusWhenOmitted(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, runDir)
	req.Result.Kickbacks[0].TargetStatus = ""
	req.EnvelopeJSON = envelopeFor(req.Result)

	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
}

func TestPersist_KickbackTargetAssertionMismatchHasNoEffects(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, runDir)
	req.Result.Kickbacks[0].TargetStatus = "development"
	req.EnvelopeJSON = envelopeFor(req.Result)

	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "does not match configured route")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
	require.Empty(t, world.releaseCalls)
	_, identityExists, identityErr := gaterun.ReadIdentity(runDir)
	require.NoError(t, identityErr)
	require.False(t, identityExists, "a fresh result blocked by a Question must not leave replay artifacts")
}

func TestPersist_OpenQuestionStopsBeforeAnyKickbackResultEffects(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	blocker := newFakeQuestionBlocker()
	blocker.setBlocked(models.EntityTypeTask, "T-E34-F05-101", "Q001")
	coord.QuestionBlocker = blocker
	req := baseRequest(t, runDir)
	req.Result.Kickbacks = append(req.Result.Kickbacks, gateresult.Kickback{
		EntityKey: "T-E34-F05-101", TargetStatus: "blocked", Reason: "second child needs rework",
	})
	req.EnvelopeJSON = envelopeFor(req.Result)

	_, err := coord.Persist(context.Background(), req)
	var blocked *KickbackQuestionBlockedError
	require.ErrorAs(t, err, &blocked)
	require.Equal(t, "Q001", blocked.QuestionKey)
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
	require.Empty(t, world.releaseCalls)
}

func TestPersist_ResumeReconcilesCommittedKickbackBeforeRerouting(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	world.failTransitionTo["task|T-E34-F05-100|blocked"] = true
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, runDir)

	_, err := coord.Persist(context.Background(), req)
	require.Error(t, err)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])

	// The child's new live state would now route fail to development. The
	// committed history token must be reconciled first and the applied child
	// must retain the original blocked destination.
	_, err = coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
	require.Len(t, world.history[historyKey(models.EntityTypeTask, "T-E34-F05-100")], 1)
}

func TestPersist_ResumeQuestionHoldStopsPendingKickbacksAndParent(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-101", "todo")
	world.failTransitionTo["task|T-E34-F05-100|blocked"] = true
	coord := newTestCoordinator(world, defaultValidator())
	blocker := newFakeQuestionBlocker()
	coord.QuestionBlocker = blocker
	req := baseRequest(t, runDir)
	req.Result.Kickbacks = append(req.Result.Kickbacks, gateresult.Kickback{
		EntityKey: "T-E34-F05-101", TargetStatus: "blocked", Reason: "second child needs rework",
	})
	req.EnvelopeJSON = envelopeFor(req.Result)

	_, err := coord.Persist(context.Background(), req)
	require.Error(t, err)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])

	blocker.setBlocked(models.EntityTypeTask, "T-E34-F05-101", "Q002")
	blocker.setBlocked(models.EntityTypeTask, "T-E34-F05-100", "Q001")
	_, err = coord.Persist(context.Background(), req)
	var blocked *KickbackQuestionBlockedError
	require.ErrorAs(t, err, &blocked)
	require.Equal(t, "Q002", blocked.QuestionKey)
	require.Equal(t, "todo", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-101")])
	require.Equal(t, "in_review", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])

	// Clearing the hold must let this same bound result resume. The first
	// kickback was already committed before the hold appeared, so replay must
	// reconcile it and apply each remaining operation exactly once.
	blocker.setBlocked(models.EntityTypeTask, "T-E34-F05-100", "")
	blocker.setBlocked(models.EntityTypeTask, "T-E34-F05-101", "")
	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.Equal(t, "ready_for_qa", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	for _, entityKey := range []string{"T-E34-F05-100", "T-E34-F05-101"} {
		calls := 0
		for _, call := range world.transitionCalls {
			if call.entityKey == entityKey {
				calls++
			}
		}
		require.Equal(t, 1, calls, "kickback %s must be applied exactly once", entityKey)
	}
}

func TestPersist_ParentLeaseLossAfterCommittedPrefixStopsAndResumes(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-101", "todo")
	world.failReworkAt = 2
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, runDir)
	req.Result.Kickbacks = append(req.Result.Kickbacks, gateresult.Kickback{
		EntityKey: "T-E34-F05-101", TargetStatus: "blocked", Reason: "second child needs rework",
	})
	req.EnvelopeJSON = envelopeFor(req.Result)

	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "parent lease was lost")
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
	require.Equal(t, "todo", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-101")])
	require.Equal(t, "in_review", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	require.Len(t, world.transitionCalls, 1, "only the authorized first child transition should commit")

	// A newly claimed parent session may resume the same bound result.
	// Reconciliation must preserve the committed first child while the new
	// live lease authorizes the pending second child and parent transition.
	world.failReworkAt = 0
	req.Session.ID = "sess-2"
	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-101")])
	require.Equal(t, "ready_for_qa", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	firstChildCalls := 0
	for _, call := range world.transitionCalls {
		if call.entityKey == "T-E34-F05-100" {
			firstChildCalls++
		}
		if call.entityKey == "T-E34-F05-101" {
			require.Equal(t, "sess-2", call.guard.SessionID)
		}
	}
	require.Equal(t, 1, firstChildCalls)
}

func TestPersist_EvidenceFoldedIntoGateSummaryNote(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	req.Evidence = json.RawMessage(`[{"kind":"command","pointer":"artifacts/test.log","summary":"go test ./...","exit_code":0}]`)

	if _, err := coord.Persist(context.Background(), req); err != nil {
		t.Fatalf("Persist: %v", err)
	}
	if len(world.notes) == 0 {
		t.Fatalf("expected at least the gate-summary note")
	}
	summaryMeta, ok := decodeMetadata(*world.notes[0].Metadata)
	if !ok {
		t.Fatalf("expected gate-summary note metadata to decode")
	}
	evidence, ok := summaryMeta[metaEvidence].([]interface{})
	if !ok || len(evidence) != 1 {
		t.Fatalf("expected gate-summary note metadata to carry the evidence array, got %v", summaryMeta[metaEvidence])
	}
}

func TestPersist_FailureInjectionResumesWithoutDuplicates(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	req := baseRequest(t, runDir)

	// Inject a "crash" right after the finding note is durably committed,
	// before operation-state.json would record it.
	findingContentStr := findingContent(req.Result.Findings[0])
	world.failNoteContent[noteTypeReviewFinding+"|"+findingContentStr] = true

	coord := newTestCoordinator(world, defaultValidator())
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatalf("expected injected failure to surface as an error")
	}
	if len(world.notes) != 2 {
		t.Fatalf("expected the gate-summary and finding notes to have committed durably despite the injected error, got %d", len(world.notes))
	}

	// Resume: same run dir/run ID, same request. The already-durable summary
	// and finding notes must be reconciled, not rewritten.
	req2 := baseRequest(t, runDir)
	req2.RetirementConfirmed = true
	req2.RunConcluded = true
	res, err := coord.Persist(context.Background(), req2)
	if err != nil {
		t.Fatalf("resume Persist: %v", err)
	}
	if !res.TransitionApplied || !res.LeaseReleased {
		t.Fatalf("expected resume to complete transition and release, got %+v", res)
	}
	if len(world.notes) != 2 {
		t.Fatalf("expected exactly 2 notes total after resume (no duplicates), got %d", len(world.notes))
	}
	if len(world.transitionCalls) != 2 {
		t.Fatalf("expected exactly 2 transition calls total (kickback + main), got %d", len(world.transitionCalls))
	}
}

func TestPersist_KickbackFailureInjectionResumesWithoutReapplying(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	req := baseRequest(t, runDir)

	world.failTransitionTo[string(models.EntityTypeTask)+"|T-E34-F05-100|blocked"] = true

	coord := newTestCoordinator(world, defaultValidator())
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatalf("expected injected kickback failure to surface as an error")
	}
	if got := world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")]; got != "blocked" {
		t.Fatalf("expected kickback status change to have committed despite injected error, got %q", got)
	}

	req2 := baseRequest(t, runDir)
	req2.RetirementConfirmed = true
	if _, err := coord.Persist(context.Background(), req2); err != nil {
		t.Fatalf("resume Persist: %v", err)
	}
	kickbackCalls := 0
	for _, c := range world.transitionCalls {
		if c.entityKey == "T-E34-F05-100" {
			kickbackCalls++
		}
	}
	if kickbackCalls != 1 {
		t.Fatalf("expected exactly 1 kickback transition call across both attempts (no reapplication), got %d", kickbackCalls)
	}
}

func TestPersist_ConflictingReplayRejected(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err != nil {
		t.Fatalf("first Persist: %v", err)
	}

	// A different result under the same run_id/run dir must be rejected,
	// not silently applied over the accepted first-writer bytes.
	differentResult := fixtureResult()
	differentResult.Summary = "a completely different summary"
	req2 := req
	req2.Result = differentResult
	req2.EnvelopeJSON = envelopeFor(differentResult)

	_, err := coord.Persist(context.Background(), req2)
	if err == nil {
		t.Fatalf("expected conflicting replay to be rejected")
	}
	if !gaterun.IsConflict(err) {
		t.Fatalf("expected a gaterun.ConflictError, got %v", err)
	}
	if len(world.notes) != 2 {
		t.Fatalf("conflicting replay must not add or change any note, got %d notes", len(world.notes))
	}
}

// TestPersist_CrossEntityRunIDBindingRejected is the UAT-3-1 regression.
// UAT-3-1's fix guidance: "Add a recovery test that attempts X's pre-state
// artifact with Y's valid claim and proves zero notes, kickbacks, or
// transitions on Y."
//
// It reproduces the exact crash window the finding named: entity X's worker
// durably commits identity.json and result.json (gaterun.CreateIdentity then
// gaterun.CreateResult — the same order gatepersist.Coordinator.Persist now
// uses) but crashes before operation-state.json is ever written
// (gaterun.DecideResume's nil-State ResumeActionResumeNextOperation case).
// Entity Y then attempts to Persist under the SAME run_id/run directory,
// re-supplying X's own already-durable envelope bytes unchanged — exactly
// what run_resume.go's resumeGateIngestForUninitializedState does with
// decision.Result (never new caller-supplied bytes). Before the fix, nothing
// stopped gatepersist.Coordinator.Persist's !exists branch from binding a
// fresh OperationState to Y's identity and applying X's envelope under Y's
// own outcome/kickback role mapping; the fix's CreateIdentity call must
// reject this before any target write.
func TestPersist_CrossEntityRunIDBindingRejected(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	foreignEntityKey := "T-E34-F05-777"
	world.setStatus(models.EntityTypeTask, foreignEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	reqX := baseRequest(t, runDir)

	// Simulate entity X's worker crashing in the create-once-result/
	// before-state-init window: identity.json and result.json are durably
	// committed, operation-state.json never is.
	digestX, err := gaterun.ComputeOperationDigest(reqX.EntityKey, string(reqX.EntityType), reqX.SourceStatus, reqX.Gate, reqX.EnvelopeJSON)
	if err != nil {
		t.Fatalf("compute digest for X: %v", err)
	}
	if _, err := gaterun.CreateIdentity(runDir, gaterun.RunIdentity{
		RunID:           reqX.RunID,
		EntityKey:       reqX.EntityKey,
		EntityType:      string(reqX.EntityType),
		SourceStatus:    reqX.SourceStatus,
		Gate:            reqX.Gate,
		OperationDigest: digestX,
	}); err != nil {
		t.Fatalf("simulate identity bind for X: %v", err)
	}
	if _, err := gaterun.CreateResult(runDir, []byte(reqX.EnvelopeJSON)); err != nil {
		t.Fatalf("simulate result commit for X: %v", err)
	}

	// Entity Y (a different, but otherwise validly claimed/authorized
	// entity) now attempts to Persist the SAME run_id/run directory with
	// X's own durable envelope bytes, under Y's own EntityKey/EntityType.
	// This must be rejected before any note, kickback, or transition on Y.
	reqY := reqX
	reqY.EntityKey = foreignEntityKey

	_, err = coord.Persist(context.Background(), reqY)
	if err == nil {
		t.Fatal("expected cross-entity run_id rebinding to be rejected")
	}
	if !gaterun.IsConflict(err) {
		t.Fatalf("expected a gaterun.ConflictError for the identity mismatch, got %v", err)
	}
	if len(world.notes) != 0 {
		t.Fatalf("rejected cross-entity Persist must add zero notes on Y, got %d notes", len(world.notes))
	}
	got, statusErr := world.CurrentStatus(context.Background(), models.EntityTypeTask, foreignEntityKey)
	if statusErr != nil {
		t.Fatalf("CurrentStatus: %v", statusErr)
	}
	if got != "in_review" {
		t.Fatalf("rejected cross-entity Persist must not transition Y, got status %q", got)
	}
}

// TestPersist_IdentityBindsFullReplayContextMatchingOperationState is the
// UAT round 3+4 (note #2926) fix's core guarantee: gatepersist.Coordinator.
// Persist's identity.json binding (gaterun.CreateIdentity) and its
// operation-state.json (gaterun.NewOperationState) must never disagree on
// SourceStatus/Gate/OperationDigest for the same run_id, because both are
// computed from the SAME single gaterun.ComputeOperationDigest call inside
// Persist. Before the fix, identity.json only recorded EntityKey/EntityType,
// so this equality could never even be checked at resume time.
func TestPersist_IdentityBindsFullReplayContextMatchingOperationState(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	req.RetirementConfirmed = true
	_, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)

	identity, exists, err := gaterun.ReadIdentity(runDir)
	require.NoError(t, err)
	require.True(t, exists)

	state, exists, err := gaterun.LoadOperationState(runDir)
	require.NoError(t, err)
	require.True(t, exists)

	require.Equal(t, state.EntityKey, identity.EntityKey)
	require.Equal(t, state.EntityType, identity.EntityType)
	require.Equal(t, state.SourceStatus, identity.SourceStatus)
	require.Equal(t, state.Gate, identity.Gate)
	require.NotEmpty(t, identity.OperationDigest)
	require.Equal(t, state.OperationDigest, identity.OperationDigest)
}

func countMainTransitions(calls []transitionCall) int {
	n := 0
	for _, c := range calls {
		if c.entityKey == mainEntityKey {
			n++
		}
	}
	return n
}

func TestPersist_TransitionAppliedThenReleaseGatedOnRetirement(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	req.RetirementConfirmed = false
	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.False(t, res.LeaseReleased)
	require.Empty(t, world.releaseCalls)
	require.Equal(t, 1, countMainTransitions(world.transitionCalls))

	req2 := baseRequest(t, runDir)
	req2.RetirementConfirmed = true
	req2.RunConcluded = true
	res2, err := coord.Persist(context.Background(), req2)
	require.NoError(t, err)
	require.True(t, res2.LeaseReleased)
	require.Equal(t, 1, countMainTransitions(world.transitionCalls))
	require.Equal(t, "ready_for_qa", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
}

// TestPersist_LeaseHeldAcrossSequentialGateStagesUntilRunConcludes is the
// direct regression test for the round-2 UAT rejection (F-1's lease-release
// sibling): a synchronous core-runner dispatch retires its worker process
// (RetirementConfirmed=true) at the end of EVERY stage of a multi-stage
// `shark run`, not just the last one. Before this fix, coordinator.go
// released the lease on the first such stage while the caller's loop went on
// to dispatch a second stage for the same entity/session under a lease it no
// longer held. The lease must stay held across stage 1 (worker retired, run
// not concluding) and release only once stage 2 confirms the run itself is
// concluding.
func TestPersist_LeaseHeldAcrossSequentialGateStagesUntilRunConcludes(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	// Stage 1: the dispatched worker process has retired, but the
	// core-runner loop is about to dispatch a further stage for this same
	// entity under the same lease -- the run has NOT concluded.
	req := baseRequest(t, runDir)
	req.RetirementConfirmed = true
	req.RunConcluded = false
	res, err := coord.Persist(context.Background(), req)
	if err != nil {
		t.Fatalf("stage 1 Persist: %v", err)
	}
	if res.LeaseReleased || len(world.releaseCalls) != 0 {
		t.Fatalf("expected the lease to remain held after stage 1 despite RetirementConfirmed=true, got %+v (releaseCalls=%d)", res, len(world.releaseCalls))
	}

	// Stage 2: the run genuinely concludes now.
	req2 := baseRequest(t, runDir)
	req2.RetirementConfirmed = true
	req2.RunConcluded = true
	res2, err := coord.Persist(context.Background(), req2)
	if err != nil {
		t.Fatalf("stage 2 Persist: %v", err)
	}
	if !res2.LeaseReleased || len(world.releaseCalls) != 1 {
		t.Fatalf("expected the lease released exactly once once the run concludes, got %+v (releaseCalls=%d)", res2, len(world.releaseCalls))
	}
}

// TestPersist_AlreadyTransitionedResumeFailsClosedOnDivergedStatus proves the
// already-transitioned resume path (architecture.md step 8: "it must not
// repeat the transition") verifies the live target rather than blindly
// re-applying it: if something else moved the entity away from
// TargetStatus between the first and second Persist call, the second call
// must fail rather than silently transitioning it again from wherever it
// now is.
func TestPersist_AlreadyTransitionedResumeFailsClosedOnDivergedStatus(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err != nil {
		t.Fatalf("first Persist: %v", err)
	}
	if world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)] != "ready_for_qa" {
		t.Fatalf("setup: expected main entity at ready_for_qa after first Persist")
	}

	// Something external (a human `status set --force`, a cascade) moves the
	// entity away from the recorded target between calls.
	world.setStatus(models.EntityTypeTask, mainEntityKey, "todo")

	req2 := baseRequest(t, runDir)
	req2.RetirementConfirmed = true
	if _, err := coord.Persist(context.Background(), req2); err == nil {
		t.Fatalf("expected the already-transitioned resume to fail closed on a diverged live status")
	}

	mainTransitions := 0
	for _, c := range world.transitionCalls {
		if c.entityKey == mainEntityKey {
			mainTransitions++
		}
	}
	if mainTransitions != 1 {
		t.Fatalf("expected the verify-only path to never call Transition again, got %d main-transition calls", mainTransitions)
	}
	if len(world.releaseCalls) != 0 {
		t.Fatalf("expected no lease release when verification fails closed")
	}
}

// TestPersist_PreTransitionFailsClosedOnDivergedSourceStatus is F-3
// (T-E34-F05-004 rework): the pre-transition path must verify the main
// entity's live status equals the recorded SourceStatus (or, for a resumed
// call landing between Transition returning and MarkTransitionApplied's
// save, TargetStatus) before transitioning — REQ-F-002's "transition
// exactly once from the recorded source." Without this check, a kickback
// note or another concurrent writer that moved the entity off "in_review"
// between dispatch and this Persist call would still be blindly
// transitioned from wherever it now sits.
func TestPersist_PreTransitionFailsClosedOnDivergedSourceStatus(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	// Diverged: SourceStatus is "in_review" (baseRequest), but something
	// else already moved the entity to "blocked" before this Persist call.
	world.setStatus(models.EntityTypeTask, mainEntityKey, "blocked")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatalf("expected Persist to fail closed when the live status diverges from the recorded source status")
	}

	// The kickback transition is part of the six-step persistence order,
	// which runs (and durably commits) before the main-entity transition's
	// source-status check — only the *main* transition is guarded here.
	mainTransitions := 0
	for _, c := range world.transitionCalls {
		if c.entityKey == mainEntityKey {
			mainTransitions++
		}
	}
	if mainTransitions != 0 {
		t.Fatalf("expected no main-entity transition call before the source-status check, got %d: %+v", mainTransitions, world.transitionCalls)
	}
}

// TestPersist_PreTransitionAcceptsTargetStatusFromResumedCall covers the
// crash window between Transition returning (coordinator.go's Complete
// branch) and MarkTransitionApplied's state.Save: a resumed call whose
// sidecar still reads PersistenceStateComplete must not fail closed just
// because the entity is already durably sitting at TargetStatus from the
// call that crashed before recording it.
func TestPersist_PreTransitionAcceptsTargetStatusFromResumedCall(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	// The entity is already at TargetStatus ("ready_for_qa") — as if a
	// prior call applied the transition but crashed before
	// MarkTransitionApplied's state.Save.
	world.setStatus(models.EntityTypeTask, mainEntityKey, "ready_for_qa")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	req.RetirementConfirmed = true
	res, err := coord.Persist(context.Background(), req)
	if err != nil {
		t.Fatalf("expected Persist to accept the entity already at TargetStatus, got error: %v", err)
	}
	if !res.TransitionApplied || res.ToStatus != "ready_for_qa" {
		t.Fatalf("expected transition applied to ready_for_qa, got %+v", res)
	}
}

func TestPersist_KickbackTargetingMainEntityRejected(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t, runDir)
	req.Result.Kickbacks[0].EntityKey = mainEntityKey
	req.EnvelopeJSON = envelopeFor(req.Result)

	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatalf("expected a kickback targeting the main entity to be rejected")
	}
	if len(world.notes) != 0 {
		t.Fatalf("expected no partial mutation when kickback validation fails, got %d notes", len(world.notes))
	}
}

func TestPersist_InvalidKickbackTargetStatusRejectedWithoutPartialMutation(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	// Validator does not allow "todo" for task -- only ready_for_qa/completed.
	v := newFakeStatusValidator().allow(models.EntityTypeTask, "in_review", "ready_for_qa", "completed")
	coord := newTestCoordinator(world, v)

	req := baseRequest(t, runDir)
	_, err := coord.Persist(context.Background(), req)
	if err == nil {
		t.Fatalf("expected invalid kickback target status to be rejected")
	}
	var kerr *KickbackValidationError
	if !asKickbackValidationError(err, &kerr) {
		t.Fatalf("expected a *KickbackValidationError, got %v (%T)", err, err)
	}
	if len(world.notes) != 0 || len(world.transitionCalls) != 0 {
		t.Fatalf("expected no writes at all before kickback validation, got %d notes, %d transitions", len(world.notes), len(world.transitionCalls))
	}

	// Kickback validation runs before this run_id ever accepts a durable
	// result, so a rejected kickback must not permanently burn the run_id
	// under gaterun.CreateResult's create-once/no-rewrite contract: a caller
	// can retry the SAME run_id with a corrected envelope.
	if _, exists, _ := gaterun.ReadResult(runDir); exists {
		t.Fatalf("expected no result.json to have been accepted before kickback validation ran")
	}
	if _, exists, _ := gaterun.LoadOperationState(runDir); exists {
		t.Fatalf("expected no operation-state.json to exist before kickback validation ran")
	}
}

func asKickbackValidationError(err error, target **KickbackValidationError) bool {
	if e, ok := err.(*KickbackValidationError); ok {
		*target = e
		return true
	}
	return false
}

func TestPersist_RequiresRunDirEntityFileSystem(t *testing.T) {
	tmp := t.TempDir()
	// A run dir under a plain file (not a directory) must fail closed rather
	// than silently succeeding or corrupting an unrelated path.
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	world := newFakeWorld()
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, filepath.Join(blocker, "run-1"))
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatalf("expected acquiring a run lock under a non-directory path to fail")
	}
}

// ─── UAT round-2 Finding 1: ClaimVerifier re-check closes the TOCTOU window ───
//
// These tests exercise Coordinator.Persist directly (not through run.go's
// verifyClaimSession, which only runs once at the CLI-command layer before
// this coordinator is even built). fakeClaimVerifier.claims lets a test
// script a DIFFERENT claim answer for Persist's own Get() call than
// whatever a prior, separate verifyClaimSession-style check would have
// seen -- simulating a claim that expired or was force-reclaimed in the
// window between that earlier check and Persist's actual writes.

func TestPersist_ClaimVerifierNil_SkipsReCheck_BackwardCompatible(t *testing.T) {
	// Every other Persist test in this file relies on this: a Coordinator
	// built without ClaimVerifier (the zero value, nil) must behave exactly
	// as before this fix -- no re-check, no new failure mode.
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	if coord.ClaimVerifier != nil {
		t.Fatalf("expected ClaimVerifier to default to nil")
	}

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err != nil {
		t.Fatalf("Persist with nil ClaimVerifier: %v", err)
	}
}

func TestPersist_ClaimVerifier_SessionNoLongerMatchesRejectedWithoutWrites(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{
		claims: []*models.EntityClaim{
			// The claim now belongs to a DIFFERENT session than req.Session.ID
			// ("sess-1", from baseRequest) -- as if a second caller force-
			// reclaimed the entity after run.go's own check passed but before
			// this Persist call ran.
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "a-different-reclaiming-session", LastHeartbeat: time.Now().UTC()},
		},
	}

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatal("expected Persist to reject a session that no longer matches the active claim")
	} else if !strings.Contains(err.Error(), "no longer matches") {
		t.Fatalf("error = %v, want a message naming the session mismatch", err)
	}

	if len(world.notes) != 0 || len(world.transitionCalls) != 0 {
		t.Fatalf("expected ZERO writes on a rejected re-check, got %d notes and %d transitions", len(world.notes), len(world.transitionCalls))
	}
}

func TestPersist_ClaimVerifier_ExpiredRejectedWithoutWrites(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{
		ttl: time.Minute,
		claims: []*models.EntityClaim{
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "sess-1", LastHeartbeat: time.Now().UTC().Add(-time.Hour)},
		},
	}

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatal("expected Persist to reject an expired claim session")
	} else if !strings.Contains(err.Error(), "expired") {
		t.Fatalf("error = %v, want a message naming the expired claim", err)
	}

	if len(world.notes) != 0 || len(world.transitionCalls) != 0 {
		t.Fatalf("expected ZERO writes on a rejected re-check, got %d notes and %d transitions", len(world.notes), len(world.transitionCalls))
	}
}

func TestPersist_ClaimVerifier_NoActiveClaimRejectedWithoutWrites(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{claims: []*models.EntityClaim{nil}}

	req := baseRequest(t, runDir)
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatal("expected Persist to reject with no active claim")
	} else if !strings.Contains(err.Error(), "no active claim") {
		t.Fatalf("error = %v, want a message naming the missing claim", err)
	}

	if len(world.notes) != 0 || len(world.transitionCalls) != 0 {
		t.Fatalf("expected ZERO writes on a rejected re-check, got %d notes and %d transitions", len(world.notes), len(world.transitionCalls))
	}
}

// TestPersist_ClaimVerifier_TOCTOUWindowClosed is the direct regression
// test for UAT round-2 Finding 1: it simulates an initial (separate,
// CLI-level) verifyClaimSession-style check succeeding against the FIRST
// claim state, and then the claim expiring/being reclaimed (the SECOND
// state) strictly between that check and Persist's own call -- proving
// Persist's re-check (not the initial check) is what catches it.
func TestPersist_ClaimVerifier_TOCTOUWindowClosed(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	verifier := &fakeClaimVerifier{
		claims: []*models.EntityClaim{
			// Call 1: an initial, separate authorization check (mirroring
			// run.go's verifyClaimSession) sees a live, matching claim.
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "sess-1", LastHeartbeat: time.Now().UTC()},
			// Call 2 (Persist's own re-check): the claim has since been
			// force-reclaimed by a different session.
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "a-different-reclaiming-session", LastHeartbeat: time.Now().UTC()},
		},
	}
	coord.ClaimVerifier = verifier

	req := baseRequest(t, runDir)

	// Simulate the initial CLI-level check: it consumes Get() call #1 and
	// passes, exactly as run.go's verifyClaimSession would have.
	initialClaim, err := verifier.Get(context.Background(), string(req.EntityType), req.EntityKey)
	if err != nil || initialClaim == nil || initialClaim.SessionID != req.Session.ID {
		t.Fatalf("setup: expected the initial check to see a matching live claim, got claim=%+v err=%v", initialClaim, err)
	}

	// The actual call under test: Persist's own re-check consumes Get() call
	// #2 -- the reclaimed state -- and must fail closed with zero writes,
	// proving the CRITICAL-fix-era initial check alone was not enough.
	if _, err := coord.Persist(context.Background(), req); err == nil {
		t.Fatal("expected Persist to reject a session reclaimed after the initial authorization check but before Persist's own writes")
	} else if !strings.Contains(err.Error(), "no longer matches") {
		t.Fatalf("error = %v, want a message naming the session mismatch", err)
	}

	if len(world.notes) != 0 || len(world.transitionCalls) != 0 {
		t.Fatalf("expected ZERO writes once the TOCTOU window is closed, got %d notes and %d transitions", len(world.notes), len(world.transitionCalls))
	}
	if verifier.getCalls != 2 {
		t.Fatalf("expected exactly 2 Get() calls (initial check + Persist's re-check), got %d", verifier.getCalls)
	}
}

func TestPersist_ClaimVerifier_MatchingLiveSessionSucceeds(t *testing.T) {
	runDir := newTestRunDir(t)
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{
		claims: []*models.EntityClaim{
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "sess-1", LastHeartbeat: time.Now().UTC()},
		},
	}

	req := baseRequest(t, runDir)
	req.RetirementConfirmed = true
	req.RunConcluded = true
	res, err := coord.Persist(context.Background(), req)
	if err != nil {
		t.Fatalf("Persist with a matching live claim: %v", err)
	}
	if !res.TransitionApplied {
		t.Fatalf("expected the transition to still apply when the claim re-check passes")
	}
}

func TestAdmissionRejectsBeforeDurableWrites(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, newTestRunDir(t))
	coord.Admission = func(context.Context, Request) error { return errors.New("stale evidence") }
	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "stale evidence")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
	_, exists, err := gaterun.ReadIdentity(req.RunDir)
	require.NoError(t, err)
	require.False(t, exists, "rejected admission must precede immutable identity")
}

func TestAdmissionRechecksBeforeUnappliedTransition(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, newTestRunDir(t))
	calls := 0
	coord.Admission = func(context.Context, Request) error {
		calls++
		if calls == 2 {
			return errors.New("evidence changed")
		}
		return nil
	}
	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "evidence changed")
	require.Equal(t, "in_review", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	coord.Admission = func(context.Context, Request) error { return nil }
	result, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, result.TransitionApplied)
}

func TestAdmissionDoesNotRejudgeAppliedTransitionOnCrashReplay(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.failTransitionTo[string(models.EntityTypeTask)+"|"+mainEntityKey+"|ready_for_qa"] = true
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, newTestRunDir(t))
	coord.Admission = func(context.Context, Request) error { return nil }
	_, err := coord.Persist(context.Background(), req)
	require.Error(t, err)
	require.Equal(t, "ready_for_qa", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	coord.Admission = func(context.Context, Request) error { return errors.New("evidence changed after transition") }
	result, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, result.TransitionApplied)
}

func TestAdmissionReplayDoesNotBypassIdentityConflict(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t, newTestRunDir(t))
	coord.Admission = func(context.Context, Request) error { return nil }
	_, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	changed := fixtureResult()
	changed.Summary = "different result"
	req.Result = changed
	req.EnvelopeJSON = envelopeFor(changed)
	_, err = coord.Persist(context.Background(), req)
	require.Error(t, err, "matching live target must not authorize conflicting replay")
}
