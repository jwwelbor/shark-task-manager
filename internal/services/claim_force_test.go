package services_test

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

func TestClaimService_ForceClaim_RealRepoAtomicSteal(t *testing.T) {
	database := test.NewIsolatedTestDB(t)
	db := dbconn.NewDB(database)
	repo := claimrepo.NewRepository(db)
	ttl := 15 * time.Minute
	svc := services.NewClaimService(repo, &ttl)
	ctx := context.Background()

	first, err := svc.Claim(ctx, services.ClaimInput{
		EntityType: "task",
		EntityKey:  "E01-F01-099",
		ClaimedBy:  "agent-1",
		SessionID:  "sess-1",
	})
	require.NoError(t, err)

	stolen, err := svc.Claim(ctx, services.ClaimInput{
		EntityType: "task",
		EntityKey:  "E01-F01-099",
		ClaimedBy:  "agent-2",
		SessionID:  "sess-2",
		Force:      true,
	})
	require.NoError(t, err)
	require.Equal(t, first.ID, stolen.ID, "atomic ForceClaim updates the existing row in place")
	require.Equal(t, "agent-2", stolen.ClaimedBy)
	require.Equal(t, "sess-2", stolen.SessionID)

	// Previous holder can no longer heartbeat or release.
	err = svc.Heartbeat(ctx, "task", "E01-F01-099", "sess-1", nil, "late")
	require.Error(t, err)
	require.Contains(t, err.Error(), "held by session sess-1")

	released, err := svc.Release(ctx, "task", "E01-F01-099", "sess-1", "done", false)
	require.NoError(t, err)
	require.False(t, released)

	got, err := svc.Get(ctx, "task", "E01-F01-099")
	require.NoError(t, err)
	require.Equal(t, "sess-2", got.SessionID)
	require.IsType(t, &models.EntityClaim{}, got)
}
