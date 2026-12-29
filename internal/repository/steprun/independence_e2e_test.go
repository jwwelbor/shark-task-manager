package steprun_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type e2eTransitioner struct {
	status string
}

func (e *e2eTransitioner) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	if e.status == "completed" {
		return &services.NextStatusInfo{EntityKey: key, CurrentStatus: "completed", IsTerminal: true}, nil
	}
	return &services.NextStatusInfo{
		EntityKey:            key,
		CurrentStatus:        e.status,
		AvailableTransitions: []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "completed"}}},
		Outcomes:             map[string]string{"pass": "completed"},
	}, nil
}

func (e *e2eTransitioner) TransitionStatus(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
	e.status = target
	return &services.TransitionResult{ToStatus: target}, nil
}

type e2ePassDispatcher struct {
	name  string
	calls int
}

func (d *e2ePassDispatcher) Dispatch(_ context.Context, _ runner.DispatchInput) (*runner.DispatchResult, error) {
	d.calls++
	return &runner.DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
}

func (d *e2ePassDispatcher) Name() string { return d.name }

func (d *e2ePassDispatcher) BuildCommand(_ runner.DispatchInput) (string, error) { return d.name, nil }

func openE2EStore(t *testing.T) (*sql.DB, *steprun.Repository) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "is4.db")
	sqlDB, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, steprun.NewRepository(dbconn.NewDB(sqlDB))
}

func loadE2EConfig(t *testing.T, rawJSON string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(path, []byte(rawJSON), 0o600))
	cfg, err := config.NewManager(path).Load()
	require.NoError(t, err)
	return cfg
}

func newE2EReviewController(
	t *testing.T,
	repo *steprun.Repository,
	cfgJSON string,
	status string,
	independentOf []string,
) (*runner.RunController, map[string]*e2ePassDispatcher) {
	t.Helper()
	cfg := loadE2EConfig(t, cfgJSON)
	router := services.NewRouteService(cfg, repo, func(routing.Route, string) error { return nil })
	actSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*config.OrchestratorAction, error) {
			return &config.OrchestratorAction{
				Action: config.ActionSpawnAgent, AgentType: "tech-lead", Class: "balanced", IndependentOf: independentOf,
			}, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, s string, _ map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{
				Action: config.ActionSpawnAgent, AgentType: "tech-lead", Class: "balanced", IndependentOf: independentOf, Instruction: "review " + s,
			}, nil
		},
	}
	disps := map[string]*e2ePassDispatcher{
		"claude": {name: "claude"},
		"codex":  {name: "codex"},
		"agy":    {name: "agy"},
	}
	dispMap := map[string]runner.AgentDispatcher{
		"claude": disps["claude"], "anthropic": disps["claude"], "": disps["claude"],
		"codex": disps["codex"], "openai": disps["codex"],
		"agy": disps["agy"],
	}
	ctrl, err := runner.NewRunController(runner.RunControllerDeps{
		Transitioner: &e2eTransitioner{status: status},
		ActionSvc:    actSvc,
		WorkflowSvc:  workflow.NewService(""),
		Dispatchers:  dispMap,
		Router:       router,
	})
	require.NoError(t, err)
	return ctrl, disps
}

func seedIS4Hierarchy(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E46', 'E46', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E46-F01', 'F01', 'active')`, epicID)
	require.NoError(t, err)
	featID, err := res.LastInsertId()
	require.NoError(t, err)

	tasks := []struct {
		key, launcher, req, rep string
		res                     models.StepRunResult
	}{
		{"T-E46-F01-001", "claude", "sonnet", "claude-sonnet-4-6", models.StepRunResultSucceeded},
		{"T-E46-F01-002", "claude", "sonnet", "", models.StepRunResultPartwayFailed},
		{"T-E46-F01-003", "claude", "sonnet", "", models.StepRunResultRunning},
		{"T-E46-F01-004", "codex", "fixture-terra", "", models.StepRunResultPreworkFailed},
	}
	for _, tk := range tasks {
		_, err := sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, ?, ?, 'completed', 5)`, featID, tk.key, tk.key)
		require.NoError(t, err)
		id, err := repo.Insert(ctx, &models.StepRun{
			EntityType: models.EntityTypeTask, EntityKey: tk.key, Step: "development", Attempt: 1,
			Launcher: tk.launcher, RequestedModel: tk.req, ReportedModel: tk.rep,
			RouteSource: "workflow_step", RecordedBy: models.StepRunRecordedByRun, Result: models.StepRunResultRunning,
		})
		require.NoError(t, err)
		if tk.res != models.StepRunResultRunning {
			_, err = repo.Finish(ctx, id, tk.res, "", nil, tk.rep)
			require.NoError(t, err)
		}
	}
}

func queryStepRunIndependence(t *testing.T, ctx context.Context, sqlDB *sql.DB, entityKey, step string) (string, string, string) {
	t.Helper()
	var launcher, ind, reason string
	err := sqlDB.QueryRowContext(ctx,
		`SELECT launcher, independence, override_reason FROM step_runs WHERE entity_key = ? AND step = ? ORDER BY id DESC LIMIT 1`,
		entityKey, step,
	).Scan(&launcher, &ind, &reason)
	require.NoError(t, err)
	return launcher, ind, reason
}

