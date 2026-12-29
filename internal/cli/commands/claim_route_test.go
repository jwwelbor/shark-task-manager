package commands

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeStepRunRepo struct {
	mu   sync.Mutex
	rows []*models.StepRun
}

func (r *fakeStepRunRepo) Insert(_ context.Context, run *models.StepRun) (int64, error) {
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

func (r *fakeStepRunRepo) FinishBySession(_ context.Context, sessionID, outcome string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target := models.StepRunResultSucceeded
	if outcome == "route_unavailable" {
		target = models.StepRunResultPreworkFailed
	}
	var updated int64
	for _, row := range r.rows {
		if row.SessionID == sessionID && row.RecordedBy == models.StepRunRecordedByClaim && row.Result == models.StepRunResultRunning {
			row.Result = target
			now := time.Now().UTC()
			row.EndedAt = &now
			updated++
		}
	}
	return updated, nil
}

func (r *fakeStepRunRepo) ListAuthorsForHierarchy(context.Context, models.EntityType, string, []string) ([]routing.Author, error) {
	return nil, nil
}

var _ services.StepRunRepository = (*fakeStepRunRepo)(nil)

func buildClaimRouteCmdForTest() *cobra.Command {
	cmd := buildClaimCmdForTest()
	cmd.Flags().String("route", "", "")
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

// TestClaimCmd_RegistersRouteFlag ensures production claimCmd exposes --route.
func TestClaimCmd_RegistersRouteFlag(t *testing.T) {
	assert.NotNil(t, claimCmd.Flags().Lookup("route"), "claimCmd must register --route")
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
