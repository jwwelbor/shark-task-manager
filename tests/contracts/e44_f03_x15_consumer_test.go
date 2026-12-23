package contracts

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	planhierarchyrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// TestX15_F03_TaskCreationAndAggregateOverV37 verifies E43 -> E44-F03 X-15
// consumer contracts on pure-Go SQLite: Schema v37 entity_history via
// taskcreation.Creator (EntityHistoryRepository.CreateTx +
// TaskRepository.MaxKeyByPrefixTx), AggregateMutationCoordinator ancestor
// reopen/progress refresh, and PlanHierarchyService.DescribeDispatchableChildren.
func TestX15_F03_TaskCreationAndAggregateOverV37(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repoDB.Close() })

	assertE44F03X15Contract(t, ctx, repoDB, root)
}

func assertE44F03X15Contract(t *testing.T, ctx context.Context, repoDB *repository.DB, root string) {
	t.Helper()

	var version int
	require.NoError(t, repoDB.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_version").Scan(&version))
	require.Equal(t, db.CurrentSchemaVersion, version)

	epicID := e43ExecID(t, repoDB.DB, `INSERT INTO epics (key, title, status, priority) VALUES ('E07', 'Epic 7', 'completed', 'medium')`)
	featID := e43ExecID(t, repoDB.DB, `INSERT INTO features (epic_id, key, title, status, file_path) VALUES (?, 'E07-F01', 'Feature 1', 'completed', 'docs/plan/E07/E07-F01/feature.md')`, epicID)

	taskRepo := repository.NewTaskRepository(repoDB)
	epicRepo := repository.NewEpicRepository(repoDB)
	featureRepo := repository.NewFeatureRepository(repoDB)
	wfSvc := workflow.NewService(root)

	assertE44F03MaxKeyByPrefix(t, ctx, repoDB, taskRepo, "T-E07-F01-", "")

	taskSvc := newE44F03TaskService(repoDB, wfSvc, epicRepo, featureRepo, taskRepo, root)
	task1, _, err := taskSvc.CreateTask(ctx, services.CreateTaskInput{
		EpicKey: "E07", FeatureKey: "F01", Title: "X15 task one", AgentType: "developer",
	})
	require.NoError(t, err)
	require.Equal(t, "T-E07-F01-001", task1.Key)

	wantInitial := wfSvc.GetInitialStatusString()
	assertE44F03TaskCreationHistoryAndReopen(t, ctx, repoDB.DB, epicRepo, featureRepo, task1.ID, featID, epicID, wantInitial)
	assertE44F03MaxKeyByPrefix(t, ctx, repoDB, taskRepo, "T-E07-F01-", "T-E07-F01-001")

	task2, _, err := taskSvc.CreateTask(ctx, services.CreateTaskInput{
		EpicKey: "E07", FeatureKey: "F01", Title: "X15 task two", AgentType: "developer",
	})
	require.NoError(t, err)
	require.Equal(t, "T-E07-F01-002", task2.Key)

	e43ExecID(t, repoDB.DB, `INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id) VALUES ('task', ?, 'agent-1', 'sess-1')`, task1.Key)
	_, err = repoDB.ExecContext(ctx, `UPDATE tasks SET status = 'completed' WHERE id = ?`, task2.ID)
	require.NoError(t, err)

	assertE44F03PlanHierarchyDispatch(t, ctx, repoDB, wfSvc, task1.Key)
}

func newE44F03TaskService(
	repoDB *repository.DB,
	wfSvc *workflow.Service,
	epicRepo *repository.EpicRepository,
	featureRepo *repository.FeatureRepository,
	taskRepo *repository.TaskRepository,
	root string,
) *services.TaskService {
	historyRepo := repository.NewEntityHistoryRepository(repoDB)
	entitySvc := services.NewEntityService(wfSvc)
	entitySvc.SetHistoryRepo(historyRepo)
	creator := taskcreation.NewCreator(
		repoDB,
		taskcreation.NewKeyGenerator(taskRepo, featureRepo),
		taskcreation.NewValidator(epicRepo, featureRepo, taskRepo),
		templates.NewRenderer(templates.NewLoader("")),
		taskRepo,
		historyRepo,
		epicRepo,
		featureRepo,
		root,
		wfSvc,
	)
	taskSvc := services.NewTaskService(taskRepo, entitySvc, creator)
	taskSvc.SetAggregateMutationCoordinator(
		services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wfSvc),
	)
	return taskSvc
}

func assertE44F03MaxKeyByPrefix(t *testing.T, ctx context.Context, repoDB *repository.DB, taskRepo *repository.TaskRepository, prefix, want string) {
	t.Helper()
	tx, err := repoDB.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	got, err := taskRepo.MaxKeyByPrefixTx(ctx, tx, prefix)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func assertE44F03TaskCreationHistoryAndReopen(
	t *testing.T,
	ctx context.Context,
	sqlDB *sql.DB,
	epicRepo *repository.EpicRepository,
	featureRepo *repository.FeatureRepository,
	taskID, featID, epicID int64,
	wantInitial string,
) {
	t.Helper()
	var toStatus string
	var fromStatus sql.NullString
	require.NoError(t, sqlDB.QueryRowContext(
		ctx,
		`SELECT from_status, to_status FROM entity_history WHERE entity_type = 'task' AND entity_id = ?`,
		taskID,
	).Scan(&fromStatus, &toStatus))
	require.False(t, fromStatus.Valid)
	require.Equal(t, wantInitial, toStatus)

	feature, err := featureRepo.GetByKey(ctx, "E07-F01")
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatus("active"), feature.Status)

	epic, err := epicRepo.GetByKey(ctx, "E07")
	require.NoError(t, err)
	require.Equal(t, models.EpicStatus("active"), epic.Status)

	for _, row := range []struct {
		entityType string
		entityID   int64
	}{
		{"feature", featID},
		{"epic", epicID},
	} {
		var notes string
		require.NoError(t, sqlDB.QueryRowContext(
			ctx,
			`SELECT notes FROM entity_history WHERE entity_type = ? AND entity_id = ? ORDER BY id DESC LIMIT 1`,
			row.entityType, row.entityID,
		).Scan(&notes))
		require.Contains(t, notes, "auto_reopen:")
	}
}

func assertE44F03PlanHierarchyDispatch(t *testing.T, ctx context.Context, repoDB *repository.DB, wfSvc *workflow.Service, claimedTaskKey string) {
	t.Helper()
	svc := services.NewPlanHierarchyService(
		planhierarchyrepo.NewRepository(repoDB),
		wfSvc,
		nil,
		services.PlanHierarchyEdgeReaders{},
	)
	leaf, err := svc.DescribeDispatchableChildren(ctx, "task", claimedTaskKey)
	require.NoError(t, err)
	require.Equal(t, services.CascadeChildrenState{}, leaf)

	state, err := svc.DescribeDispatchableChildren(ctx, "feature", "E07-F01")
	require.NoError(t, err)
	require.Equal(t, 2, state.TotalChildren)
	require.Equal(t, 1, state.NonTerminalChildren)
	require.Equal(t, []services.CascadeChild{
		{Key: claimedTaskKey, EntityType: models.EntityTypeTask},
	}, state.Children)
}