// TestIS4_EndToEndSQLiteIndependenceWithRunController verifies IS-4 end-to-end:
// Schema v38 SQLite -> steprun.Repository -> services.RouteService ->
// routing.Resolve -> runner.RunController across verified,
// unverified_single_route, no_independent_route pause, --allow-same-model
// override, and cascade-delete -> unverified_unknown_model.
func TestIS4_EndToEndSQLiteIndependenceWithRunController(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openE2EStore(t)
	seedIS4Hierarchy(t, ctx, sqlDB, repo)

	t.Run("multi_route_skips_sonnet_and_records_verified", func(t *testing.T) {
		assertIS4MultiRouteVerified(t, ctx, sqlDB, repo)
	})
	t.Run("stock_single_route_degrades_with_unverified_single_route", func(t *testing.T) {
		assertIS4StockDegrades(t, ctx, sqlDB, repo)
	})
	t.Run("strict_all_collide_pauses_and_inserts_zero_review_rows", func(t *testing.T) {
		assertIS4StrictAllCollidePauses(t, ctx, sqlDB, repo)
	})
	t.Run("allow_same_model_override_persists_byte_exact_reason", func(t *testing.T) {
		assertIS4AllowSameModelOverride(t, ctx, sqlDB, repo)
	})
	t.Run("task_delete_cascades_step_runs_yielding_unverified_unknown_model", func(t *testing.T) {
		assertIS4CascadeDeleteYieldsUnknown(t, ctx, sqlDB, repo)
	})
}

func assertIS4MultiRouteVerified(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	ctrl, disps := newE2EReviewController(t, repo,
		`{"routing":{"classes":{"balanced":["claude:sonnet","codex:fixture-terra"]}}}`,
		"approval", []string{"task.development"},
	)
	res, err := ctrl.Run(ctx, "E46-F01", runner.RunOptions{EntityType: "feature", MaxDispatches: 1})
	require.NoError(t, err)
	assert.Equal(t, "completed", res.Outcome)
	assert.Zero(t, disps["claude"].calls)
	assert.Equal(t, 1, disps["codex"].calls)
	launcher, ind, reason := queryStepRunIndependence(t, ctx, sqlDB, "E46-F01", "approval")
	assert.Equal(t, "codex", launcher)
	assert.Equal(t, string(models.StepRunIndependenceVerified), ind)
	assert.Empty(t, reason)
}

func assertIS4StockDegrades(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	ctrl, disps := newE2EReviewController(t, repo, `{}`, "integration_review", []string{"task.development"})
	res, err := ctrl.Run(ctx, "E46", runner.RunOptions{EntityType: "epic", MaxDispatches: 1})
	require.NoError(t, err)
	assert.Equal(t, "completed", res.Outcome)
	assert.Equal(t, 1, disps["claude"].calls)
	launcher, ind, _ := queryStepRunIndependence(t, ctx, sqlDB, "E46", "integration_review")
	assert.Equal(t, "claude", launcher)
	assert.Equal(t, string(models.StepRunIndependenceUnverifiedSingleRoute), ind)
}

func assertIS4StrictAllCollidePauses(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	ctrl, disps := newE2EReviewController(t, repo,
		`{"routing":{"classes":{"balanced":["claude:sonnet","agy:claude-sonnet-5-5"]}}}`,
		"code_review", []string{"task.development"},
	)
	res, err := ctrl.Run(ctx, "E46-F01", runner.RunOptions{EntityType: "feature", MaxDispatches: 1})
	require.NoError(t, err)
	assert.Equal(t, "paused", res.Outcome)
	assert.Contains(t, res.Error, "no_independent_route")
	assert.Zero(t, disps["claude"].calls)
	assert.Zero(t, disps["agy"].calls)
	var count int
	require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM step_runs WHERE entity_key = 'E46-F01' AND step = 'code_review'`).Scan(&count))
	assert.Zero(t, count)
}

func assertIS4AllowSameModelOverride(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	ctrl, disps := newE2EReviewController(t, repo,
		`{"routing":{"classes":{"balanced":["claude:sonnet","agy:claude-sonnet-5-5"]}}}`,
		"code_review", []string{"task.development"},
	)
	reason := "  owner approved\n日本語  "
	res, err := ctrl.Run(ctx, "E46-F01", runner.RunOptions{
		EntityType: "feature", RouteOverride: "claude:sonnet",
		AllowSameModel: reason, AllowSameModelSet: true, MaxDispatches: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "completed", res.Outcome)
	assert.Equal(t, 1, disps["claude"].calls)
	launcher, ind, stored := queryStepRunIndependence(t, ctx, sqlDB, "E46-F01", "code_review")
	assert.Equal(t, "claude", launcher)
	assert.Equal(t, string(models.StepRunIndependenceOverridden), ind)
	assert.Equal(t, reason, stored)
}

func assertIS4CascadeDeleteYieldsUnknown(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *steprun.Repository) {
	t.Helper()
	_, err := sqlDB.ExecContext(ctx, `DELETE FROM tasks WHERE key LIKE 'T-E46-F01-%'`)
	require.NoError(t, err)
	ctrl, _ := newE2EReviewController(t, repo, `{}`, "approval", []string{"task.development"})
	res, err := ctrl.Run(ctx, "E46-F01", runner.RunOptions{EntityType: "feature", MaxDispatches: 1})
	require.NoError(t, err)
	assert.Equal(t, "completed", res.Outcome)
	_, ind, _ := queryStepRunIndependence(t, ctx, sqlDB, "E46-F01", "approval")
	assert.Equal(t, string(models.StepRunIndependenceUnverifiedUnknown), ind)
}
