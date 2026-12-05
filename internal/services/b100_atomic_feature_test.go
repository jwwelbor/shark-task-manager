package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

var errB100Aggregate = errors.New("injected aggregate failure")

type b100FailEpicRefresh struct {
	AggregateMutationRepository
	observedStatus string
}

func (b *b100FailEpicRefresh) GetEpicForStatusTx(ctx context.Context, tx *sql.Tx, _ int64) (*models.Epic, error) {
	if err := tx.QueryRowContext(ctx, "SELECT status FROM features WHERE key='E77-F01'").Scan(&b.observedStatus); err != nil {
		return nil, err
	}
	return nil, errB100Aggregate
}

func TestB100ExpectedSourceFeatureAggregateRollback(t *testing.T) {
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	features, epics := repository.NewFeatureRepository(db), repository.NewEpicRepository(db)
	history := repository.NewEntityHistoryRepository(db)
	wf := newTestFeatureWorkflowServiceWithCascade(t)
	entity := NewEntityService(wf)
	entity.SetHistoryRepo(history)
	svc := NewFeatureService(features, entity, NewFeatureRepositoryAdapter(features), nil, epics)
	failing := &b100FailEpicRefresh{AggregateMutationRepository: repository.NewProgressMutationRepository()}
	svc.SetAggregateMutationCoordinator(NewAggregateMutationCoordinator(failing, wf))
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E77", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E77-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	_, err := svc.TransitionStatus(ctx, feature.Key, "completed", TransitionOptions{ExpectedSource: "active"})
	require.ErrorIs(t, err, errB100Aggregate)
	require.Equal(t, "completed", failing.observedStatus)
	current, err := features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatusActive, current.Status)
	var count int
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	currentEpic, err := epics.GetByKey(ctx, epic.Key)
	require.NoError(t, err)
	require.Equal(t, models.EpicStatusActive, currentEpic.Status)
}
