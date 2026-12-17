package services

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

func TestNB6_ClaimAndSessionNoteNormalizeEntityKeyCase(t *testing.T) {
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	raw.SetMaxOpenConns(1)
	db := repository.NewDB(raw)

	epicRepo, featureRepo, taskRepo := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E71", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, e))
	f := &models.Feature{BaseEntity: models.BaseEntity{Key: "E71-F01", Title: "Feature"}, EpicID: e.ID, Status: models.FeatureStatusActive}
	require.NoError(t, featureRepo.Create(ctx, f))
	tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E71-F01-001", Title: "Task"}, FeatureID: f.ID, Status: "todo", Priority: 5}
	require.NoError(t, taskRepo.Create(ctx, tk))

	reg := NewEntityRegistry()
	reg.Register(models.EntityTypeTask, NewTaskRepositoryAdapter(taskRepo))
	noteRepo := repository.NewEntityNoteRepository(db)
	noteSvc, err := NewNoteService(noteRepo, reg)
	require.NoError(t, err)

	ttl := 5 * time.Minute
	claimSvc := NewClaimService(claimrepo.NewRepository(db), &ttl)
	claimed, err := claimSvc.Claim(ctx, ClaimInput{
		EntityType: "task",
		EntityKey:  "  t-e71-f01-001 ",
		ClaimedBy:  "agent",
		SessionID:  "sess-case",
	})
	require.NoError(t, err)
	require.Equal(t, "T-E71-F01-001", claimed.EntityKey)

	gotClaim, err := claimSvc.Get(ctx, "task", "t-e71-f01-001")
	require.NoError(t, err)
	require.NotNil(t, gotClaim)
	require.Equal(t, "sess-case", gotClaim.SessionID)
	require.NoError(t, claimSvc.Heartbeat(ctx, "task", " t-e71-f01-001 ", "sess-case", nil, "alive"))

	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	require.NoError(t, claimSvc.VerifySessionWithTx(ctx, tx, models.EntityTypeTask, "t-e71-f01-001", "sess-case"))
	note, _, err := noteSvc.AddNoteForSessionWithTx(ctx, tx, models.EntityTypeTask, "t-e71-f01-001", "review", "note body", "agent", "", "sess-case", ttl)
	require.NoError(t, err)
	require.NotZero(t, note.ID)
	require.NoError(t, tx.Commit())

	released, err := claimSvc.Release(ctx, "task", "t-e71-f01-001", "sess-case", "pass", false)
	require.NoError(t, err)
	require.True(t, released)
}
