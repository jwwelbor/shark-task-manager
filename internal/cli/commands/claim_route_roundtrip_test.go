package commands

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	steprunrepo "github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ctxCheckingClaimRepo struct {
	*fakeClaimRepo
	releaseErr        error
	lastReleaseCtxErr error
	lastReleaseKey    string
	lastReleaseSess   string
	releaseCalls      int
}

func (r *ctxCheckingClaimRepo) ResolveCanonicalEntityKey(_ context.Context, entityType, entityKey string) (string, bool, error) {
	if entityType == "task" && entityKey == "E07-F46-001" {
		return "T-E07-F46-001", true, nil
	}
	return entityKey, false, nil
}

func (r *ctxCheckingClaimRepo) ReleaseSession(ctx context.Context, entityType, entityKey, sessionID string) (bool, error) {
	r.releaseCalls++
	r.lastReleaseCtxErr = ctx.Err()
	r.lastReleaseKey = entityKey
	r.lastReleaseSess = sessionID
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if r.releaseErr != nil {
		return false, r.releaseErr
	}
	return r.fakeClaimRepo.ReleaseSession(ctx, entityType, entityKey, sessionID)
}

// TestTC11a_ClaimRouteCompensatingReleaseOnCanceledContext verifies that when
// StartHostRun fails due to context cancellation, compensating Release runs on
// a non-canceled bounded cleanup context with the canonical entity key and
// session ID, and joins any compensating release error instead of ignoring it.
func TestTC11a_ClaimRouteCompensatingReleaseOnCanceledContext(t *testing.T) {
	devAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}

	t.Run("cleanup_succeeds_after_ctx_cancel_using_canonical_key", func(t *testing.T) {
		claimRepo, stepRepo, cancelCmd := setupCanceledStartHostRunTest(t, devAction, nil)
		cmd := buildClaimRouteCmdForTest()
		cmdCtx, cancel := context.WithCancel(context.Background())
		cancelCmd(cancel)
		cmd.SetArgs([]string{"E07-F46-001", "--session", "sess-cancel", "--route", "claude:sonnet"})
		err := cmd.ExecuteContext(cmdCtx)
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, claimRepo.releaseCalls)
		assert.NoError(t, claimRepo.lastReleaseCtxErr, "compensating release must not inherit canceled ctx")
		assert.Equal(t, "T-E07-F46-001", claimRepo.lastReleaseKey)
		assert.Equal(t, "sess-cancel", claimRepo.lastReleaseSess)
		assert.Empty(t, claimRepo.claims, "claim must be released rather than stranded")
		assert.Empty(t, stepRepo.rows)
	})

	t.Run("release_error_joined_with_start_host_run_error", func(t *testing.T) {
		relErr := errors.New("db locked on release")
		claimRepo, _, cancelCmd := setupCanceledStartHostRunTest(t, devAction, relErr)
		cmd := buildClaimRouteCmdForTest()
		cmdCtx, cancel := context.WithCancel(context.Background())
		cancelCmd(cancel)
		cmd.SetArgs([]string{"E07-F46-001", "--session", "sess-join", "--route", "claude:sonnet"})
		err := cmd.ExecuteContext(cmdCtx)
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, err, relErr)
		assert.Equal(t, 1, claimRepo.releaseCalls)
	})
}

func setupCanceledStartHostRunTest(
	t *testing.T,
	act *config.OrchestratorAction,
	releaseErr error,
) (*ctxCheckingClaimRepo, *fakeStepRunRepo, func(context.CancelFunc)) {
	t.Helper()
	var cancelFn context.CancelFunc
	claimRepo := &ctxCheckingClaimRepo{fakeClaimRepo: newFakeClaimRepo(), releaseErr: releaseErr}
	stepRepo := &fakeStepRunRepo{
		insertErr: func(_ context.Context, _ *models.StepRun) error {
			if cancelFn != nil {
				cancelFn()
			}
			return context.Canceled
		},
	}
	routeSvc := services.NewRouteService(loadTestRoutingConfig(t, `{}`), stepRepo, nil)
	claimSvc := services.NewClaimService(claimRepo, durationPtrForTest(time.Hour))
	claimSvc.SetStepRunCloser(routeSvc)

	origClaim, origRoute := claimSvcOverride, claimRouteDepsOverride
	claimSvcOverride = claimSvc
	claimRouteDepsOverride = &claimRouteDeps{
		routeService: routeSvc,
		stepLookup: func(_ context.Context, _, _ string) (string, *config.OrchestratorAction, error) {
			return "development", act, nil
		},
	}
	t.Cleanup(func() {
		claimSvcOverride = origClaim
		claimRouteDepsOverride = origRoute
	})
	return claimRepo, stepRepo, func(fn context.CancelFunc) { cancelFn = fn }
}

