package commands

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func buildRunFlagTestCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "run"}
	cmd.Flags().String("harness", "", "")
	cmd.Flags().String("harness-version", "", "")
	cmd.Flags().String("harness-model", "", "")
	cmd.Flags().String("route", "", "")
	cmd.Flags().String("allow-same-model", "", "")
	return cmd
}

func setupRunIndependenceInvocation(
	t *testing.T,
	status string,
	act *config.OrchestratorAction,
	cfgJSON string,
	authors []routing.Author,
) (*runInvocation, *mockRunClaimService, *authorStubStepRunRepo) {
	t.Helper()
	claimMock := &mockRunClaimService{}
	origClaim := runClaimSvcOverride
	runClaimSvcOverride = claimMock
	origRework := reworkStops
	reworkStops = stubReworkStop{}
	origDryRun := runDryRun
	runDryRun = false
	t.Cleanup(func() {
		runClaimSvcOverride = origClaim
		reworkStops = origRework
		runDryRun = origDryRun
	})

	cfg := loadTestRoutingConfig(t, cfgJSON)
	stepRepo := &authorStubStepRunRepo{authors: authors}
	dispatchers := allAvailableDispatchers()
	router := services.NewRouteService(cfg, stepRepo, dispatcherUsabilityFunc(dispatchers))
	actionSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) {
			cp := *act
			return &cp, nil
		},
	}

	inv := &runInvocation{
		entityType: "feature",
		key:        "E07-F46",
		wiring: runWiring{
			transitioner:  fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: status}},
			actionSvc:     actionSvc,
			actionSvcRoot: actionSvc,
			dispatchers:   dispatchers,
			router:        router,
		},
	}
	return inv, claimMock, stepRepo
}

type stubReworkStop struct{}

func (stubReworkStop) Evaluate(context.Context, models.EntityType, string) (runner.ReworkStop, error) {
	return runner.ReworkStop{}, nil
}

// TestRunCmd_RegistersAllowSameModelFlag ensures production runCmd exposes --allow-same-model.
func TestRunCmd_RegistersAllowSameModelFlag(t *testing.T) {
	assert.NotNil(t, runCmd.Flags().Lookup("allow-same-model"), "runCmd must register --allow-same-model")
}

// TestTC10_RunStrictIndependencePreClaimPauseAndOverride verifies TC-10 (AC-10, AC-T2, IS-2):
// strict all-collide pauses pre-claim with Outcome=paused, Error naming author
// families & dropped routes, 0 claims, and 0 step_runs rows; with --route +
// --allow-same-model it acquires claim and forwards override into RunOptions.
func TestTC10_RunStrictIndependencePreClaimPauseAndOverride(t *testing.T) {
	approval := &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "product-manager", Class: "balanced", IndependentOf: []string{"task.development"},
	}
	authors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "opus", ReportedModel: "claude-opus-4-5-20250929"}}
	cfgJSON := `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`

	t.Run("strict_collision_pauses_pre_claim_zero_claims_zero_step_runs", func(t *testing.T) {
		origJSON := cli.GlobalConfig.JSON
		cli.GlobalConfig.JSON = true
		t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

		inv, claimMock, stepRepo := setupRunIndependenceInvocation(t, "approval", approval, cfgJSON, authors)
		var paused bool
		var err error
		stdout := capturingOutput(func() {
			paused, err = inv.preflightAndClaim(context.Background())
		})
		require.NoError(t, err)
		require.True(t, paused)
		assert.Empty(t, claimMock.claims, "strict pause must acquire 0 claims")
		assert.Empty(t, stepRepo.rows, "strict pause must insert 0 step_runs rows")

		var got runner.RunResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &got))
		assert.Equal(t, "paused", got.Outcome)
		assert.Equal(t, "approval", got.FinalStatus)
		assert.Contains(t, got.Error, "no_independent_route")
		assert.Contains(t, got.Error, "claude-opus")
		assert.Contains(t, got.Error, "claude:opus")
		assert.Contains(t, got.Error, "agy:claude-opus-5-5")
	})

	t.Run("override_with_allow_same_model_claims_and_forwards_run_options", func(t *testing.T) {
		inv, claimMock, _ := setupRunIndependenceInvocation(t, "approval", approval, cfgJSON, authors)
		inv.routeOverride = "claude:opus"
		inv.allowSameModel = "owner ok"
		inv.allowSameModelSet = true

		paused, err := inv.preflightAndClaim(context.Background())
		require.NoError(t, err)
		assert.False(t, paused)
		require.Len(t, claimMock.claims, 1)
		t.Cleanup(func() { _ = inv.lease.Release("completed") })

		opts, _ := inv.runOptions(context.Background(), "/tmp/root", "")
		assert.Equal(t, "claude:opus", opts.RouteOverride)
		assert.Equal(t, "owner ok", opts.AllowSameModel)
		assert.True(t, opts.AllowSameModelSet)
	})
}

