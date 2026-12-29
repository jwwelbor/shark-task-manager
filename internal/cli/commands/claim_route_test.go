package commands

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeStepRunRepo struct {
	mu        sync.Mutex
	rows      []*models.StepRun
	authors   []routing.Author
	insertErr func(ctx context.Context, run *models.StepRun) error
}

func (r *fakeStepRunRepo) Insert(ctx context.Context, run *models.StepRun) (int64, error) {
	if r.insertErr != nil {
		if err := r.insertErr(ctx, run); err != nil {
			return 0, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *run
	cp.ID = int64(len(r.rows) + 1)
	r.rows = append(r.rows, &cp)
	return cp.ID, nil
}

func (r *fakeStepRunRepo) Finish(_ context.Context, id int64, result models.StepRunResult, failureClass string, outputTokens *int, reportedModel string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, row := range r.rows {
		if row.ID == id && row.Result == models.StepRunResultRunning {
			row.Result = result
			row.FailureClass = failureClass
			row.OutputTokens = outputTokens
			row.ReportedModel = reportedModel
			now := time.Now().UTC()
			row.EndedAt = &now
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeStepRunRepo) FinishBySession(_ context.Context, entityType models.EntityType, entityKey, sessionID, outcome string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target := models.StepRunResultSucceeded
	if outcome == "route_unavailable" {
		target = models.StepRunResultPreworkFailed
	}
	key := strings.ToUpper(strings.TrimSpace(entityKey))
	var updated int64
	for _, row := range r.rows {
		if row.EntityType == entityType &&
			strings.ToUpper(strings.TrimSpace(row.EntityKey)) == key &&
			row.SessionID == sessionID &&
			row.RecordedBy == models.StepRunRecordedByClaim &&
			row.Result == models.StepRunResultRunning {
			row.Result = target
			now := time.Now().UTC()
			row.EndedAt = &now
			updated++
		}
	}
	return updated, nil
}

func (r *fakeStepRunRepo) ListAuthorsForHierarchy(context.Context, models.EntityType, string, []string) ([]routing.Author, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.authors, nil
}

var _ services.StepRunRepository = (*fakeStepRunRepo)(nil)

func buildClaimRouteCmdForTest() *cobra.Command {
	cmd := buildClaimCmdForTest()
	cmd.Flags().String("route", "", "")
	cmd.Flags().String("allow-same-model", "", "")
	return cmd
}

func setupClaimRouteTest(
	t *testing.T,
	rawCfg string,
	step string,
	act *config.OrchestratorAction,
) (*fakeClaimRepo, *fakeStepRunRepo) {
	t.Helper()
	claimRepo := newFakeClaimRepo()
	stepRepo := &fakeStepRunRepo{}
	cfg := loadTestRoutingConfig(t, rawCfg)
	routeSvc := services.NewRouteService(cfg, stepRepo, nil)

	claimSvc := services.NewClaimService(claimRepo, durationPtrForTest(time.Hour))
	claimSvc.SetStepRunCloser(routeSvc)

	origClaim := claimSvcOverride
	origRouteDeps := claimRouteDepsOverride
	claimSvcOverride = claimSvc
	claimRouteDepsOverride = &claimRouteDeps{
		routeService: routeSvc,
		stepLookup: func(_ context.Context, _, _ string) (string, *config.OrchestratorAction, error) {
			return step, act, nil
		},
	}
	t.Cleanup(func() {
		claimSvcOverride = origClaim
		claimRouteDepsOverride = origRouteDeps
	})
	return claimRepo, stepRepo
}

// TestClaimCmd_RegistersRouteFlag ensures production claimCmd exposes --route
// and --allow-same-model.
func TestClaimCmd_RegistersRouteFlag(t *testing.T) {
	assert.NotNil(t, claimCmd.Flags().Lookup("route"), "claimCmd must register --route")
	assert.NotNil(t, claimCmd.Flags().Lookup("allow-same-model"), "claimCmd must register --allow-same-model")
}

// TestTC11a_ClaimRouteProvenanceAndHarnessIsolation verifies TC-11a (AC-11, REQ-F-018):
// matches chosen route, matches fallback route, explicit override, plain claim without --route,
// and --harness-model never leaks into step_runs.
func TestTC11a_ClaimRouteProvenanceAndHarnessIsolation(t *testing.T) {
	rawCfg := `{"routing":{"classes":{"balanced":["claude:sonnet","codex:fixture-terra"]}}}`
	devAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}

	cases := []struct {
		name           string
		route          string
		wantLauncher   string
		wantModel      string
		wantClass      string
		wantSource     string
		wantNoStepRuns bool
	}{
		{name: "case_A_matches_chosen_route", route: "claude:sonnet", wantLauncher: "claude", wantModel: "sonnet", wantClass: "balanced", wantSource: "workflow_step"},
		{name: "case_B_matches_fallback_route", route: "codex:fixture-terra", wantLauncher: "codex", wantModel: "fixture-terra", wantClass: "balanced", wantSource: "workflow_step"},
		{name: "case_C_explicit_override_not_in_candidates", route: "agy:fixture-neon", wantLauncher: "agy", wantModel: "fixture-neon", wantClass: "", wantSource: "flag"},
		{name: "case_D_no_route_inserts_zero_step_runs", wantNoStepRuns: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, stepRepo := setupClaimRouteTest(t, rawCfg, "development", devAction)
			args := []string{"T-E07-F46-001", "--harness", "claude", "--harness-model", "opus"}
			if tc.route != "" {
				args = append(args, "--route", tc.route)
			}
			cmd := buildClaimRouteCmdForTest()
			cmd.SetArgs(args)
			require.NoError(t, cmd.Execute())
			if tc.wantNoStepRuns {
				assert.Empty(t, stepRepo.rows)
				return
			}
			require.Len(t, stepRepo.rows, 1)
			row := stepRepo.rows[0]
			assert.Equal(t, models.StepRunRecordedByClaim, row.RecordedBy)
			assert.Equal(t, "development", row.Step)
			assert.Equal(t, tc.wantLauncher, row.Launcher)
			assert.Equal(t, tc.wantModel, row.RequestedModel)
			assert.Equal(t, "", row.ReportedModel)
			assert.Equal(t, tc.wantClass, row.ModelClass)
			assert.Equal(t, tc.wantSource, row.RouteSource)
			assert.Equal(t, models.StepRunResultRunning, row.Result)
			assert.NotEmpty(t, row.SessionID)
		})
	}
}

// TestTC21b_ClaimRouteFailsBeforeClaimOnMalformedRouting verifies TC-21b (REQ-F-007):
// shark claim --route fails before acquiring a claim when routing config is malformed,
// while plain shark claim (no --route) still succeeds.
func TestTC21b_ClaimRouteFailsBeforeClaimOnMalformedRouting(t *testing.T) {
	badCfg := `{"routing":{"classes":{"deep":["claude:opus","badlauncher:x"]}}}`
	devAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "deep"}

	t.Run("claim_with_route_fails_before_claiming", func(t *testing.T) {
		claimRepo, stepRepo := setupClaimRouteTest(t, badCfg, "development", devAction)
		cmd := buildClaimRouteCmdForTest()
		cmd.SetArgs([]string{"T-E07-F46-001", "--route", "deep"})
		err := cmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "routing.classes.deep[1]")
		assert.Zero(t, claimRepo.claimCalls, "must not claim when routing config is malformed")
		assert.Empty(t, stepRepo.rows)
	})

	t.Run("plain_claim_without_route_succeeds", func(t *testing.T) {
		claimRepo, stepRepo := setupClaimRouteTest(t, badCfg, "development", devAction)
		cmd := buildClaimRouteCmdForTest()
		cmd.SetArgs([]string{"T-E07-F46-001"})
		require.NoError(t, cmd.Execute())
		assert.Equal(t, 1, claimRepo.claimCalls)
		assert.Empty(t, stepRepo.rows)
	})
}