func setupRoundtripSQLiteClaimRouteEnv(t *testing.T) (*sql.DB, *services.RouteService, *config.OrchestratorAction) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "roundtrip.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	ctx := context.Background()

	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E07', 'E07', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, slug, status) VALUES (?, 'E07-F46', 'Routing', 'routing', 'approval')`, epicID)
	require.NoError(t, err)
	featID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, 'T-E07-F46-001', 'Task 1', 'development', 5)`, featID)
	require.NoError(t, err)

	conn := dbconn.NewDB(sqlDB)
	stepRepo := steprunrepo.NewRepository(conn)
	cfg := loadTestRoutingConfig(t, `{"routing":{"classes":{"balanced":["claude:opus","codex:fixture-sol"]}}}`)
	routeSvc := services.NewRouteService(cfg, stepRepo, nil)
	claimSvc := services.NewClaimService(claimrepo.NewRepository(conn), durationPtrForTest(time.Hour))
	claimSvc.SetStepRunCloser(routeSvc)

	devAct := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}
	approvalAct := &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "product-manager",
		Class: "balanced", IndependentOf: []string{"task.development"},
	}
	origClaim, origRoute := claimSvcOverride, claimRouteDepsOverride
	claimSvcOverride = claimSvc
	claimRouteDepsOverride = &claimRouteDeps{
		routeService: routeSvc,
		stepLookup: func(_ context.Context, entityType, _ string) (string, *config.OrchestratorAction, error) {
			if entityType == "feature" {
				return "approval", approvalAct, nil
			}
			return "development", devAct, nil
		},
	}
	t.Cleanup(func() {
		claimSvcOverride = origClaim
		claimRouteDepsOverride = origRoute
	})
	return sqlDB, routeSvc, approvalAct
}

// TestTC09_TC11a_ShortKeyClaimRoundtripSeenByFeatureApproval verifies the
// end-to-end SQLite canonical key roundtrip (AC-09, AC-11, REQ-F-023):
// claiming short task key E07-F46-001 --route claude:opus persists canonical
// T-E07-F46-001 in step_runs, and feature.approval on E07-F46 (plus slugged
// alias E07-F46-routing and shark next/run preflight) sees claude:opus as
// author and drops it.
func TestTC09_TC11a_ShortKeyClaimRoundtripSeenByFeatureApproval(t *testing.T) {
	ctx := context.Background()
	sqlDB, routeSvc, approvalAct := setupRoundtripSQLiteClaimRouteEnv(t)

	cmd := buildClaimRouteCmdForTest()
	cmd.SetArgs([]string{"E07-F46-001", "--session", "sess-short", "--route", "claude:opus"})
	require.NoError(t, cmd.Execute())

	var storedKey string
	require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT entity_key FROM step_runs WHERE session_id = 'sess-short'`).Scan(&storedKey))
	assert.Equal(t, "T-E07-F46-001", storedKey, "step_runs must persist canonical task key, not short alias")

	dec, err := routeSvc.Resolve(ctx, services.RouteRequest{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAct,
	})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-sol", dec.Chosen.String(), "feature approval must see claude:opus author and drop it")
	assert.Equal(t, routing.IndependenceVerified, dec.Independence)
	require.Len(t, dec.Skipped, 1)
	assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)

	// Slugged feature alias on claim --route claude:opus must canonicalize before preflight and block before claiming.
	featClaim := buildClaimRouteCmdForTest()
	featClaim.SetArgs([]string{"E07-F46-routing", "--route", "claude:opus"})
	require.ErrorContains(t, featClaim.Execute(), routing.BlockReasonNoIndependentRoute)

	// Sibling sweep: run preflight with aliased key and canonical NextStatusInfo.EntityKey sees the same author.
	actSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) { return approvalAct, nil },
	}
	transitioner := fixedNextTransitioner{info: &services.NextStatusInfo{EntityKey: "E07-F46", CurrentStatus: "approval"}}
	_, _, _, err = acquireRunLeaseForRunnableActionWithRouteOptions(
		ctx, transitioner, actSvc, nil, "feature", "F46", false, services.HarnessIdentity{},
		routeSvc, runRouteOptions{override: "claude:opus"},
	)
	var rb *routeBlockError
	require.ErrorAs(t, err, &rb)
	assert.Equal(t, routing.BlockReasonNoIndependentRoute, rb.block.Reason)
}

