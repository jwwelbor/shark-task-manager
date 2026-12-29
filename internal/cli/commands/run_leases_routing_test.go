package commands

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDefaultDispatchers_RegistersAllThreeLaunchers verifies REQ-F-013 wiring:
// defaultDispatchers registers claude, codex, and agy alongside legacy keys.
func TestDefaultDispatchers_RegistersAllThreeLaunchers(t *testing.T) {
	d := defaultDispatchers()
	for _, key := range []string{"", "anthropic", "claude", "codex", "openai", "agy"} {
		require.NotNil(t, d[key], "defaultDispatchers() must register key %q", key)
	}
	assert.Equal(t, "agy", d["agy"].Name())
	assert.Equal(t, "claude", d["claude"].Name())
	assert.Equal(t, "codex", d["codex"].Name())
}

// TestRunCmd_RegistersRouteFlag ensures production runCmd exposes --route.
func TestRunCmd_RegistersRouteFlag(t *testing.T) {
	assert.NotNil(t, runCmd.Flags().Lookup("route"), "runCmd must register --route")
}

// TestTC04b_RunPreClaimPreflightAndRedaction verifies TC-04b and IS-2:
// partial CLI availability falls through to candidate 2 before claim,
// zero availability fails BEFORE calling ClaimService.Claim naming every
// candidate, and credential strings are redacted via routeDiagnosticText.
func TestTC04b_RunPreClaimPreflightAndRedaction(t *testing.T) {
	cfg := loadTestRoutingConfig(t, `{"routing":{"classes":{"deep":["codex:fixture-sol","agy:fixture-neon"]}}}`)
	specAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
	transitioner := fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "specification"}}
	actionSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) {
			return specAction, nil
		},
	}

	t.Run("partial_availability_falls_through_and_claims", func(t *testing.T) {
		assertTC04bPartialAvailabilityClaims(t, cfg, transitioner, actionSvc)
	})
	t.Run("zero_availability_fails_before_claim_naming_all_candidates_and_redacting_secrets", func(t *testing.T) {
		assertTC04bZeroAvailabilityRedactsBeforeClaim(t, cfg, transitioner, actionSvc)
	})
}

func assertTC04bPartialAvailabilityClaims(t *testing.T, cfg *config.Config, transitioner runner.EntityTransitioner, actionSvc config.ActionService) {
	t.Helper()
	claimMock := &mockRunClaimService{}
	origClaim := runClaimSvcOverride
	runClaimSvcOverride = claimMock
	t.Cleanup(func() { runClaimSvcOverride = origClaim })

	dispatchers := allAvailableDispatchers()
	dispatchers["codex"] = &stubPreflightDispatcher{name: "codex", preflightErr: errors.New("codex missing")}
	dispatchers["openai"] = dispatchers["codex"]
	router := services.NewRouteService(cfg, nil, dispatcherUsabilityFunc(dispatchers))

	lease, block, status, err := acquireRunLeaseForRunnableActionWithRouter(
		context.Background(), transitioner, actionSvc, nil,
		"feature", "E07-F46", false, services.HarnessIdentity{},
		router, "", dispatchers,
	)
	require.NoError(t, err)
	require.Nil(t, block)
	require.NotNil(t, lease)
	t.Cleanup(func() { _ = lease.Release("completed") })
	assert.Equal(t, "specification", status)
	assert.Equal(t, 1, len(claimMock.claims))
}

func assertTC04bZeroAvailabilityRedactsBeforeClaim(t *testing.T, cfg *config.Config, transitioner runner.EntityTransitioner, actionSvc config.ActionService) {
	t.Helper()
	claimMock := &mockRunClaimService{}
	origClaim := runClaimSvcOverride
	runClaimSvcOverride = claimMock
	t.Cleanup(func() { runClaimSvcOverride = origClaim })

	dispatchers := allAvailableDispatchers()
	dispatchers["codex"] = &stubPreflightDispatcher{
		name:         "codex",
		preflightErr: errors.New("codex not found; Authorization: Bearer sk-secret-123"),
	}
	dispatchers["openai"] = dispatchers["codex"]
	dispatchers["agy"] = &stubPreflightDispatcher{
		name:         "agy",
		preflightErr: errors.New("agy not found; api_key=topsecret"),
	}
	router := services.NewRouteService(cfg, nil, dispatcherUsabilityFunc(dispatchers))

	lease, _, _, err := acquireRunLeaseForRunnableActionWithRouter(
		context.Background(), transitioner, actionSvc, nil,
		"feature", "E07-F46", false, services.HarnessIdentity{},
		router, "", dispatchers,
	)
	require.Error(t, err)
	assert.Nil(t, lease)
	assert.Empty(t, claimMock.claims, "shark run must not acquire a claim when no route is usable")
	assert.Contains(t, err.Error(), "codex:fixture-sol")
	assert.Contains(t, err.Error(), "agy:fixture-neon")
	assert.NotContains(t, err.Error(), "sk-secret-123")
	assert.NotContains(t, err.Error(), "topsecret")
}