// TestTC21b_ClaimRoutePropagatesConfigLoadErrors verifies F1 (config-load):
// shark claim --route fails before acquiring a claim when config JSON is
// corrupt or unreadable, plain shark claim still succeeds, and missing files
// preserve shipped defaults.
func TestTC21b_ClaimRoutePropagatesConfigLoadErrors(t *testing.T) {
	corruptPath := filepath.Join(t.TempDir(), "corrupt.json")
	require.NoError(t, os.WriteFile(corruptPath, []byte(`{"routing":`), 0o600))
	unreadablePath := t.TempDir()

	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "invalid_json", path: corruptPath},
		{name: "unreadable_config", path: unreadablePath},
	} {
		t.Run(tc.name+"_blocks_routed_claim_and_spares_plain_claim", func(t *testing.T) {
			assertClaimConfigLoadErrorSparesPlainClaim(t, tc.path)
		})
	}

	t.Run("missing_file_preserves_shipped_defaults", func(t *testing.T) {
		origRoute, origCfg, origRepo := claimRouteDepsOverride, cli.GlobalConfig.ConfigFile, routeStepRunRepo
		claimRouteDepsOverride = nil
		cli.GlobalConfig.ConfigFile = filepath.Join(t.TempDir(), "missing.json")
		routeStepRunRepo = func(context.Context) (services.StepRunRepository, error) { return &fakeStepRunRepo{}, nil }
		t.Cleanup(func() {
			claimRouteDepsOverride, cli.GlobalConfig.ConfigFile, routeStepRunRepo = origRoute, origCfg, origRepo
		})

		deps, err := resolveClaimRouteDeps(context.Background(), true)
		require.NoError(t, err)
		dec, err := deps.routeService.Resolve(context.Background(), services.RouteRequest{
			EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development",
			Action: &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"},
		})
		require.NoError(t, err)
		assert.Equal(t, "claude:sonnet", dec.Chosen.String())
	})
}

