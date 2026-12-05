package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/integration"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

var errB100Aggregate = errors.New("injected aggregate failure")

type b100FailEpicRefresh struct {
	AggregateMutationRepository
	observedStatus string
	observedLedger int
}

func (b *b100FailEpicRefresh) GetEpicForStatusTx(ctx context.Context, tx *sql.Tx, _ int64) (*models.Epic, error) {
	if err := tx.QueryRowContext(ctx, "SELECT status FROM features WHERE key='E77-F01'").Scan(&b.observedStatus); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&b.observedLedger); err != nil {
		return nil, err
	}
	return nil, errB100Aggregate
}

func TestB100ExpectedSourceFeatureAggregateRollback(t *testing.T) {
	dir := t.TempDir()
	initFeatureServiceIntegrationGitRepo(t, dir)
	t.Chdir(dir)
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	features, epics := repository.NewFeatureRepository(db), repository.NewEpicRepository(db)
	history := repository.NewEntityHistoryRepository(db)
	wf := newTestFeatureWorkflowServiceWithCascade(t)
	entity := NewEntityService(wf)
	entity.SetHistoryRepo(history)
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: true}, repository.NewAdvanceGuardRepository(db))
	svc := NewFeatureService(features, entity, NewFeatureRepositoryAdapter(features), nil, epics)
	failing := &b100FailEpicRefresh{AggregateMutationRepository: repository.NewProgressMutationRepository()}
	svc.SetAggregateMutationCoordinator(NewAggregateMutationCoordinator(failing, wf))
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E77", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E77-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	run, err := integration.CaptureBase(ctx, epic.Key)
	require.NoError(t, err)
	_, err = svc.TransitionStatus(ctx, feature.Key, "completed", TransitionOptions{ExpectedSource: "active", GuardAdvance: true, FromStatus: "active", Outcome: "pass", SessionID: "b100"})
	require.ErrorIs(t, err, errB100Aggregate)
	require.Equal(t, "completed", failing.observedStatus)
	require.Equal(t, 1, failing.observedLedger)
	current, err := features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatusActive, current.Status)
	var count int
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
	currentEpic, err := epics.GetByKey(ctx, epic.Key)
	require.NoError(t, err)
	require.Equal(t, models.EpicStatusActive, currentEpic.Status)
	_, err = os.Stat(filepath.Join(dir, ".shark", "runs", run.EpicRunID, "integration-events"))
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(dir, ".shark", "runs", run.EpicRunID, "integration-candidate.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

type b100CompetingFeatureUpdate struct {
	EntityRepository
	db     *sql.DB
	called bool
}

func (r *b100CompetingFeatureUpdate) UpdateStatusIfCurrent(ctx context.Context, id int64, source, target string) (bool, error) {
	r.called = true
	if _, err := r.db.ExecContext(ctx, "UPDATE features SET status='on_hold' WHERE id=?", id); err != nil {
		return false, err
	}
	return r.EntityRepository.UpdateStatusIfCurrent(ctx, id, source, target)
}

func TestB100ExpectedSourceRealConditionalWritePreservesCompetingUpdate(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", enabled), func(t *testing.T) { b100FeatureSourceRace(t, enabled) })
	}
}

func b100FeatureSourceRace(t *testing.T, enabled bool) {
	t.Helper()
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	features, epics := repository.NewFeatureRepository(db), repository.NewEpicRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E77", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E77-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	wrapped := &b100CompetingFeatureUpdate{EntityRepository: NewFeatureRepositoryAdapter(features), db: raw}
	svc := NewEntityService(newTestFeatureWorkflowServiceWithCascade(t)).ForLevel("feature")
	svc.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	svc.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	_, err := svc.TransitionStatus(ctx, wrapped, models.EntityTypeFeature, feature.Key, "completed", TransitionOptions{ExpectedSource: "active", GuardAdvance: true, FromStatus: "active", SessionID: "b100", Outcome: "pass"}, DefaultTransitionFeatures(), nil)
	require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
	require.True(t, wrapped.called)
	current, err := features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatus("on_hold"), current.Status)
	var count int
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
}
