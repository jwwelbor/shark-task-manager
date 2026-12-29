package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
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

type tracingRouteDispatcher struct {
	name         string
	preflightErr error
	trace        *[]string
	dispatches   int
	lastInput    runner.DispatchInput
	dispatchFn   func(context.Context, runner.DispatchInput) (*runner.DispatchResult, error)
}

func (d *tracingRouteDispatcher) Name() string { return d.name }

func (d *tracingRouteDispatcher) BuildCommand(_ runner.DispatchInput) (string, error) {
	return d.name, nil
}

func (d *tracingRouteDispatcher) Preflight(_ runner.DispatchInput) error {
	if d.trace != nil {
		outcome := "ok"
		if d.preflightErr != nil {
			outcome = "err"
		}
		*d.trace = append(*d.trace, "preflight:"+d.name+":"+outcome)
	}
	return d.preflightErr
}

func (d *tracingRouteDispatcher) Dispatch(ctx context.Context, in runner.DispatchInput) (*runner.DispatchResult, error) {
	d.dispatches++
	d.lastInput = in
	if d.dispatchFn != nil {
		return d.dispatchFn(ctx, in)
	}
	return &runner.DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
}

type tracingRunClaimService struct {
	*mockRunClaimService
	trace *[]string
}

func (s *tracingRunClaimService) Claim(ctx context.Context, in services.ClaimInput) (*models.EntityClaim, error) {
	if s.trace != nil {
		*s.trace = append(*s.trace, "claim")
	}
	return s.mockRunClaimService.Claim(ctx, in)
}

func assertTC04bPartialAvailabilityClaims(t *testing.T, cfg *config.Config, transitioner runner.EntityTransitioner, actionSvc config.ActionService) {
	t.Helper()
	var trace []string
	claimMock := &tracingRunClaimService{mockRunClaimService: &mockRunClaimService{}, trace: &trace}
	origClaim := runClaimSvcOverride
	runClaimSvcOverride = claimMock
	t.Cleanup(func() { runClaimSvcOverride = origClaim })

	codex := &tracingRouteDispatcher{name: "codex", preflightErr: errors.New("codex missing"), trace: &trace}
	agy := &tracingRouteDispatcher{name: "agy", trace: &trace}
	dispatchers := allAvailableDispatchers()
	dispatchers["codex"], dispatchers["openai"], dispatchers["agy"] = codex, codex, agy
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
	assert.Equal(t, []string{"preflight:codex:err", "preflight:agy:ok", "claim"}, trace)

	assertTC04bDispatchesOnlySurvivingAgy(t, router, dispatchers, codex, agy)
}

func assertTC04bDispatchesOnlySurvivingAgy(
	t *testing.T,
	router *services.RouteService,
	dispatchers map[string]runner.AgentDispatcher,
	codex, agy *tracingRouteDispatcher,
) {
	t.Helper()
	specAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
	actSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) {
			return specAction, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, _ string, _ map[string]string) (*action.PopulatedAction, error) {
			return &action.PopulatedAction{
				Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep", Instruction: "spec prompt",
			}, nil
		},
	}
	ctrl, err := runner.NewRunController(runner.RunControllerDeps{
		Transitioner: fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "specification"}},
		Placeholders: fixedNextPlaceholders{vars: map[string]string{}},
		ActionSvc:    actSvc,
		WorkflowSvc:  workflow.NewService(""),
		Dispatchers:  dispatchers,
		Router:       router,
	})
	require.NoError(t, err)
	_, err = ctrl.Run(context.Background(), "E07-F46", runner.RunOptions{EntityType: "feature", MaxDispatches: 1})
	require.NoError(t, err)
	assert.Zero(t, codex.dispatches, "unavailable codex must receive no dispatch")
	assert.Equal(t, 1, agy.dispatches, "surviving agy candidate must be dispatched")
	assert.Equal(t, "fixture-neon", agy.lastInput.Model)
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

// TestTC21b_RunRouteServicePropagatesConfigLoadErrors verifies F1 (config-load):
// buildRunRouteService fails loudly on invalid JSON or unreadable config files
// before any claim or dispatch, instead of substituting defaults.
func TestTC21b_RunRouteServicePropagatesConfigLoadErrors(t *testing.T) {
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
		t.Run(tc.name, func(t *testing.T) {
			origCfg := cli.GlobalConfig.ConfigFile
			cli.GlobalConfig.ConfigFile = tc.path
			t.Cleanup(func() { cli.GlobalConfig.ConfigFile = origCfg })

			router, err := buildRunRouteService(context.Background(), allAvailableDispatchers())
			require.Error(t, err)
			assert.Nil(t, router)
			assert.Contains(t, err.Error(), "load config")
		})
	}

	t.Run("missing_file_preserves_shipped_defaults", func(t *testing.T) {
		origCfg, origRepo := cli.GlobalConfig.ConfigFile, routeStepRunRepo
		cli.GlobalConfig.ConfigFile = filepath.Join(t.TempDir(), "missing.json")
		routeStepRunRepo = func(context.Context) (services.StepRunRepository, error) { return &fakeStepRunRepo{}, nil }
		t.Cleanup(func() { cli.GlobalConfig.ConfigFile, routeStepRunRepo = origCfg, origRepo })

		router, err := buildRunRouteService(context.Background(), allAvailableDispatchers())
		require.NoError(t, err)
		dec, err := router.Resolve(context.Background(), services.RouteRequest{
			EntityType: "feature", EntityKey: "E07-F46", Step: "specification",
			Action: &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"},
		})
		require.NoError(t, err)
		assert.Equal(t, "claude:opus", dec.Chosen.String())
	})
}

