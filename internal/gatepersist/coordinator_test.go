package gatepersist

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

const mainEntityKey = "T-E34-F05-999"

func decodeMetadata(raw string) (map[string]interface{}, bool) {
	if raw == "" {
		return nil, false
	}
	var out map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, false
	}
	return out, true
}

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
				Disposition:    gaterultDispositionFixed(),
			},
		},
		Kickbacks: []gateresult.Kickback{
			{EntityKey: "T-E34-F05-100", TargetStatus: "blocked", Reason: "needs rework on the caller"},
		},
	}
}

func gaterultDispositionFixed() gateresult.Disposition { return gateresult.DispositionFixed }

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

func baseRequest(t *testing.T) Request {
	t.Helper()
	result := fixtureResult()
	return Request{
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
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t)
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
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "completed")
	coord := newTestCoordinator(world, defaultValidator())

	_, err := coord.Persist(context.Background(), baseRequest(t))
	require.NoError(t, err)
	require.NotEmpty(t, world.transitionCalls)
	kickback := world.transitionCalls[0]
	require.Equal(t, "completed", kickback.guard.FromStatus)
	require.Equal(t, "sess-1", kickback.guard.SessionID)
	require.Equal(t, "fail", kickback.guard.Outcome)
}

func TestPersist_KickbackRoutesNonterminalChildFromConfiguredOutcome(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	coord := newTestCoordinator(world, defaultValidator())

	_, err := coord.Persist(context.Background(), baseRequest(t))
	require.NoError(t, err)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
	require.Equal(t, "fail", world.transitionCalls[0].guard.Outcome)
}

func TestPersist_KickbackDerivesTargetStatusWhenOmitted(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	world.setStatus(models.EntityTypeTask, "T-E34-F05-100", "todo")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t)
	req.Result.Kickbacks[0].TargetStatus = ""
	req.EnvelopeJSON = envelopeFor(req.Result)

	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.Equal(t, "blocked", world.statuses[historyKey(models.EntityTypeTask, "T-E34-F05-100")])
}

func TestPersist_KickbackTargetAssertionMismatchHasNoEffects(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t)
	req.Result.Kickbacks[0].TargetStatus = "development"
	req.EnvelopeJSON = envelopeFor(req.Result)

	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "does not match configured route")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
	require.Empty(t, world.releaseCalls)
}

func TestPersist_OpenQuestionStopsBeforeAnyKickbackResultEffects(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	blocker := newFakeQuestionBlocker()
	blocker.setBlocked(models.EntityTypeTask, "T-E34-F05-101", "Q001")
	coord.QuestionBlocker = blocker
	req := baseRequest(t)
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

func TestPersist_EvidenceFoldedIntoGateSummaryNote(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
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

func TestPersist_ConflictingReplayRejected(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
	if _, err := coord.Persist(context.Background(), req); err != nil {
		t.Fatalf("first Persist: %v", err)
	}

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
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
	req.RetirementConfirmed = false
	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.False(t, res.LeaseReleased)
	require.Empty(t, world.releaseCalls)
	require.Equal(t, 1, countMainTransitions(world.transitionCalls))

	req2 := baseRequest(t)
	req2.RetirementConfirmed = true
	req2.RunConcluded = true
	res2, err := coord.Persist(context.Background(), req2)
	require.NoError(t, err)
	require.True(t, res2.LeaseReleased)
	require.Equal(t, 1, countMainTransitions(world.transitionCalls))
	require.Equal(t, "ready_for_qa", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
}

func TestPersist_LeaseHeldAcrossSequentialGateStagesUntilRunConcludes(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
	req.RetirementConfirmed = true
	req.RunConcluded = false
	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.False(t, res.LeaseReleased)
	require.Empty(t, world.releaseCalls)

	req2 := baseRequest(t)
	req2.RetirementConfirmed = true
	req2.RunConcluded = true
	res2, err := coord.Persist(context.Background(), req2)
	require.NoError(t, err)
	require.True(t, res2.LeaseReleased)
	require.Len(t, world.releaseCalls, 1)
}

func TestPersist_AlreadyTransitionedResumeFailsClosedOnDivergedStatus(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
	require.NoError(t, func() error { _, err := coord.Persist(context.Background(), req); return err }())

	world.setStatus(models.EntityTypeTask, mainEntityKey, "todo")

	req2 := baseRequest(t)
	req2.RetirementConfirmed = true
	req2.RunConcluded = true
	_, err := coord.Persist(context.Background(), req2)
	require.Error(t, err)
	require.Equal(t, 1, countMainTransitions(world.transitionCalls))
	require.Empty(t, world.releaseCalls)
}

func TestPersist_PreTransitionFailsClosedOnDivergedSourceStatus(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "blocked")
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
	_, err := coord.Persist(context.Background(), req)
	require.Error(t, err)
	require.Equal(t, 0, countMainTransitions(world.transitionCalls))
}

func TestPersist_KickbackTargetingMainEntityRejected(t *testing.T) {
	world := newFakeWorld()
	coord := newTestCoordinator(world, defaultValidator())

	req := baseRequest(t)
	req.Result.Kickbacks[0].EntityKey = mainEntityKey
	req.EnvelopeJSON = envelopeFor(req.Result)

	_, err := coord.Persist(context.Background(), req)
	require.Error(t, err)
	require.Empty(t, world.notes)
}

func TestPersist_InvalidKickbackTargetStatusRejectedWithoutPartialMutation(t *testing.T) {
	world := newFakeWorld()
	v := newFakeStatusValidator().allow(models.EntityTypeTask, "in_review", "ready_for_qa", "completed")
	coord := newTestCoordinator(world, v)

	req := baseRequest(t)
	_, err := coord.Persist(context.Background(), req)
	require.Error(t, err)
	var kerr *KickbackValidationError
	require.True(t, asKickbackValidationError(err, &kerr))
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
}

func asKickbackValidationError(err error, target **KickbackValidationError) bool {
	if e, ok := err.(*KickbackValidationError); ok {
		*target = e
		return true
	}
	return false
}

func TestPersist_ClaimVerifierNil_SkipsReCheck_BackwardCompatible(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	require.Nil(t, coord.ClaimVerifier)

	_, err := coord.Persist(context.Background(), baseRequest(t))
	require.NoError(t, err)
}

func TestPersist_ClaimVerifier_SessionNoLongerMatchesRejectedWithoutWrites(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{
		claims: []*models.EntityClaim{
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "a-different-reclaiming-session", LastHeartbeat: time.Now().UTC()},
		},
	}

	_, err := coord.Persist(context.Background(), baseRequest(t))
	require.Error(t, err)
	require.Contains(t, err.Error(), "no longer matches")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
}

func TestPersist_ClaimVerifier_ExpiredRejectedWithoutWrites(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{
		ttl: time.Minute,
		claims: []*models.EntityClaim{
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "sess-1", LastHeartbeat: time.Now().UTC().Add(-time.Hour)},
		},
	}

	_, err := coord.Persist(context.Background(), baseRequest(t))
	require.Error(t, err)
	require.Contains(t, err.Error(), "expired")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
}