func assertClaimConfigLoadErrorSparesPlainClaim(t *testing.T, cfgPath string) {
	t.Helper()
	claimRepo := newFakeClaimRepo()
	origClaim, origRoute, origCfg := claimSvcOverride, claimRouteDepsOverride, cli.GlobalConfig.ConfigFile
	claimSvcOverride = services.NewClaimService(claimRepo, durationPtrForTest(time.Hour))
	claimRouteDepsOverride = nil
	cli.GlobalConfig.ConfigFile = cfgPath
	t.Cleanup(func() {
		claimSvcOverride, claimRouteDepsOverride, cli.GlobalConfig.ConfigFile = origClaim, origRoute, origCfg
	})

	routed := buildClaimRouteCmdForTest()
	routed.SetArgs([]string{"T-E07-F46-001", "--route", "deep"})
	err := routed.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load config")
	assert.Zero(t, claimRepo.claimCalls, "must not claim when config fails to load")

	plain := buildClaimRouteCmdForTest()
	plain.SetArgs([]string{"T-E07-F46-001"})
	require.NoError(t, plain.Execute())
	assert.Equal(t, 1, claimRepo.claimCalls)
}

// TestIS3_HostRiderLoopNextClaimRelease verifies IS-3 (Check 11, X-11):
// shark next -> shark claim --route -> shark release --outcome route_unavailable
// -> retry fallback route -> normal release closes rows cleanly.
func TestIS3_HostRiderLoopNextClaimRelease(t *testing.T) {
	rawCfg := `{"routing":{"classes":{"balanced":["claude:sonnet","codex:fixture-terra"]}}}`
	devAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}

	// Step 1: shark next --json emits route and fallback_routes.
	cfg := loadTestRoutingConfig(t, rawCfg)
	cache := routingNextTestCache(t, "task", "development", devAction, "dev prompt", cfg, nil, nil)
	nextOut, err := runHarnessNextCommand(t, cache, []string{"T-E07-F46-001"})
	require.NoError(t, err)
	var nextResp NextResponse
	require.NoError(t, json.Unmarshal([]byte(nextOut), &nextResp))
	assert.Equal(t, "claude:sonnet", nextResp.Route)
	assert.Equal(t, []string{"codex:fixture-terra"}, nextResp.FallbackRoutes)

	// Step 2: Host claims chosen route, hits pre-work failure, releases with route_unavailable.
	_, stepRepo := setupClaimRouteTest(t, rawCfg, "development", devAction)
	claim1 := buildClaimRouteCmdForTest()
	claim1.SetArgs([]string{"T-E07-F46-001", "--session", "sess-1", "--route", nextResp.Route, "--harness", "claude", "--harness-model", "opus"})
	require.NoError(t, claim1.Execute())

	rel1 := buildUnclaimCmdForTest()
	rel1.SetArgs([]string{"T-E07-F46-001", "--session", "sess-1", "--outcome", "route_unavailable"})
	require.NoError(t, rel1.Execute())

	// Step 3: Host retries fallback route and releases normally.
	claim2 := buildClaimRouteCmdForTest()
	claim2.SetArgs([]string{"T-E07-F46-001", "--session", "sess-2", "--route", nextResp.FallbackRoutes[0], "--harness", "claude", "--harness-model", "opus"})
	require.NoError(t, claim2.Execute())

	rel2 := buildUnclaimCmdForTest()
	rel2.SetArgs([]string{"T-E07-F46-001", "--session", "sess-2", "--outcome", "completed"})
	require.NoError(t, rel2.Execute())

	require.Len(t, stepRepo.rows, 2)
	assert.Equal(t, "sonnet", stepRepo.rows[0].RequestedModel)
	assert.Equal(t, models.StepRunResultPreworkFailed, stepRepo.rows[0].Result)
	assert.Equal(t, "fixture-terra", stepRepo.rows[1].RequestedModel)
	assert.Equal(t, models.StepRunResultSucceeded, stepRepo.rows[1].Result)
}