// TestTC24b_RouteFallbackProgressWritesOnlyToStderr verifies TC-24b (X-08, E1):
// real runInvocation.observeProgress writes action and route_fallback lines
// strictly to os.Stderr while os.Stdout remains pure single-JSON RunResult.
func TestTC24b_RouteFallbackProgressWritesOnlyToStderr(t *testing.T) {
	t.Run("observe_progress_writes_only_to_stderr", func(t *testing.T) {
		inv := &runInvocation{}
		stdout, stderr, runErr, capErr := captureCommandStreams(testcapture.NewDrainingPipe, func() error {
			inv.observeProgress(runner.RunProgress{
				EntityKey: "E07-F46", Status: "specification", Phase: "action",
				Route: "claude:opus", ModelClass: "deep", RouteSource: "workflow_step",
			})
			inv.observeProgress(runner.RunProgress{
				EntityKey: "E07-F46", Status: "specification", Phase: "route_fallback",
				Route: "claude:opus", NextRoute: "codex:fixture-sol", FailureClass: "quota_exhausted", Attempt: 1,
			})
			return nil
		})
		require.NoError(t, capErr)
		require.NoError(t, runErr)
		assert.Empty(t, stdout, "observeProgress must write 0 bytes to stdout")
		assert.Contains(t, stderr, "route: claude:opus")
		assert.Contains(t, stderr, "route fallback: claude:opus -> codex:fixture-sol")
		assert.Contains(t, stderr, "quota_exhausted")
	})

	t.Run("controller_fallback_and_json_result_preserve_stdout_purity", func(t *testing.T) {
		assertTC24bControllerFallbackStdoutPurity(t)
	})
}

func assertTC24bControllerFallbackStdoutPurity(t *testing.T) {
	t.Helper()
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

	ctrl := newTC24bFallbackController(t)
	inv := &runInvocation{}
	stdout, stderr, runErr, capErr := captureCommandStreams(testcapture.NewDrainingPipe, func() error {
		res, err := ctrl.Run(context.Background(), "E07-F46", runner.RunOptions{
			EntityType:    "feature",
			MaxDispatches: 1,
			Observability: config.ObservabilityConfig{Enabled: true},
			Progress:      inv.observeProgress,
		})
		if err != nil {
			return err
		}
		return outputRunResult(res)
	})
	require.NoError(t, capErr)
	require.NoError(t, runErr)
	assert.Contains(t, stderr, "route: claude:opus")
	assert.Contains(t, stderr, "route fallback: claude:opus -> codex:fixture-sol")
	assertSingleRunResultJSON(t, stdout, "E07-F46")
}

func newTC24bFallbackController(t *testing.T) *runner.RunController {
	t.Helper()
	cfg := loadTestRoutingConfig(t, `{"routing":{"classes":{"deep":["claude:opus","codex:fixture-sol"]}}}`)
	quotaJSON := `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":0}}`
	claude := &tracingRouteDispatcher{
		name: "claude",
		dispatchFn: func(_ context.Context, _ runner.DispatchInput) (*runner.DispatchResult, error) {
			return &runner.DispatchResult{ExitCode: 1, Stdout: quotaJSON}, &runner.AgentFailedError{ExitCode: 1, Stdout: quotaJSON}
		},
	}
	codex := &tracingRouteDispatcher{name: "codex"}
	dispatchers := allAvailableDispatchers()
	dispatchers[""], dispatchers["anthropic"], dispatchers["claude"] = claude, claude, claude
	dispatchers["codex"], dispatchers["openai"] = codex, codex

	specAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
	actSvc := &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) { return specAction, nil },
		GetStatusActionPopulatedFunc: func(_ context.Context, _ string, _ map[string]string) (*action.PopulatedAction, error) {
			return &action.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep", Instruction: "spec"}, nil
		},
	}
	ctrl, err := runner.NewRunController(runner.RunControllerDeps{
		Transitioner: fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "specification"}},
		Placeholders: fixedNextPlaceholders{vars: map[string]string{}},
		ActionSvc:    actSvc,
		WorkflowSvc:  workflow.NewService(""),
		Dispatchers:  dispatchers,
		Router:       services.NewRouteService(cfg, nil, dispatcherUsabilityFunc(dispatchers)),
	})
	require.NoError(t, err)
	return ctrl
}

func assertSingleRunResultJSON(t *testing.T, stdout, wantKey string) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var parsed runner.RunResult
	require.NoError(t, dec.Decode(&parsed), "stdout must be valid RunResult JSON: %q", stdout)
	assert.Equal(t, wantKey, parsed.EntityKey)
	var extra json.RawMessage
	assert.Equal(t, io.EOF, dec.Decode(&extra), "stdout must contain only one RunResult JSON object")
}