func TestPersist_ClaimVerifier_NoActiveClaimRejectedWithoutWrites(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{claims: []*models.EntityClaim{nil}}

	_, err := coord.Persist(context.Background(), baseRequest(t))
	require.Error(t, err)
	require.Contains(t, err.Error(), "no active claim")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
}

func TestPersist_ClaimVerifier_TOCTOUWindowClosed(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	verifier := &fakeClaimVerifier{
		claims: []*models.EntityClaim{
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "sess-1", LastHeartbeat: time.Now().UTC()},
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "a-different-reclaiming-session", LastHeartbeat: time.Now().UTC()},
		},
	}
	coord.ClaimVerifier = verifier

	req := baseRequest(t)
	initialClaim, err := verifier.Get(context.Background(), string(req.EntityType), req.EntityKey)
	require.NoError(t, err)
	require.NotNil(t, initialClaim)
	require.Equal(t, req.Session.ID, initialClaim.SessionID)

	_, err = coord.Persist(context.Background(), req)
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "no longer matches"))
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
	require.Equal(t, 2, verifier.getCalls)
}

func TestPersist_ClaimVerifier_MatchingLiveSessionSucceeds(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	coord.ClaimVerifier = &fakeClaimVerifier{
		claims: []*models.EntityClaim{
			{EntityType: string(models.EntityTypeTask), EntityKey: mainEntityKey, SessionID: "sess-1", LastHeartbeat: time.Now().UTC()},
		},
	}

	req := baseRequest(t)
	req.RetirementConfirmed = true
	req.RunConcluded = true
	res, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
}

func TestAdmissionRejectsBeforeDurableWrites(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t)
	coord.Admission = func(context.Context, Request) error { return errors.New("stale evidence") }
	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "stale evidence")
	require.Empty(t, world.notes)
	require.Empty(t, world.transitionCalls)
}

func TestAdmissionRechecksBeforeTransitionAndSucceedsOnRetry(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t)
	coord.Admission = func(context.Context, Request) error { return errors.New("evidence changed") }
	_, err := coord.Persist(context.Background(), req)
	require.ErrorContains(t, err, "evidence changed")
	require.Equal(t, "in_review", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	require.Empty(t, world.notes)
	coord.Admission = func(context.Context, Request) error { return nil }
	result, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	require.True(t, result.TransitionApplied)
}

func TestAdmissionReplayDoesNotBypassIdentityConflict(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	coord := newTestCoordinator(world, defaultValidator())
	req := baseRequest(t)
	coord.Admission = func(context.Context, Request) error { return nil }
	_, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	changed := fixtureResult()
	changed.Summary = "different result"
	req.Result = changed
	req.EnvelopeJSON = envelopeFor(changed)
	_, err = coord.Persist(context.Background(), req)
	require.Error(t, err, "matching live target must not authorize conflicting replay")
	require.True(t, gaterun.IsConflict(err))
}
