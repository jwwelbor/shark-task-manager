package runner

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type b100InterleavedTask struct {
	*services.TaskService
	db    *sql.DB
	calls int
}

func (a *b100InterleavedTask) TransitionStatus(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	a.calls++
	if _, err := a.db.ExecContext(ctx, "UPDATE tasks SET status='blocked' WHERE key=?", key); err != nil {
		return nil, err
	}
	return a.TaskService.TransitionStatus(ctx, key, target, opts)
}

func TestB100AutomaticAdvanceRejectsCompetingParkingThroughTaskService(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, aggregate := range []bool{false, true} {
			t.Run(fmt.Sprintf("guard=%t/aggregate=%t", enabled, aggregate), func(t *testing.T) { b100AdvanceSourceRace(t, enabled, aggregate) })
		}
	}
}

func b100AdvanceSourceRace(t *testing.T, enabled, aggregate bool) {
	t.Helper()
	ctx := context.Background()
	root := b117WorkflowRoot(t, false)
	wf := workflow.NewService(root)
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	taskService := services.NewTaskService(tasks, entity, nil)
	if aggregate {
		taskService.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
	}
	adapter := &b100InterleavedTask{TaskService: taskService, db: raw}
	deps := b099Deps(adapter, b099Actions(map[string]string{"development": config.ActionAdvanceStatus}))
	deps.WorkflowSvc = wf
	deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: "no outcome"}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome, "%+v", result)
	require.Contains(t, result.Error, services.ErrAdvanceGuardStaleFromStatus.Error())
	require.Equal(t, 1, adapter.calls)
	require.Zero(t, result.StagesCompleted)
	var status string
	require.NoError(t, raw.QueryRow("SELECT status FROM tasks WHERE key=?", b117RunKey).Scan(&status))
	require.Equal(t, "blocked", status)
	var count int
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
	var featureStatus, epicStatus string
	require.NoError(t, raw.QueryRow("SELECT status FROM features WHERE id=?", feature.ID).Scan(&featureStatus))
	require.NoError(t, raw.QueryRow("SELECT status FROM epics WHERE id=?", epic.ID).Scan(&epicStatus))
	require.Equal(t, "active", featureStatus)
	require.Equal(t, "active", epicStatus)
}

type b100RacingTaskRepo struct {
	services.TaskRepository
	db       *sql.DB
	observed models.StatusUpdateParams
}

func (r *b100RacingTaskRepo) GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Task, error) {
	return r.TaskRepository.(*repository.TaskRepository).GetByKeyTx(ctx, tx, key)
}

func (r *b100RacingTaskRepo) GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Task, error) {
	return r.TaskRepository.(*repository.TaskRepository).GetByIDTx(ctx, tx, id)
}

func (r *b100RacingTaskRepo) StatusUpdateRaw(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
	r.observed = params
	if _, err := r.db.ExecContext(ctx, "UPDATE tasks SET status='blocked' WHERE id=?", params.TaskID); err != nil {
		return nil, err
	}
	return r.TaskRepository.StatusUpdateRaw(ctx, params)
}

func (r *b100RacingTaskRepo) StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) ([]string, error) {
	r.observed = params
	if _, err := r.db.ExecContext(ctx, "UPDATE tasks SET status='blocked' WHERE id=?", params.TaskID); err != nil {
		return nil, err
	}
	return r.TaskRepository.StatusUpdateRawWithTx(ctx, tx, params)
}

func TestB100AutomaticAdvanceRejectsParkingBeforeConditionalWrite(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", enabled), func(t *testing.T) { b100AdvanceWriteRace(t, enabled, false) })
	}
	t.Run("aggregate_guard_off", func(t *testing.T) { b100AdvanceWriteRace(t, false, true) })
}

func b100AdvanceWriteRace(t *testing.T, enabled, aggregate bool) {
	t.Helper()
	ctx := context.Background()
	wf := workflow.NewService(b117WorkflowRoot(t, false))
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	race := &b100RacingTaskRepo{TaskRepository: tasks, db: raw}
	svc := services.NewTaskService(race, entity, nil)
	if aggregate {
		svc.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
	}
	deps := b099Deps(svc, b099Actions(map[string]string{"development": config.ActionAdvanceStatus}))
	deps.WorkflowSvc = wf
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome, "%+v", result)
	require.Contains(t, result.Error, services.ErrAdvanceGuardStaleFromStatus.Error())
	require.True(t, race.observed.Guarded)
	require.Equal(t, "development", race.observed.OldStatus)
	require.Zero(t, result.StagesCompleted)
	var status string
	require.NoError(t, raw.QueryRow("SELECT status FROM tasks WHERE key=?", b117RunKey).Scan(&status))
	require.Equal(t, "blocked", status)
	var count int
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
	var featureStatus, epicStatus string
	require.NoError(t, raw.QueryRow("SELECT status FROM features WHERE id=?", feature.ID).Scan(&featureStatus))
	require.NoError(t, raw.QueryRow("SELECT status FROM epics WHERE id=?", epic.ID).Scan(&epicStatus))
	require.Equal(t, "active", featureStatus)
	require.Equal(t, "active", epicStatus)
}

func TestB100CascadeRejectsCompetingParkingThroughTaskService(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", enabled), func(t *testing.T) { b100CascadeSourceRace(t, enabled) })
	}
}

