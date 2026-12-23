package services

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type emptyTerminalWorkflow struct {
	aggStatus string
	aggErr    error
	initial   string
}

func (w emptyTerminalWorkflow) IsTerminalStatus(string) bool            { return true }
func (w emptyTerminalWorkflow) GetTerminalStatuses() []string           { return nil }
func (w emptyTerminalWorkflow) PrimaryAggregationStatus() (string, error) { return w.aggStatus, w.aggErr }
func (w emptyTerminalWorkflow) GetInitialStatusString() string          { return w.initial }

func newCoordinatorTestDB(t *testing.T, dsn string) (*sql.DB, *repository.DB) {
	t.Helper()
	sqlDB, err := db.InitDB(dsn)
	require.NoError(t, err)
	if dsn == ":memory:" {
		sqlDB.SetMaxOpenConns(1)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, repository.NewDB(sqlDB)
}

func TestBuildAutoReopenNotes(t *testing.T) {
	trigger := cascadeTrigger{
		triggerKey:  "T-E01-F01-002",
		triggerKind: "creation",
		triggerType: models.EntityTypeTask,
	}
	assert.Equal(t,
		"auto_reopen: triggered by T-E01-F01-002 creation (task)",
		buildAutoReopenNotes(trigger, ""),
	)
	assert.Equal(t,
		"auto_reopen: triggered by T-E01-F01-002 creation (task) [fallback: aggregation]",
		buildAutoReopenNotes(trigger, "aggregation"),
	)
}

func TestAggregateMutationCoordinator_ResolveReopenTargetTx_EmptyTerminalSetGuard(t *testing.T) {
	ctx := context.Background()
	sqlDB, repoDB := newCoordinatorTestDB(t, ":memory:")

	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'completed', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E01-F01', 'Feature', 'completed', ?, 'docs/plan/E01/E01-F01/feature.md')`, epicID)
	require.NoError(t, err)
	featureID, err := res.LastInsertId()
	require.NoError(t, err)

	// Seed a terminal history row that an unguarded NOT IN () query would return.
	historyRepo := repository.NewEntityHistoryRepository(repoDB)
	tx, err := repoDB.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, historyRepo.CreateTx(ctx, tx, &models.EntityHistory{
		EntityType: models.EntityTypeFeature,
		EntityID:   featureID,
		ToStatus:   "completed",
		ChangedAt:  time.Now().UTC(),
	}))

	coordinator := NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), workflow.NewService(""))

	t.Run("falls_back_to_aggregation_without_returning_terminal_history", func(t *testing.T) {
		target, fallback, err := coordinator.resolveReopenTargetTx(ctx, tx, models.EntityTypeFeature, featureID, emptyTerminalWorkflow{
			aggStatus: "active",
			initial:   "draft",
		})
		require.NoError(t, err)
		assert.Equal(t, "active", target)
		assert.Equal(t, "aggregation", fallback)
	})

	t.Run("falls_back_to_initial_when_no_aggregation_candidate", func(t *testing.T) {
		target, fallback, err := coordinator.resolveReopenTargetTx(ctx, tx, models.EntityTypeFeature, featureID, emptyTerminalWorkflow{
			aggErr:  &config.NoCandidateError{Selection: "aggregation"},
			initial: "draft",
		})
		require.NoError(t, err)
		assert.Equal(t, "draft", target)
		assert.Equal(t, "initial", fallback)
	})
}

type coordinatorCreateFixture struct {
	epicID      int64
	epicRepo    *repository.EpicRepository
	featureRepo *repository.FeatureRepository
	taskSvc     *TaskService
	featureSvc  *FeatureService
}

func setupCoordinatorCreateFixture(t *testing.T, ctx context.Context) coordinatorCreateFixture {
	t.Helper()
	tmpDir := t.TempDir()
	sqlDB, repoDB := newCoordinatorTestDB(t, filepath.Join(tmpDir, "test.db"))

	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'completed', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E01-F01', 'Feature', 'completed', ?, 'docs/plan/E01/E01-F01/feature.md')`, epicID)
	require.NoError(t, err)

	wfSvc := workflow.NewService(tmpDir)
	coordinator := NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wfSvc)
	epicRepo := repository.NewEpicRepository(repoDB)
	featureRepo := repository.NewFeatureRepository(repoDB)
	taskRepo := repository.NewTaskRepository(repoDB)
	historyRepo := repository.NewEntityHistoryRepository(repoDB)

	entitySvc := NewEntityService(wfSvc)
	entitySvc.SetHistoryRepo(historyRepo)
	creator := taskcreation.NewCreator(repoDB, taskcreation.NewKeyGenerator(taskRepo, featureRepo),
		taskcreation.NewValidator(epicRepo, featureRepo, taskRepo), templates.NewRenderer(templates.NewLoader("")),
		taskRepo, historyRepo, epicRepo, featureRepo, tmpDir, wfSvc)

	taskSvc := NewTaskService(taskRepo, entitySvc, creator)
	taskSvc.SetAggregateMutationCoordinator(coordinator)
	featureSvc := NewFeatureService(featureRepo, entitySvc, NewFeatureRepositoryAdapter(featureRepo), taskRepo, epicRepo)
	featureSvc.SetAggregateMutationCoordinator(coordinator)
	return coordinatorCreateFixture{epicID: epicID, epicRepo: epicRepo, featureRepo: featureRepo, taskSvc: taskSvc, featureSvc: featureSvc}
}

func TestAggregateMutationCoordinator_CreateTaskAndFeatureReopenAncestors(t *testing.T) {
	ctx := context.Background()
	fx := setupCoordinatorCreateFixture(t, ctx)

	task, _, err := fx.taskSvc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E01", FeatureKey: "F01", Title: "Reopen ancestors via coordinator", AgentType: "developer",
	})
	require.NoError(t, err)
	require.NotNil(t, task)

	feature, err := fx.featureRepo.GetByKey(ctx, "E01-F01")
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("active"), feature.Status)
	epic, err := fx.epicRepo.GetByKey(ctx, "E01")
	require.NoError(t, err)
	assert.Equal(t, models.EpicStatus("active"), epic.Status)

	require.NoError(t, fx.epicRepo.UpdateStatus(ctx, fx.epicID, models.EpicStatus("completed")))
	createdFeature, err := fx.featureSvc.CreateFeature(ctx, CreateFeatureInput{
		EpicKey: "E01", Title: "Reopen epic via coordinator",
	})
	require.NoError(t, err)
	require.NotNil(t, createdFeature)

	epic, err = fx.epicRepo.GetByKey(ctx, "E01")
	require.NoError(t, err)
	assert.Equal(t, models.EpicStatus("active"), epic.Status)
}