// TestTC11b_SharedSessionReleaseScopesToEntityInSQLite proves that when two
// tasks share an explicit --session ID, releasing task A with route_unavailable
// closes only task A's step_runs row, leaving task B running so task B's later
// normal release records succeeded and feature.approval still sees task B's author.
func TestTC11b_SharedSessionReleaseScopesToEntityInSQLite(t *testing.T) {
	ctx := context.Background()
	sqlDB, routeSvc, approvalAct := setupRoundtripSQLiteClaimRouteEnv(t)

	var featID int64
	require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT id FROM features WHERE key = 'E07-F46'`).Scan(&featID))
	_, err := sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, 'T-E07-F46-002', 'Task 2', 'development', 5)`, featID)
	require.NoError(t, err)

	for _, key := range []string{"T-E07-F46-001", "T-E07-F46-002"} {
		cmd := buildClaimRouteCmdForTest()
		cmd.SetArgs([]string{key, "--session", "sess-shared", "--route", "claude:opus"})
		require.NoError(t, cmd.Execute())
	}

	relA := buildUnclaimCmdForTest()
	relA.SetArgs([]string{"T-E07-F46-001", "--session", "sess-shared", "--outcome", "route_unavailable"})
	require.NoError(t, relA.Execute())

	assertStepRunResultForKey(t, ctx, sqlDB, "T-E07-F46-001", "prework_failed")
	assertStepRunResultForKey(t, ctx, sqlDB, "T-E07-F46-002", "running")

	relB := buildUnclaimCmdForTest()
	relB.SetArgs([]string{"T-E07-F46-002", "--session", "sess-shared", "--outcome", "completed"})
	require.NoError(t, relB.Execute())
	assertStepRunResultForKey(t, ctx, sqlDB, "T-E07-F46-002", "succeeded")

	dec, err := routeSvc.Resolve(ctx, services.RouteRequest{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAct,
	})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-sol", dec.Chosen.String(), "task B's succeeded opus run must block claude:opus on approval")
	assert.Equal(t, routing.IndependenceVerified, dec.Independence)
}

