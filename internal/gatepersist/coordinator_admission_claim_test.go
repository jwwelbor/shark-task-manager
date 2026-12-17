package gatepersist

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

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