func b100CascadeSourceRace(t *testing.T, enabled bool) {
	t.Helper()
	ctx := context.Background()
	wf := workflow.NewService(b117WorkflowRoot(t, false))
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	adapter := &b100InterleavedTask{TaskService: services.NewTaskService(tasks, entity, nil), db: raw}
	deps := b099Deps(adapter, b099Actions(map[string]string{"development": config.ActionCascade}))
	deps.WorkflowSvc = wf
	deps.ChildrenSvc = b100Children{state: services.CascadeChildrenState{TotalChildren: 1}}
	deps.RunChild = func(context.Context, string, string, RunOptions) (*RunResult, error) {
		t.Fatal("terminal child must not dispatch")
		return nil, nil
	}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome, "%+v", result)
	require.Contains(t, result.Error, services.ErrAdvanceGuardStaleFromStatus.Error())
	require.Equal(t, 1, adapter.calls)
	require.Zero(t, result.StagesCompleted)
	var status string
	require.NoError(t, raw.QueryRow("SELECT status FROM tasks WHERE key=?", b117RunKey).Scan(&status))
	require.Equal(t, "blocked", status)
	var count int
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
}

type b100LegacyInterleavedTask struct{ *b100InterleavedTask }

func (a b100LegacyInterleavedTask) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	info, err := a.b100InterleavedTask.GetNextStatus(ctx, key)
	if err != nil {
		return nil, err
	}
	copy := *info
	copy.Outcomes = nil
	return &copy, nil
}

func TestB100LegacyFallbackRejectsCompetingParkingThroughTaskService(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", enabled), func(t *testing.T) { b100LegacyFallbackSourceRace(t, enabled) })
	}
}

func b100LegacyFallbackSourceRace(t *testing.T, enabled bool) {
	t.Helper()
	ctx := context.Background()
	wf := workflow.NewService(b117WorkflowRoot(t, false))
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	interleaved := &b100InterleavedTask{TaskService: services.NewTaskService(tasks, entity, nil), db: raw}
	adapter := b100LegacyInterleavedTask{interleaved}
	deps := b099Deps(adapter, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	deps.WorkflowSvc = wf
	deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: "no outcome"}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s"})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome, "%+v", result)
	require.Contains(t, result.Error, services.ErrAdvanceGuardStaleFromStatus.Error())
	require.Equal(t, 1, interleaved.calls)
	require.Equal(t, 1, result.StagesCompleted, "the worker dispatch itself completed")
	var status string
	require.NoError(t, raw.QueryRow("SELECT status FROM tasks WHERE key=?", b117RunKey).Scan(&status))
	require.Equal(t, "blocked", status)
	var count int
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=?", task.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
}

type b100LegacyTransitioner struct{ EntityTransitioner }

func (a b100LegacyTransitioner) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	info, err := a.EntityTransitioner.GetNextStatus(ctx, key)
	if err != nil {
		return nil, err
	}
	result := *info
	result.Outcomes = nil
	return &result, nil
}

func TestB100OtherRunnerCallersRejectParkingBeforeConditionalWrite(t *testing.T) {
	for _, action := range []string{config.ActionCascade, config.ActionSpawnAgent} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("action=%s/guard=%t", action, enabled), func(t *testing.T) {
				b100CallerWriteRace(t, action, enabled)
			})
		}
	}
}

func b100CallerWriteRace(t *testing.T, action string, enabled bool) {
	t.Helper()
	logs := captureSlog(t)
	ctx := context.Background()
	wf := workflow.NewService(b117WorkflowRoot(t, false))
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	race := &b100RacingTaskRepo{TaskRepository: tasks, db: raw}
	var transitioner EntityTransitioner = services.NewTaskService(race, entity, nil)
	if action == config.ActionSpawnAgent {
		transitioner = b100LegacyTransitioner{transitioner}
	}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": action}))
	deps.WorkflowSvc = wf
	deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: "no outcome"}, nil)
	deps.ChildrenSvc = b100Children{state: services.CascadeChildrenState{TotalChildren: 1}}
	deps.RunChild = func(context.Context, string, string, RunOptions) (*RunResult, error) {
		t.Fatal("terminal child must not dispatch")
		return nil, nil
	}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s", Observability: obsEnabled(0)})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome, "%+v", result)
	require.Contains(t, result.Error, services.ErrAdvanceGuardStaleFromStatus.Error())
	events := parseEvents(t, logs)
	require.Empty(t, eventsByMsg(events, "run.stage.complete"))
	require.Empty(t, eventsByMsg(events, "run.stage.transition"))
	require.True(t, race.observed.Guarded)
	require.Equal(t, "development", race.observed.OldStatus)
	var status string
	require.NoError(t, raw.QueryRow("SELECT status FROM tasks WHERE key=?", b117RunKey).Scan(&status))
	require.Equal(t, "blocked", status)
	var count int
	for _, query := range []string{"SELECT COUNT(*) FROM task_history", "SELECT COUNT(*) FROM entity_history", "SELECT COUNT(*) FROM advance_guard_consumptions"} {
		require.NoError(t, raw.QueryRow(query).Scan(&count))
		require.Zero(t, count, query)
	}
}