// TestTC21b_RunPreClaimFailsOnMalformedRoutingConfig verifies TC-21b (REQ-F-007):
// malformed routing block fails before claiming with offending JSON path.
func TestTC21b_RunPreClaimFailsOnMalformedRoutingConfig(t *testing.T) {
	claimMock := &mockRunClaimService{}
	origClaim := runClaimSvcOverride
	runClaimSvcOverride = claimMock
	t.Cleanup(func() { runClaimSvcOverride = origClaim })

	badCfg := loadTestRoutingConfig(t, `{"routing":{"classes":{"deep":["claude:opus","badlauncher:x"]}}}`)
	specAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
	transitioner := fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "specification"}}
	actionSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) {
			return specAction, nil
		},
	}
	dispatchers := allAvailableDispatchers()
	router := services.NewRouteService(badCfg, nil, dispatcherUsabilityFunc(dispatchers))

	lease, _, _, err := acquireRunLeaseForRunnableActionWithRouter(
		context.Background(), transitioner, actionSvc, nil,
		"feature", "E07-F46", false, services.HarnessIdentity{},
		router, "", dispatchers,
	)
	require.Error(t, err)
	assert.Nil(t, lease)
	assert.Empty(t, claimMock.claims, "malformed routing config must fail before claiming")
	assert.Contains(t, err.Error(), "routing.classes.deep[1]")
}

// TestIS2_ControllerDepsSharesRouterWithCascadeChildren verifies IS-2 (spec §2.6):
// controllerDeps wires w.router into both top-level and cascade-child controllers,
// and runOptions forwards --route only on top-level RunOptions.
func TestIS2_ControllerDepsSharesRouterWithCascadeChildren(t *testing.T) {
	router := services.NewRouteService(nil, nil, nil)
	inv := &runInvocation{
		entityType:    "epic",
		key:           "E07",
		routeOverride: "agy:fixture-neon",
		wiring: runWiring{
			dispatchers: allAvailableDispatchers(),
			router:      router,
		},
	}
	topDeps := inv.controllerDeps("epic", fixedNextTransitioner{}, fixedNextPlaceholders{}, &action.MockActionService{})
	childDeps := inv.controllerDeps("task", fixedNextTransitioner{}, fixedNextPlaceholders{}, &action.MockActionService{})
	assert.Same(t, router, topDeps.Router)
	assert.Same(t, router, childDeps.Router)

	opts, _ := inv.runOptions(context.Background(), "/tmp/root", "")
	assert.Equal(t, "agy:fixture-neon", opts.RouteOverride)
}

// TestTC24b_RouteFallbackProgressWritesOnlyToStderr verifies TC-24b (X-08):
// route and route_fallback progress lines write only to the stderr writer
// and emit 0 bytes to stdout.
func TestTC24b_RouteFallbackProgressWritesOnlyToStderr(t *testing.T) {
	var stderrBuf bytes.Buffer
	stdout := capturingOutput(func() {
		writeRunRouteProgress(&stderrBuf, runner.RunProgress{
			EntityKey: "E07-F46", Status: "specification", Phase: "action",
			Route: "claude:opus", ModelClass: "deep", RouteSource: "workflow_step",
		})
		writeRunRouteProgress(&stderrBuf, runner.RunProgress{
			EntityKey: "E07-F46", Status: "specification", Phase: "route_fallback",
			Route: "claude:opus", NextRoute: "codex:fixture-sol", FailureClass: "quota_exhausted", Attempt: 1,
		})
	})
	assert.Empty(t, stdout, "route progress must write 0 bytes to stdout")
	assert.Contains(t, stderrBuf.String(), "claude:opus")
	assert.Contains(t, stderrBuf.String(), "codex:fixture-sol")
	assert.Contains(t, stderrBuf.String(), "quota_exhausted")
}
