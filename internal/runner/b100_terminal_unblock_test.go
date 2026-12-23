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
	"github.com/stretchr/testify/require"
)

func TestB100AutomaticTerminalTaskUnblockAndRollback(t *testing.T) {
	for _, guard := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("guard=%t/failure=%t", guard, fail), func(t *testing.T) { b100TerminalUnblock(t, guard, fail) })
		}
	}
}
func b100TerminalUnblock(t *testing.T, guard, fail bool) {
	t.Helper()
	ctx := context.Background()
	wf := b100AggregateWorkflow(t)
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	root := &models.Task{BaseEntity: models.BaseEntity{Key: b117RunKey, Title: "Task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, tasks.Create(ctx, root))
	depends := fmt.Sprintf(`["%s"]`, b117RunKey)
	dependent := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-003", Title: "Dependent"}, FeatureID: feature.ID, Status: "blocked", Priority: 5, DependsOn: &depends}
	require.NoError(t, tasks.Create(ctx, dependent))
	reason := fmt.Sprintf("Prerequisite task %s was reopened", b117RunKey)
	_, err := raw.Exec(`UPDATE tasks SET blocked_reason=?,blocked_at=CURRENT_TIMESTAMP WHERE id=?`, reason, dependent.ID)
	require.NoError(t, err)
	if fail {
		_, err = raw.Exec(`CREATE TRIGGER b100_fail_unblock_aggregate BEFORE UPDATE ON features BEGIN SELECT RAISE(ABORT,'injected aggregate failure'); END`)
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
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(ctx, b117RunKey, RunOptions{EntityType: "task", SessionID: "s"})
	require.NoError(t, err)
	require.Len(t, observed.writes, 1)
	require.True(t, observed.writes[0].Guarded)
	b100AssertUnblock(t, raw, root.ID, dependent.ID, result, guard, fail, reason)
}
func b100AssertUnblock(t *testing.T, db *sql.DB, rootID, dependentID int64, result *RunResult, guard, fail bool, reason string) {
	t.Helper()
	var rootStatus, status string
	var completed, blockedAt sql.NullTime
	var blockedReason sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status,completed_at FROM tasks WHERE id=?`, rootID).Scan(&rootStatus, &completed))
	require.NoError(t, db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE id=?`, dependentID).Scan(&status, &blockedReason, &blockedAt))
	var rootHistory, dependentHistory, ledger int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, rootID).Scan(&rootHistory))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, dependentID).Scan(&dependentHistory))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM advance_guard_consumptions`).Scan(&ledger))
	if fail {
		require.Equal(t, "failed", result.Outcome)
		require.Equal(t, "development", rootStatus)
		require.False(t, completed.Valid)
		require.Equal(t, "blocked", status)
		require.Equal(t, sql.NullString{String: reason, Valid: true}, blockedReason)
		require.True(t, blockedAt.Valid)
		require.Zero(t, rootHistory)
		require.Zero(t, dependentHistory)
		require.Zero(t, ledger)
		return
	}
	require.Equal(t, "completed", result.Outcome)
	require.Equal(t, "completed", rootStatus)
	require.True(t, completed.Valid)
	require.Equal(t, "draft", status)
	require.False(t, blockedReason.Valid)
	require.False(t, blockedAt.Valid)
	require.Equal(t, 1, rootHistory)
	require.Equal(t, 1, dependentHistory)
	if guard {
		require.Equal(t, 1, ledger)
	} else {
		require.Zero(t, ledger)
	}
}
