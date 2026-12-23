package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type epicUnificationFixture struct {
	db          *repository.DB
	epicRepo    *repository.EpicRepository
	featureRepo *repository.FeatureRepository
	taskRepo    *repository.TaskRepository
	historyRepo *repository.EntityHistoryRepository
	featureSvc  *FeatureService
	epicSvc     *EpicService
}

func newEpicUnificationFixture(t *testing.T) epicUnificationFixture {
	t.Helper()
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Epic:    parseCustomTestWorkflow(t, customEpicUnificationYAML),
		Feature: parseCustomTestWorkflow(t, customFeatureUnificationYAML),
		Task:    parseCustomTestWorkflow(t, customTaskUnificationYAML),
	})
	db := repository.NewDB(test.NewIsolatedTestDB(t))
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	historyRepo := repository.NewEntityHistoryRepository(db)
	entitySvc := NewEntityService(wfSvc)
	entitySvc.SetHistoryRepo(historyRepo)
	coordinator := NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wfSvc)

	featureSvc := NewFeatureService(featureRepo, entitySvc, NewFeatureRepositoryAdapter(featureRepo), taskRepo, epicRepo)
	featureSvc.SetAggregateMutationCoordinator(coordinator)
	epicSvc := NewEpicService(epicRepo, entitySvc, NewEpicRepositoryAdapter(epicRepo), featureRepo, taskRepo)
	epicSvc.SetAggregateMutationCoordinator(coordinator)
	return epicUnificationFixture{
		db: db, epicRepo: epicRepo, featureRepo: featureRepo, taskRepo: taskRepo,
		historyRepo: historyRepo, featureSvc: featureSvc, epicSvc: epicSvc,
	}
}

func seedEpicWithTasks(t *testing.T, fx epicUnificationFixture, epicKey, epicStatus string, statuses []string) (*models.Epic, *models.Feature, []*models.Task) {
	t.Helper()
	ctx := context.Background()
	epic := &models.Epic{
		BaseEntity: models.BaseEntity{Key: epicKey, Title: "Epic " + epicKey},
		Status:     models.EpicStatus(epicStatus),
		Priority:   models.PriorityMedium,
	}
	require.NoError(t, fx.epicRepo.Create(ctx, epic))
	feat := &models.Feature{
		BaseEntity: models.BaseEntity{Key: epicKey + "-F01", Title: "Feature"},
		EpicID:     epic.ID,
		Status:     "in_flight",
	}
	require.NoError(t, fx.featureRepo.Create(ctx, feat))
	tasks := make([]*models.Task, 0, len(statuses))
	for i, st := range statuses {
		task := &models.Task{
			BaseEntity: models.BaseEntity{Key: "T-" + epicKey + "-F01-00" + string(rune('1'+i)), Title: "Task"},
			FeatureID:  feat.ID,
			Status:     models.TaskStatus(st),
			Priority:   5,
		}
		require.NoError(t, fx.taskRepo.Create(ctx, task))
		tasks = append(tasks, task)
	}
	return epic, feat, tasks
}

func TestCompleteEpic_CustomWorkflow_ForcedWithAlias(t *testing.T) {
	ctx := context.Background()
	fx := newEpicUnificationFixture(t)
	epic, feat, tasks := seedEpicWithTasks(t, fx, "E40", "running", []string{"legacy_done", "building"})

	res, err := fx.epicSvc.CompleteEpic(ctx, epic.Key, true, "")
	require.NoError(t, err)
	assert.False(t, res.RequiresForce)
	assert.True(t, res.ForceCompleted)
	assert.Equal(t, 2, res.TotalCount)
	assert.Equal(t, 2, res.CompletedCount)
	assert.Equal(t, []string{tasks[1].Key}, res.AffectedTasks)
	assert.Equal(t, 1, res.StatusBreakdown["legacy_done"])
	assert.Equal(t, 1, res.StatusBreakdown["shipped"])

	tAlias, err := fx.taskRepo.GetByKey(ctx, tasks[0].Key)
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("legacy_done"), tAlias.Status)
	aliasHistory, err := fx.historyRepo.ListByEntity(ctx, models.EntityTypeTask, tAlias.ID)
	require.NoError(t, err)
	assert.Empty(t, aliasHistory)

	tWork, err := fx.taskRepo.GetByKey(ctx, tasks[1].Key)
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("shipped"), tWork.Status)
	assert.True(t, tWork.CompletedAt.Valid)
	workHistory, err := fx.historyRepo.ListByEntity(ctx, models.EntityTypeTask, tWork.ID)
	require.NoError(t, err)
	require.Len(t, workHistory, 1)
	assert.True(t, workHistory[0].Forced)

	updatedFeat, err := fx.featureRepo.GetByKey(ctx, feat.Key)
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("shipped"), updatedFeat.Status)
	updatedEpic, err := fx.epicRepo.GetByKey(ctx, epic.Key)
	require.NoError(t, err)
	assert.Equal(t, models.EpicStatus("done_epic"), updatedEpic.Status)
}

func TestCompleteEpic_CustomWorkflow_NonForcedWithReview(t *testing.T) {
	ctx := context.Background()
	fx := newEpicUnificationFixture(t)
	epic, feat, tasks := seedEpicWithTasks(t, fx, "E41", "integration_review", []string{"legacy_done", "peer_review"})

	res, err := fx.epicSvc.CompleteEpic(ctx, epic.Key, false, "")
	require.NoError(t, err)
	assert.False(t, res.RequiresForce)
	assert.False(t, res.ForceCompleted)
	assert.Equal(t, 2, res.TotalCount)
	assert.Equal(t, 2, res.CompletedCount)
	assert.Equal(t, []string{tasks[1].Key}, res.AffectedTasks)

	tAlias, err := fx.taskRepo.GetByKey(ctx, tasks[0].Key)
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("legacy_done"), tAlias.Status)
	aliasHistory, err := fx.historyRepo.ListByEntity(ctx, models.EntityTypeTask, tAlias.ID)
	require.NoError(t, err)
	assert.Empty(t, aliasHistory)

	tReview, err := fx.taskRepo.GetByKey(ctx, tasks[1].Key)
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("shipped"), tReview.Status)
	assert.True(t, tReview.CompletedAt.Valid)

	updatedFeat, err := fx.featureRepo.GetByKey(ctx, feat.Key)
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("shipped"), updatedFeat.Status)
	updatedEpic, err := fx.epicRepo.GetByKey(ctx, epic.Key)
	require.NoError(t, err)
	assert.Equal(t, models.EpicStatus("done_epic"), updatedEpic.Status)
}

func TestCustomWorkflow_InitialStatusesAndEmptyFeatureComplete(t *testing.T) {
	ctx := context.Background()
	fx := newEpicUnificationFixture(t)

	epic, err := fx.epicSvc.CreateEpic(ctx, CreateEpicInput{Title: "Custom Initial Epic"})
	require.NoError(t, err)
	assert.Equal(t, models.EpicStatus("intake"), epic.Status)

	feat, err := fx.featureSvc.CreateFeature(ctx, CreateFeatureInput{EpicKey: epic.Key, Title: "Custom Initial Feature"})
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("scoping"), feat.Status)

	_, err = fx.featureSvc.CompleteFeature(ctx, feat.Key, true)
	require.NoError(t, err)
	updatedFeat, err := fx.featureRepo.GetByKey(ctx, feat.Key)
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("shipped"), updatedFeat.Status)
}