func assertStepRunResultForKey(t *testing.T, ctx context.Context, sqlDB *sql.DB, key, want string) {
	t.Helper()
	var got string
	require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT result FROM step_runs WHERE entity_type = 'task' AND entity_key = ?`, key).Scan(&got))
	assert.Equal(t, want, got, "unexpected step_runs.result for %s", key)
}

// TestTC09_TC11a_TC18_ClaimRoutePropagatesActionLookupErrors verifies B1/C1
// (claim-policy-lookup): unloaded workflow and unknown status errors from
// ActionService.GetStatusAction must fail before claiming and insert zero
// step_runs rows for both concrete routes and model classes, while a known
// status with a nil action remains valid.
func TestTC09_TC11a_TC18_ClaimRoutePropagatesActionLookupErrors(t *testing.T) {
	loadedMissingApproval, err := action.NewActionService("fixture", func(string) (map[string]map[string]action.StatusActionData, error) {
		return map[string]map[string]action.StatusActionData{
			"feature": {
				"known_no_action": {OrchestratorAction: nil},
			},
		}, nil
	})
	require.NoError(t, err)

	errCases := []struct {
		name      string
		actionSvc config.ActionService
		route     string
		wantSub   string
	}{
		{name: "unloaded_workflow_concrete_route", actionSvc: &action.DefaultActionService{}, route: "claude:opus", wantSub: "workflow config not loaded"},
		{name: "unloaded_workflow_model_class", actionSvc: &action.DefaultActionService{}, route: "balanced", wantSub: "workflow config not loaded"},
		{name: "unknown_status_concrete_route", actionSvc: loadedMissingApproval, route: "claude:opus", wantSub: "not found in workflow configuration"},
		{name: "unknown_status_model_class", actionSvc: loadedMissingApproval, route: "balanced", wantSub: "not found in workflow configuration"},
	}

	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			claimRepo, stepRepo := setupDefaultClaimStepLookupEnv(t, "approval", tc.actionSvc)
			cmd := buildClaimRouteCmdForTest()
			cmd.SetArgs([]string{"E07-F46", "--route", tc.route})
			err := cmd.Execute()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantSub)
			assert.Zero(t, claimRepo.claimCalls, "action lookup failure must prevent claiming")
			assert.Empty(t, stepRepo.rows, "action lookup failure must insert zero step_runs rows")
		})
	}

	t.Run("known_status_with_nil_action_remains_valid", func(t *testing.T) {
		claimRepo, stepRepo := setupDefaultClaimStepLookupEnv(t, "known_no_action", loadedMissingApproval)
		cmd := buildClaimRouteCmdForTest()
		cmd.SetArgs([]string{"E07-F46", "--route", "claude:opus"})
		require.NoError(t, cmd.Execute())
		assert.Equal(t, 1, claimRepo.claimCalls)
		require.Len(t, stepRepo.rows, 1)
		assert.Equal(t, "known_no_action", stepRepo.rows[0].Step)
		assert.Equal(t, "opus", stepRepo.rows[0].RequestedModel)
	})
}

func setupDefaultClaimStepLookupEnv(
	t *testing.T,
	status string,
	actionSvc config.ActionService,
) (*fakeClaimRepo, *fakeStepRunRepo) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
	cfgBody := `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgBody), 0o600))

	claimRepo := newFakeClaimRepo()
	stepRepo := &fakeStepRunRepo{
		authors: []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "opus"}},
	}

	origClaim, origRoute := claimSvcOverride, claimRouteDepsOverride
	origBuild, origAct := claimBuildTransitioner, claimGetActionService
	origRepo, origCfg := routeStepRunRepo, cli.GlobalConfig.ConfigFile

	claimSvcOverride = services.NewClaimService(claimRepo, durationPtrForTest(time.Hour))
	claimRouteDepsOverride = nil
	claimBuildTransitioner = func(_ context.Context, _ string) (runner.EntityTransitioner, error) {
		return fixedNextTransitioner{info: &services.NextStatusInfo{EntityKey: "E07-F46", CurrentStatus: status}}, nil
	}
	claimGetActionService = func(_ context.Context) (config.ActionService, error) { return actionSvc, nil }
	routeStepRunRepo = func(_ context.Context) (services.StepRunRepository, error) { return stepRepo, nil }
	cli.GlobalConfig.ConfigFile = cfgPath

	t.Cleanup(func() {
		claimSvcOverride, claimRouteDepsOverride = origClaim, origRoute
		claimBuildTransitioner, claimGetActionService = origBuild, origAct
		routeStepRunRepo, cli.GlobalConfig.ConfigFile = origRepo, origCfg
	})
	return claimRepo, stepRepo
}

type funcNextTransitioner struct {
	fn func(ctx context.Context, key string) (*services.NextStatusInfo, error)
}

func (f funcNextTransitioner) TransitionStatus(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
	return nil, nil
}

func (f funcNextTransitioner) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	return f.fn(ctx, key)
}

