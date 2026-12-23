package runner

import (
	"context"
	"database/sql"
	"fmt"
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

type b100ObservedTaskRepo struct {
	services.TaskRepository
	writes []models.StatusUpdateParams
}

func (r *b100ObservedTaskRepo) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Task, error) {
	return r.TaskRepository.(*repository.TaskRepository).GetByKeyTx(ctx, tx, key)
}

func (r *b100ObservedTaskRepo) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Task, error) {
	return r.TaskRepository.(*repository.TaskRepository).GetByIDTx(ctx, tx, id)
}

func (r *b100ObservedTaskRepo) StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, p models.StatusUpdateParams) ([]string, error) {
	r.writes = append(r.writes, p)
	return r.TaskRepository.StatusUpdateRawWithTx(ctx, tx, p)
}

func TestB100AutomaticTerminalTaskAggregateCommitAndRollback(t *testing.T) {
	for _, guard := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("guard=%t/failure=%t", guard, fail), func(t *testing.T) { b100TerminalAggregate(t, guard, fail) })
		}
	}
}
func b100TerminalAggregate(t *testing.T, guard, fail bool) {
	t.Helper()
	logs := captureSlog(t)
	ctx := context.Background()
	wf := b100AggregateWorkflow(t)
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	if fail {
		_, err := raw.Exec(`CREATE TRIGGER b100_fail_aggregate BEFORE UPDATE ON features BEGIN SELECT RAISE(ABORT,'injected aggregate failure'); END`)
		require.NoError(t, err)
	}
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: guard}, repository.NewAdvanceGuardRepository(db))
	observed := &b100ObservedTaskRepo{TaskRepository: tasks}
	svc := services.NewTaskService(observed, entity, nil)
	svc.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
	deps := b099Deps(svc, b099Actions(map[string]string{"development": config.ActionAdvanceStatus}))
	deps.WorkflowSvc = wf
	controller, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := controller.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s", Observability: obsEnabled(0)})
	require.NoError(t, err)
	require.Len(t, observed.writes, 1)
	require.True(t, observed.writes[0].Guarded)
	require.Equal(t, "development", observed.writes[0].OldStatus)
	b100AssertTerminalAggregate(t, raw, task.ID, feature.ID, epic.ID, result, guard, fail)
	if fail {
		events := parseEvents(t, logs)
		require.Empty(t, eventsByMsg(events, "run.stage.complete"))
		require.Empty(t, eventsByMsg(events, "run.stage.transition"))
	}
}
func b100AssertTerminalAggregate(t *testing.T, db *sql.DB, taskID, featureID, epicID int64, result *RunResult, guard, fail bool) {
	t.Helper()
	var status, featureStatus, epicStatus string
	var completed sql.NullTime
	var progress float64
	require.NoError(t, db.QueryRow(`SELECT status,completed_at FROM tasks WHERE id=?`, taskID).Scan(&status, &completed))
	require.NoError(t, db.QueryRow(`SELECT status,progress_pct FROM features WHERE id=?`, featureID).Scan(&featureStatus, &progress))
	require.NoError(t, db.QueryRow(`SELECT status FROM epics WHERE id=?`, epicID).Scan(&epicStatus))
	var history, ledger, entityHistory int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, taskID).Scan(&history))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM advance_guard_consumptions`).Scan(&ledger))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&entityHistory))
	if fail {
		require.Equal(t, "failed", result.Outcome)
		require.Contains(t, result.Error, "injected aggregate failure")
		require.Equal(t, "development", status)
		require.False(t, completed.Valid)
		require.Equal(t, "active", featureStatus)
		require.Equal(t, "active", epicStatus)
		require.Zero(t, history)
		require.Zero(t, entityHistory)
		require.Zero(t, result.StagesCompleted)
		require.Zero(t, ledger)
		return
	}
	require.Equal(t, "completed", result.Outcome)
	require.Equal(t, "completed", status)
	require.True(t, completed.Valid)
	require.Equal(t, 100.0, progress)
	require.Equal(t, "completed", featureStatus)
	require.Equal(t, "completed", epicStatus)
	require.Equal(t, 1, history)
	if guard {
		require.Equal(t, 1, ledger)
	} else {
		require.Zero(t, ledger)
	}
}

func b100AggregateWorkflow(t *testing.T) *workflow.Service {
	t.Helper()
	root := b117WorkflowRoot(t, false)
	path := filepath.Join(root, "workflow", "task.yaml")
	routes, err := os.ReadFile(path)
	require.NoError(t, err)
	unique := strings.Replace(string(routes), ", verified: completed", "", 1)
	unique = strings.Replace(unique, "  completed:\n    phase: done", "  completed:\n    progress_weight: 1.0\n    phase: done", 1)
	require.NotEqual(t, string(routes), unique)
	require.NoError(t, os.WriteFile(path, []byte(unique), 0600))
	const parent = `version: "1.0"
start: active
steps:
  active:
    phase: development
    action: cascade
    outcomes: {pass: completed}
  completed:
    phase: done
    action: archive
    terminal: true
`
	for _, name := range []string{"feature.yaml", "epic.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "workflow", name), []byte(parent), 0600))
	}
	config.ClearWorkflowCache()
	return workflow.NewService(root)
}