// TestTC18_ClaimAllowSameModelAndIndependence verifies TC-18 and AC-T2 for shark claim:
// --allow-same-model without --route errors before claiming; colliding --route
// without override fails before claiming; colliding --route with valid reason
// persists independence=overridden and byte-exact override_reason; stock single-route
// 2A-degrade claim succeeds with unverified_single_route.
func TestTC18_ClaimAllowSameModelAndIndependence(t *testing.T) {
	approval := &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "product-manager", Class: "balanced", IndependentOf: []string{"task.development"},
	}
	opusAuthors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "opus"}}

	t.Run("allow_same_model_without_route_fails_before_claim", func(t *testing.T) {
		assertClaimRouteRejectedBeforeClaim(t, `{}`, approval, opusAuthors, []string{"E07-F46", "--allow-same-model", "owner ok"}, "--route")
	})
	t.Run("colliding_route_without_allow_fails_before_claim", func(t *testing.T) {
		cfg := `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`
		assertClaimRouteRejectedBeforeClaim(t, cfg, approval, opusAuthors, []string{"E07-F46", "--route", "claude:opus"}, "no_independent_route")
	})
	t.Run("colliding_route_with_allow_persists_byte_exact_reason", func(t *testing.T) {
		assertClaimRouteOverridePersistsReason(t, approval, opusAuthors)
	})
	t.Run("stock_single_route_degrade_claim_succeeds", func(t *testing.T) {
		assertClaimStockSingleRouteDegrades(t, approval)
	})
	t.Run("invalid_reasons_rejected_before_claim", func(t *testing.T) {
		for _, bad := range []string{"", strings.Repeat("a", 501), "\xff\xfe", "ok\x00more"} {
			assertClaimRouteRejectedBeforeClaim(t, `{}`, approval, opusAuthors, []string{"E07-F46", "--route", "claude:opus", "--allow-same-model", bad}, "")
		}
	})
}

func assertClaimRouteRejectedBeforeClaim(t *testing.T, cfgJSON string, act *config.OrchestratorAction, authors []routing.Author, args []string, wantSubstr string) {
	t.Helper()
	claimRepo, stepRepo := setupClaimRouteTest(t, cfgJSON, "approval", act)
	stepRepo.authors = authors
	cmd := buildClaimRouteCmdForTest()
	cmd.SetArgs(args)
	err := cmd.Execute()
	require.Error(t, err)
	if wantSubstr != "" {
		assert.Contains(t, err.Error(), wantSubstr)
	}
	assert.Zero(t, claimRepo.claimCalls)
	assert.Empty(t, stepRepo.rows)
}

func assertClaimRouteOverridePersistsReason(t *testing.T, approval *config.OrchestratorAction, opusAuthors []routing.Author) {
	t.Helper()
	cfg := `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`
	claimRepo, stepRepo := setupClaimRouteTest(t, cfg, "approval", approval)
	stepRepo.authors = opusAuthors
	reason := "  owner ok\n日本語  "
	cmd := buildClaimRouteCmdForTest()
	cmd.SetArgs([]string{"E07-F46", "--route", "claude:opus", "--allow-same-model", reason})
	require.NoError(t, cmd.Execute())
	assert.Equal(t, 1, claimRepo.claimCalls)
	require.Len(t, stepRepo.rows, 1)
	assert.Equal(t, models.StepRunIndependenceOverridden, stepRepo.rows[0].Independence)
	assert.Equal(t, reason, stepRepo.rows[0].OverrideReason)
	assert.Equal(t, "flag", stepRepo.rows[0].RouteSource)
}

func assertClaimStockSingleRouteDegrades(t *testing.T, approval *config.OrchestratorAction) {
	t.Helper()
	claimRepo, stepRepo := setupClaimRouteTest(t, `{}`, "approval", approval)
	stepRepo.authors = []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "sonnet"}}
	cmd := buildClaimRouteCmdForTest()
	cmd.SetArgs([]string{"E07-F46", "--route", "claude:sonnet"})
	require.NoError(t, cmd.Execute())
	assert.Equal(t, 1, claimRepo.claimCalls)
	require.Len(t, stepRepo.rows, 1)
	assert.Equal(t, models.StepRunIndependenceUnverifiedSingleRoute, stepRepo.rows[0].Independence)
}