// TestTC18_RunAllowSameModelFlagValidation verifies TC-18 (AC-18, AC-T2, REQ-F-026):
// --allow-same-model without --route fails in shortCircuit before claim/dispatch;
// invalid reasons (0B, 501B, invalid UTF-8, embedded NUL) are rejected and valid
// 1..500B reasons are preserved byte-exact.
func TestTC18_RunAllowSameModelFlagValidation(t *testing.T) {
	t.Run("without_route_returns_usage_error", func(t *testing.T) {
		cmd := buildRunFlagTestCmd()
		require.NoError(t, cmd.Flags().Set("allow-same-model", "owner ok"))
		inv := &runInvocation{args: []string{"E07-F46"}}
		handled, err := inv.shortCircuit(cmd)
		assert.True(t, handled)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--route")
	})

	exact500 := "  \"owner ok\"\n日本語  " + strings.Repeat("b", 500-len("  \"owner ok\"\n日本語  "))
	require.Equal(t, 500, len(exact500))
	cases := []struct {
		name    string
		reason  string
		wantErr bool
	}{
		{"empty_0B_rejected", "", true},
		{"single_1B_accepted", "x", false},
		{"exact_500B_byte_exact", exact500, false},
		{"over_501B_rejected", exact500 + "c", true},
		{"invalid_utf8_rejected", "\xff\xfe", true},
		{"embedded_nul_rejected", "ok\x00more", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := buildRunFlagTestCmd()
			require.NoError(t, cmd.Flags().Set("route", "claude:opus"))
			require.NoError(t, cmd.Flags().Set("allow-same-model", tc.reason))
			inv := &runInvocation{args: []string{"E07-F46"}}
			handled, err := inv.shortCircuit(cmd)
			if tc.wantErr {
				assert.True(t, handled)
				require.Error(t, err)
				return
			}
			assert.False(t, handled)
			require.NoError(t, err)
			assert.Equal(t, tc.reason, inv.allowSameModel, "reason must not be trimmed")
			assert.True(t, inv.allowSameModelSet)
		})
	}
}

// TestTC22_RunStockDegradeVsStrictPause verifies TC-22 (AC-22, R-2026-12-28-03 D2):
// stock single-route feature.approval proceeds to claim; 2-route same-family,
// project single-route, and colliding --route all pause pre-claim with 0 claims.
func TestTC22_RunStockDegradeVsStrictPause(t *testing.T) {
	approval := &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "product-manager", Class: "balanced", IndependentOf: []string{"task.development"},
	}
	sonnetAuthors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "sonnet"}}

	t.Run("stock_single_route_proceeds_to_claim", func(t *testing.T) {
		inv, claimMock, _ := setupRunIndependenceInvocation(t, "approval", approval, `{}`, sonnetAuthors)
		paused, err := inv.preflightAndClaim(context.Background())
		require.NoError(t, err)
		assert.False(t, paused)
		require.Len(t, claimMock.claims, 1)
		t.Cleanup(func() { _ = inv.lease.Release("completed") })
	})

	strictCases := []struct {
		name     string
		cfgJSON  string
		override string
	}{
		{"two_route_same_family", `{"routing":{"classes":{"balanced":["claude:sonnet","claude:sonnet-alt"]}}}`, ""},
		{"project_single_route_step", `{"routing":{"steps":{"feature.approval":"claude:sonnet"}}}`, ""},
		{"flag_route_collision", `{}`, "claude:sonnet"},
	}
	for _, tc := range strictCases {
		t.Run(tc.name+"_pauses_pre_claim", func(t *testing.T) {
			origJSON := cli.GlobalConfig.JSON
			cli.GlobalConfig.JSON = true
			t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

			inv, claimMock, stepRepo := setupRunIndependenceInvocation(t, "approval", approval, tc.cfgJSON, sonnetAuthors)
			inv.routeOverride = tc.override
			var paused bool
			var err error
			out := capturingOutput(func() { paused, err = inv.preflightAndClaim(context.Background()) })
			require.NoError(t, err)
			assert.True(t, paused)
			assert.Empty(t, claimMock.claims)
			assert.Empty(t, stepRepo.rows)
			var res runner.RunResult
			require.NoError(t, json.Unmarshal([]byte(out), &res))
			assert.Equal(t, "paused", res.Outcome)
			assert.Contains(t, res.Error, "no_independent_route")
		})
	}
}