// TestTC11a_ClaimRouteStatusDriftAcrossClaim verifies A3 (toctou-status-drift-across-lease):
// if entity status changes between pre-claim preflight and post-claim recording,
// recordClaimRoute detects the drift under lease via stepLookup, releases the
// lease on a non-canceled cleanup context, inserts zero step_runs rows, and
// returns a stale-status error.
func TestTC11a_ClaimRouteStatusDriftAcrossClaim(t *testing.T) {
	t.Run("drift_releases_lease_on_cleanup_ctx_and_skips_step_run", func(t *testing.T) {
		var cancelFn context.CancelFunc
		var lookupKeys []string
		claimRepo, stepRepo := setupClaimStatusDriftEnv(t, nil, func(postClaim bool, key string) (*services.NextStatusInfo, error) {
			lookupKeys = append(lookupKeys, key)
			if !postClaim {
				return &services.NextStatusInfo{EntityKey: "E07-F46", CurrentStatus: "development"}, nil
			}
			cancelFn()
			return &services.NextStatusInfo{EntityKey: "E07-F46", CurrentStatus: "approval"}, nil
		})
		cmdCtx, cancel := context.WithCancel(context.Background())
		cancelFn = cancel
		cmd := buildClaimRouteCmdForTest()
		cmd.SetArgs([]string{"E07-F46", "--session", "sess-drift", "--route", "claude:opus"})
		err := cmd.ExecuteContext(cmdCtx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "development")
		assert.Contains(t, err.Error(), "approval")
		assert.Equal(t, []string{"E07-F46", "E07-F46"}, lookupKeys)
		assert.Equal(t, 1, claimRepo.claimCalls)
		assert.Equal(t, 1, claimRepo.releaseCalls)
		assert.NoError(t, claimRepo.lastReleaseCtxErr, "compensating release must use non-canceled cleanupCtx")
		assert.Equal(t, "E07-F46", claimRepo.lastReleaseKey)
		assert.Equal(t, "sess-drift", claimRepo.lastReleaseSess)
		assert.Empty(t, claimRepo.claims, "drifted claim must not be stranded")
		assert.Empty(t, stepRepo.rows, "must not record step_runs for stale status")
	})

	t.Run("post_claim_lookup_error_releases_lease_and_joins_release_error", func(t *testing.T) {
		lookupErr := errors.New("status lookup failed under lease")
		relErr := errors.New("release failed after lookup error")
		claimRepo, stepRepo := setupClaimStatusDriftEnv(t, relErr, func(postClaim bool, _ string) (*services.NextStatusInfo, error) {
			if !postClaim {
				return &services.NextStatusInfo{EntityKey: "E07-F46", CurrentStatus: "development"}, nil
			}
			return nil, lookupErr
		})
		cmd := buildClaimRouteCmdForTest()
		cmd.SetArgs([]string{"E07-F46", "--session", "sess-lookup-err", "--route", "claude:opus"})
		err := cmd.Execute()
		require.ErrorIs(t, err, lookupErr)
		require.ErrorIs(t, err, relErr)
		assert.Equal(t, 1, claimRepo.releaseCalls)
		assert.Empty(t, stepRepo.rows)
	})
}

func setupClaimStatusDriftEnv(
	t *testing.T,
	releaseErr error,
	nextStatusFn func(postClaim bool, key string) (*services.NextStatusInfo, error),
) (*ctxCheckingClaimRepo, *fakeStepRunRepo) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
	cfgBody := `{"routing":{"classes":{"balanced":["claude:opus","codex:fixture-sol"]}}}`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgBody), 0o600))

	actSvc, err := action.NewActionService("fixture", func(string) (map[string]map[string]action.StatusActionData, error) {
		return map[string]map[string]action.StatusActionData{
			"feature": {
				"development": {OrchestratorAction: &action.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}},
				"approval":    {OrchestratorAction: &action.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "product-manager", Class: "balanced", IndependentOf: []string{"task.development"}}},
			},
		}, nil
	})
	require.NoError(t, err)

	claimRepo := &ctxCheckingClaimRepo{fakeClaimRepo: newFakeClaimRepo(), releaseErr: releaseErr}
	stepRepo := &fakeStepRunRepo{
		authors: []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "opus"}},
	}
	origClaim, origRoute := claimSvcOverride, claimRouteDepsOverride
	origBuild, origAct := claimBuildTransitioner, claimGetActionService
	origRepo, origCfg := routeStepRunRepo, cli.GlobalConfig.ConfigFile

	claimSvcOverride = services.NewClaimService(claimRepo, durationPtrForTest(time.Hour))
	claimRouteDepsOverride = nil
	claimBuildTransitioner = func(_ context.Context, _ string) (runner.EntityTransitioner, error) {
		return funcNextTransitioner{fn: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
			return nextStatusFn(claimRepo.claimCalls > 0, key)
		}}, nil
	}
	claimGetActionService = func(_ context.Context) (config.ActionService, error) { return actSvc, nil }
	routeStepRunRepo = func(_ context.Context) (services.StepRunRepository, error) { return stepRepo, nil }
	cli.GlobalConfig.ConfigFile = cfgPath
	t.Cleanup(func() {
		claimSvcOverride, claimRouteDepsOverride = origClaim, origRoute
		claimBuildTransitioner, claimGetActionService = origBuild, origAct
		routeStepRunRepo, cli.GlobalConfig.ConfigFile = origRepo, origCfg
	})
	return claimRepo, stepRepo
}
