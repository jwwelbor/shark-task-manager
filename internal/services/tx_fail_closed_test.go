package services

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

type nonTxEntityRepo struct {
	EntityRepository
}

type nonTxFeatureAggRepo struct {
	FeatureRepository
}

type nonTxEpicAdapterRepo struct{}

func (nonTxEpicAdapterRepo) GetByKey(context.Context, string) (*models.Epic, error) {
	return nil, nil
}
func (nonTxEpicAdapterRepo) GetByID(context.Context, int64) (*models.Epic, error) {
	return nil, nil
}
func (nonTxEpicAdapterRepo) Update(context.Context, *models.Epic) error { return nil }
func (nonTxEpicAdapterRepo) UpdateStatusIfCurrent(context.Context, int64, models.EpicStatus, models.EpicStatus) (bool, error) {
	return true, nil
}

func (nonTxFeatureAggRepo) BeginTx(context.Context) (*sql.Tx, error) { return nil, nil }
func (nonTxFeatureAggRepo) CreateWithTx(context.Context, *sql.Tx, *models.Feature) error {
	return nil
}
func (nonTxFeatureAggRepo) UpdateWithTx(context.Context, *sql.Tx, *models.Feature, bool) error {
	return nil
}
func (nonTxFeatureAggRepo) DeleteWithTx(context.Context, *sql.Tx, int64) error { return nil }
func (nonTxFeatureAggRepo) UpdateStatusTx(context.Context, *sql.Tx, int64, string, *string, *string) error {
	return nil
}
func (nonTxFeatureAggRepo) UpdateStatusIfCurrentTx(context.Context, *sql.Tx, int64, models.FeatureStatus, models.FeatureStatus) (bool, error) {
	return true, nil
}
func (nonTxFeatureAggRepo) UpdateStatusIfNotOverriddenWithTx(context.Context, *sql.Tx, int64, models.FeatureStatus) (bool, error) {
	return true, nil
}
func (nonTxFeatureAggRepo) CascadeStatusToTasksWithTx(context.Context, *sql.Tx, int64, models.TaskStatus) error {
	return nil
}

func TestTxFailClosed_EntityWrappersAndAdaptersRejectNonTxInTx(t *testing.T) {
	ctx := context.Background()
	tx := new(sql.Tx)

	wrapped := wrapEntityRepoWithTx(nonTxEntityRepo{}, tx)
	_, err := wrapped.GetByKey(ctx, "KEY")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")
	_, err = wrapped.GetByID(ctx, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")
	err = wrapped.UpdateStatus(ctx, 1, "completed")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")
	_, err = wrapped.UpdateStatusIfCurrent(ctx, 1, "todo", "completed")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")

	ea := &entityAdapter[*models.Epic, models.EpicStatus]{kind: "Epic", repo: nonTxEpicAdapterRepo{}}
	_, err = ea.GetByKeyTx(ctx, tx, "E01")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional read")
	_, err = ea.GetByIDTx(ctx, tx, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional read")
}

func TestTxFailClosed_TaskAndFeatureTxAdaptersRejectNonTxInTx(t *testing.T) {
	ctx := context.Background()
	tx := new(sql.Tx)

	taskAdapter := &taskEntityRepoAdapter{repo: &MockTaskRepository{}, tx: tx, opts: &statusTransitionOpts{}}
	_, err := taskAdapter.GetByKey(ctx, "T-E01-F01-001")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional read")
	_, err = taskAdapter.GetByID(ctx, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional read")
	_, err = taskAdapter.taskForStatusUpdate(ctx, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional read")

	nilOptsAdapter := &taskEntityRepoAdapter{repo: &MockTaskRepository{}, tx: tx, lastTask: &models.Task{BaseEntity: models.BaseEntity{ID: 1}, Status: "todo"}}
	err = nilOptsAdapter.UpdateStatus(ctx, 1, "completed")
	require.Error(t, err)
	require.Contains(t, err.Error(), "transition options are required")
	_, err = nilOptsAdapter.UpdateStatusIfCurrent(ctx, 1, "todo", "completed")
	require.Error(t, err)
	require.Contains(t, err.Error(), "transition options are required")

	featureSvc := &FeatureService{repo: nonTxFeatureAggRepo{}}
	featureRepo := featureSvc.featureTxEntityRepo(tx)
	_, err = featureRepo.GetByKey(ctx, "E01-F01")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional reads")
	_, err = featureRepo.GetByID(ctx, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional reads")
	_, err = featureSvc.loadFeatureInTx(ctx, tx, featureRepo, "E01-F01", 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactional reads")
}
