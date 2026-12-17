package runner

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// With the replay record already written in the aggregate transaction,
// SQLite must serialize a competing writer until that transaction finishes.
type b100GuardLockRepo struct {
	services.TaskRepository
	competitor *sql.Conn
	writeErr   error
	called     bool
}

func (r *b100GuardLockRepo) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Task, error) {
	return r.TaskRepository.(*repository.TaskRepository).GetByKeyTx(ctx, tx, key)
}

func (r *b100GuardLockRepo) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Task, error) {
	return r.TaskRepository.(*repository.TaskRepository).GetByIDTx(ctx, tx, id)
}

func (r *b100GuardLockRepo) StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) ([]string, error) {
	r.called = true
	_, r.writeErr = r.competitor.ExecContext(ctx, "UPDATE tasks SET status='blocked' WHERE id=?", params.TaskID)
	return r.TaskRepository.StatusUpdateRawWithTx(ctx, tx, params)
}

func TestB100GuardedAggregateSerializesCompetingTaskWrite(t *testing.T) {
	ctx := context.Background()
	wf := b100UniqueOutcomeWorkflow(t)
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epicRepo, featureRepo, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, featureRepo.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	b100AssertGuardLock(t, ctx, wf, raw, db, tasks, task)
}

func b100UniqueOutcomeWorkflow(t *testing.T) *workflow.Service {
	t.Helper()
	root := b117WorkflowRoot(t, false)
	path := filepath.Join(root, "workflow", "task.yaml")
	routes, err := os.ReadFile(path)
	require.NoError(t, err)
	uniqueOutcome := strings.Replace(string(routes), ", verified: completed", "", 1)
	require.NotEqual(t, string(routes), uniqueOutcome)
	require.NoError(t, os.WriteFile(path, []byte(uniqueOutcome), 0o600))
	config.ClearWorkflowCache()
	return workflow.NewService(root)
}

func b100AssertGuardLock(t *testing.T, ctx context.Context, wf *workflow.Service, raw *sql.DB, db *repository.DB, tasks *repository.TaskRepository, task *models.Task) {
	t.Helper()
	competitor, err := raw.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = competitor.Close() })
	_, err = competitor.ExecContext(ctx, "PRAGMA busy_timeout=0")
	require.NoError(t, err)
	racing := &b100GuardLockRepo{TaskRepository: tasks, competitor: competitor}
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: true}, repository.NewAdvanceGuardRepository(db))
	svc := services.NewTaskService(racing, entity, nil)
	svc.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
	deps := b099Deps(svc, b099Actions(map[string]string{"development": config.ActionAdvanceStatus}))
	deps.WorkflowSvc = wf
	controller, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := controller.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s"})
	require.NoError(t, err)
	require.True(t, racing.called)
	require.ErrorContains(t, racing.writeErr, "locked")
	require.Equal(t, "completed", result.Outcome, "%+v", result)
	var count int
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions WHERE entity_type='task' AND entity_id=?", task.ID).Scan(&count))
	require.Equal(t, 1, count)
	var session, source, outcome string
	require.NoError(t, raw.QueryRow("SELECT session_id, from_status, outcome FROM advance_guard_consumptions WHERE entity_type='task' AND entity_id=?", task.ID).Scan(&session, &source, &outcome))
	require.Equal(t, "s", session)
	require.Equal(t, "development", source)
	require.Equal(t, "pass", outcome)
	var status string
	require.NoError(t, raw.QueryRow("SELECT status FROM tasks WHERE id=?", task.ID).Scan(&status))
	require.Equal(t, "completed", status)
	_, err = competitor.ExecContext(ctx, "UPDATE tasks SET status='blocked' WHERE id=?", task.ID)
	require.NoError(t, err, "the competing connection can write after the guarded transaction commits")
}
