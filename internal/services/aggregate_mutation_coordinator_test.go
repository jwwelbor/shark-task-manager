package services

import (
	"context"
	"database/sql"
	"errors"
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

func (w emptyTerminalWorkflow) IsTerminalStatus(string) bool  { return true }
func (w emptyTerminalWorkflow) GetTerminalStatuses() []string { return nil }
func (w emptyTerminalWorkflow) PrimaryAggregationStatus() (string, error) {
	return w.aggStatus, w.aggErr
}
func (w emptyTerminalWorkflow) GetInitialStatusString() string { return w.initial }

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

type failingHistoryAggregateRepo struct {
	AggregateMutationRepository
	err error
}

func (r failingHistoryAggregateRepo) GetLastNonTerminalStatusTx(context.Context, *sql.Tx, models.EntityType, int64, []string) (string, bool, error) {
	return "", false, r.err
}

const aliasReopenEpicYAML = `
version: "1.0"
start: intake
steps:
  intake: {phase: planning, outcomes: {pass: running}}
  running: {phase: development, primary: true, outcomes: {pass: done_epic}}
  done_epic: {phase: done, terminal: true, primary: true, action: archive, aliases: [legacy_done_epic]}
`

const aliasReopenFeatureYAML = `
version: "1.0"
start: scoping
steps:
  scoping: {phase: planning, outcomes: {pass: in_flight}}
  in_flight: {phase: development, primary: true, action: cascade, outcomes: {pass: shipped}}
  shipped: {phase: done, terminal: true, primary: true, action: archive, aliases: [legacy_shipped]}
  cancelled: {phase: done, terminal: true, exclude_from_progress: true}
`

const aliasReopenTaskYAML = `
version: "1.0"
start: building
steps:
  building: {phase: development, outcomes: {pass: shipped}}
  shipped: {phase: done, terminal: true, primary: true, action: archive}
`

type aliasReopenSeed struct {
	epicStatus    string
	featureStatus string
	epicHistTo    string
	featHistTo    string
	taskStatus    string
}

type aliasReopenFixture struct {
	sqlDB       *sql.DB
	repoDB      *repository.DB
	epicID      int64
	featID      int64
	wfSvc       *workflow.Service
	coordinator *AggregateMutationCoordinator
}

func seedAliasHistoryPair(t *testing.T, ctx context.Context, sqlDB *sql.DB, entityType models.EntityType, entityID int64, prev, latest string) {
	t.Helper()
	now := time.Now().UTC()
	_, err := sqlDB.ExecContext(ctx,
		`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES (?, ?, NULL, ?, ?)`,
		entityType, entityID, prev, now.Add(-2*time.Second))
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx,
		`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES (?, ?, ?, ?, ?)`,
		entityType, entityID, prev, latest, now.Add(-time.Second))
	require.NoError(t, err)
}

func setupAliasReopenFixture(t *testing.T, dsn string, seed aliasReopenSeed) aliasReopenFixture {
	t.Helper()
	ctx := context.Background()
	sqlDB, repoDB := newCoordinatorTestDB(t, dsn)
	epicRes, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E02', 'Epic', ?, 'medium')`, seed.epicStatus)
	require.NoError(t, err)
	epicID, err := epicRes.LastInsertId()
	require.NoError(t, err)
	featRes, err := sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E02-F01', 'Feat', ?, ?, 'docs/plan/E02/E02-F01/feature.md')`, seed.featureStatus, epicID)
	require.NoError(t, err)
	featID, err := featRes.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (key, title, status, feature_id, priority) VALUES ('T-E02-F01-001', 'Task', ?, ?, 5)`, seed.taskStatus, featID)
	require.NoError(t, err)
	seedAliasHistoryPair(t, ctx, sqlDB, models.EntityTypeFeature, featID, "scoping", seed.featHistTo)
	seedAliasHistoryPair(t, ctx, sqlDB, models.EntityTypeEpic, epicID, "intake", seed.epicHistTo)
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Epic:    parseCustomTestWorkflow(t, aliasReopenEpicYAML),
		Feature: parseCustomTestWorkflow(t, aliasReopenFeatureYAML),
		Task:    parseCustomTestWorkflow(t, aliasReopenTaskYAML),
	})
	coordinator := NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wfSvc)
	return aliasReopenFixture{sqlDB: sqlDB, repoDB: repoDB, epicID: epicID, featID: featID, wfSvc: wfSvc, coordinator: coordinator}
}

func TestAggregateMutationCoordinator_ReopenFromTerminalAliasAndHistory(t *testing.T) {
	cases := []struct {
		name string
		seed aliasReopenSeed
	}{
		{
			name: "stored_alias_status",
			seed: aliasReopenSeed{epicStatus: "legacy_done_epic", featureStatus: "legacy_shipped", epicHistTo: "legacy_done_epic", featHistTo: "legacy_shipped", taskStatus: "building"},
		},
		{
			name: "canonical_status_with_alias_history",
			seed: aliasReopenSeed{epicStatus: "done_epic", featureStatus: "shipped", epicHistTo: "legacy_done_epic", featHistTo: "legacy_shipped", taskStatus: "building"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			fx := setupAliasReopenFixture(t, ":memory:", tc.seed)
			tx, err := fx.repoDB.BeginTxContext(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			err = fx.coordinator.RefreshFeatureAndEpic(ctx, tx, fx.featID, cascadeTrigger{
				triggerKey: "E02-F01", triggerKind: "status_update", triggerType: models.EntityTypeFeature,
			})
			require.NoError(t, err)
			var featStatus, epicStatus string
			require.NoError(t, tx.QueryRowContext(ctx, `SELECT status FROM features WHERE id = ?`, fx.featID).Scan(&featStatus))
			require.NoError(t, tx.QueryRowContext(ctx, `SELECT status FROM epics WHERE id = ?`, fx.epicID).Scan(&epicStatus))
			assert.Equal(t, "scoping", featStatus)
			assert.Equal(t, "intake", epicStatus)
		})
	}
}

func TestTaskService_TransitionRegressionDetectsAliasFeatureReopen(t *testing.T) {
	ctx := context.Background()
	fx := setupAliasReopenFixture(t, filepath.Join(t.TempDir(), "test.db"), aliasReopenSeed{
		epicStatus: "done_epic", featureStatus: "legacy_shipped",
		epicHistTo: "done_epic", featHistTo: "legacy_shipped", taskStatus: "shipped",
	})
	entitySvc := NewEntityService(fx.wfSvc)
	entitySvc.SetHistoryRepo(repository.NewEntityHistoryRepository(fx.repoDB))
	taskSvc := NewTaskService(repository.NewTaskRepository(fx.repoDB), entitySvc, nil)
	taskSvc.SetAggregateMutationCoordinator(fx.coordinator)

	_, err := taskSvc.TransitionStatus(ctx, "T-E02-F01-001", "building", TransitionOptions{Force: true, Reason: "reopen test"})
	require.NoError(t, err)

	var featStatus, epicStatus, epicNotes string
	require.NoError(t, fx.sqlDB.QueryRowContext(ctx, `SELECT status FROM features WHERE id = ?`, fx.featID).Scan(&featStatus))
	require.NoError(t, fx.sqlDB.QueryRowContext(ctx, `SELECT status FROM epics WHERE id = ?`, fx.epicID).Scan(&epicStatus))
	require.NoError(t, fx.sqlDB.QueryRowContext(ctx,
		`SELECT COALESCE(notes, '') FROM entity_history WHERE entity_type = 'epic' AND entity_id = ? ORDER BY changed_at DESC, id DESC LIMIT 1`,
		fx.epicID).Scan(&epicNotes))
	assert.Equal(t, "scoping", featStatus)
	assert.Equal(t, "intake", epicStatus)
	assert.Contains(t, epicNotes, "auto_reopen: triggered by E02-F01 regression (feature)")
}

func TestAggregateMutationCoordinator_CreationReopensCancelledFeature(t *testing.T) {
	ctx := context.Background()
	sqlDB, repoDB := newCoordinatorTestDB(t, ":memory:")
	epicRes, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E03', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := epicRes.LastInsertId()
	require.NoError(t, err)
	featRes, err := sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E03-F01', 'Feat', 'cancelled', ?, 'docs/plan/E03/E03-F01/feature.md')`, epicID)
	require.NoError(t, err)
	featID, err := featRes.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (key, title, status, feature_id, priority) VALUES ('T-E03-F01-001', 'New', 'todo', ?, 5)`, featID)
	require.NoError(t, err)

	tx, err := repoDB.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	coordinator := NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), workflow.NewService(""))
	err = coordinator.RefreshFeatureAndEpic(ctx, tx, featID, cascadeTrigger{
		triggerKey: "T-E03-F01-001", triggerKind: "creation", triggerType: models.EntityTypeTask,
	})
	require.NoError(t, err)

	var featStatus string
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT status FROM features WHERE id = ?`, featID).Scan(&featStatus))
	assert.Equal(t, "active", featStatus)
}

func TestAggregateMutationCoordinator_PropagatesHistoryLookupError(t *testing.T) {
	ctx := context.Background()
	sqlDB, repoDB := newCoordinatorTestDB(t, ":memory:")
	epicRes, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E04', 'Epic', 'completed', 'medium')`)
	require.NoError(t, err)
	epicID, err := epicRes.LastInsertId()
	require.NoError(t, err)
	featRes, err := sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E04-F01', 'Feat', 'completed', ?, 'docs/plan/E04/E04-F01/feature.md')`, epicID)
	require.NoError(t, err)
	featID, err := featRes.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (key, title, status, feature_id, priority) VALUES ('T-E04-F01-001', 'Task', 'todo', ?, 5)`, featID)
	require.NoError(t, err)

	tx, err := repoDB.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	sentinel := errors.New("history db unavailable")
	repo := failingHistoryAggregateRepo{AggregateMutationRepository: repository.NewProgressMutationRepository(), err: sentinel}
	coordinator := NewAggregateMutationCoordinator(repo, workflow.NewService(""))
	err = coordinator.RefreshFeatureAndEpic(ctx, tx, featID, cascadeTrigger{
		triggerKey: "T-E04-F01-001", triggerKind: "regression", triggerType: models.EntityTypeTask,
	})
	require.ErrorIs(t, err, sentinel)
}
