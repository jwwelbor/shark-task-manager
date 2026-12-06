package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type routePreflightDispatcher struct {
	preflightModel string
	dispatchModel  string
	preflightErr   error
	dispatchErr    error
	events         *[]string
}

func (d *routePreflightDispatcher) Name() string { return "fixture-cli" }

func (d *routePreflightDispatcher) Preflight(model string) error {
	if d.events != nil {
		*d.events = append(*d.events, "preflight")
	}
	d.preflightModel = model
	return d.preflightErr
}

func (d *routePreflightDispatcher) BuildCommand(input runner.DispatchInput) (string, error) {
	return "fixture " + input.Model, nil
}

func (d *routePreflightDispatcher) Dispatch(_ context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
	if d.events != nil {
		*d.events = append(*d.events, "dispatch")
	}
	d.dispatchModel = input.Model
	return &runner.DispatchResult{}, d.dispatchErr
}

func TestRunRoutePreflightUsesSelectedDispatcherBeforeClaim(t *testing.T) {
	var events []string
	claims := &routePreflightClaimService{mockRunClaimService: &mockRunClaimService{}, events: &events}
	withRunClaimSvcOverride(t, claims)
	dispatcher := &routePreflightDispatcher{events: &events, dispatchErr: errors.New("stop after observing launch")}
	dispatchers := map[string]runner.AgentDispatcher{"alias": dispatcher}
	transitioner := fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "development"}}
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: "alias", Model: "model-x"}, nil
	}, GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "alias", Model: "model-x", Instruction: "dispatch"}, nil
	}}

	lease, block, _, err := acquireRunLeaseForRunnableAction(context.Background(), transitioner, actions, nil, "task", "E01-F01-001", false, services.HarnessIdentity{}, dispatchers)
	if err != nil {
		t.Fatalf("route preflight: %v", err)
	}
	if lease == nil || block != nil || len(claims.claims) != 1 {
		t.Fatalf("preflight lease=%#v block=%#v claims=%d; want lease/no block/one claim", lease, block, len(claims.claims))
	}
	defer func() { _ = lease.Release("test") }()
	if dispatcher.preflightModel != "model-x" {
		t.Fatalf("preflight model=%q, want model-x", dispatcher.preflightModel)
	}
	invocation := &runInvocation{wiring: runWiring{workflowSvc: workflow.NewService(""), dispatchers: dispatchers}}
	controller, err := runner.NewRunController(invocation.controllerDeps("task", transitioner, nil, actions))
	if err != nil {
		t.Fatalf("create controller from production wiring: %v", err)
	}
	_, err = controller.Run(context.Background(), "E01-F01-001", runner.RunOptions{EntityType: "task", ProjectRoot: t.TempDir(), RunID: "route-preflight-test", SessionID: lease.sessionID})
	if err != nil {
		t.Fatalf("controller run: %v", err)
	}
	if dispatcher.dispatchModel != dispatcher.preflightModel {
		t.Fatalf("preflight model=%q launch model=%q", dispatcher.preflightModel, dispatcher.dispatchModel)
	}
	if strings.Join(events, ",") != "preflight,claim,dispatch" {
		t.Fatalf("event order=%v, want preflight -> claim -> production controller dispatch", events)
	}
}

type routePreflightClaimService struct {
	*mockRunClaimService
	events *[]string
}

func (s *routePreflightClaimService) Claim(ctx context.Context, in services.ClaimInput) (*models.EntityClaim, error) {
	*s.events = append(*s.events, "claim")
	return s.mockRunClaimService.Claim(ctx, in)
}

type routePreflightBlockCase struct {
	name        string
	provider    string
	model       string
	dispatchers map[string]runner.AgentDispatcher
	want        string
	secret      string
}

func TestRunRoutePreflightBlocksUnknownAndUnavailableRoutesBeforeClaim(t *testing.T) {
	const apiKey = "sk-test-SUPERSECRET123456789"
	for _, tc := range []routePreflightBlockCase{
		{name: "unsupported provider credential", provider: "api_key=" + apiKey, dispatchers: map[string]runner.AgentDispatcher{}, want: "no dispatcher configured", secret: apiKey},
		{name: "long provider", provider: strings.Repeat("p", 6000), dispatchers: map[string]runner.AgentDispatcher{}, want: "no dispatcher configured"},
		{name: "missing executable", provider: "codex", dispatchers: map[string]runner.AgentDispatcher{"codex": &routePreflightDispatcher{preflightErr: errors.New("executable unavailable")}}, want: "executable unavailable"},
		{name: "preflight token error", provider: "codex", model: "model-y", dispatchers: map[string]runner.AgentDispatcher{"codex": &routePreflightDispatcher{preflightErr: errors.New("authorization: Bearer " + apiKey)}}, secret: apiKey},
	} {
		t.Run(tc.name, func(t *testing.T) { runPreflightBlockCase(t, tc) })
	}
}

func runPreflightBlockCase(t *testing.T, tc routePreflightBlockCase) {
	t.Helper()
	claims := &mockRunClaimService{}
	withRunClaimSvcOverride(t, claims)
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		model := tc.model
		if model == "" {
			model = "model-y"
		}
		return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: tc.provider, Model: model}, nil
	}}
	lease, block, _, err := acquireRunLeaseForRunnableAction(context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "development"}}, actions, nil, "task", "E01-F01-001", false, services.HarnessIdentity{}, tc.dispatchers)
	if err == nil || !strings.Contains(err.Error(), tc.want) {
		t.Fatalf("preflight error=%v, want %q", err, tc.want)
	}
	if len(err.Error()) > 4096 {
		t.Fatalf("preflight diagnostic is too large: %d bytes", len(err.Error()))
	}
	if tc.secret != "" && strings.Contains(err.Error(), tc.secret) {
		t.Fatalf("preflight diagnostic leaked credential %q: %v", tc.secret, err)
	}
	if lease != nil || block != nil || len(claims.claims) != 0 {
		t.Fatalf("failed route acquired lease=%#v block=%#v claims=%d", lease, block, len(claims.claims))
	}
}

func TestRouteDiagnosticKeepsOrdinaryNamesAndRedactsCredentialForms(t *testing.T) {
	const key = "sk-test-SUPERSECRET123456789"
	dispatcher := &routePreflightDispatcher{preflightErr: errors.New("selector token=" + key + " rejected")}
	err := preflightRunnableActionRoute(&config.OrchestratorAction{Provider: "codex", Model: "claude-sonnet-4"}, map[string]runner.AgentDispatcher{"codex": dispatcher})
	if err == nil {
		t.Fatal("credential-bearing preflight error unexpectedly passed")
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("credential leaked in diagnostic: %v", err)
	}
	for _, visible := range []string{"codex", "claude-sonnet-4", "<redacted>"} {
		if !strings.Contains(err.Error(), visible) {
			t.Fatalf("diagnostic %q lost expected safe value %q", err, visible)
		}
	}
}

func TestRouteDiagnosticRedactsOpaqueAuthorizationValues(t *testing.T) {
	for _, tc := range []struct {
		name, input, secret string
	}{
		{name: "bearer header", input: "authorization: Bearer opaque-secret-value", secret: "opaque-secret-value"},
		{name: "mixed case and spaces", input: "Authorization  :   bEaReR opaque-mixed-secret", secret: "opaque-mixed-secret"},
		{name: "equals and separator", input: "authorization=Bearer opaque-equals-secret, next=value", secret: "opaque-equals-secret"},
		{name: "basic header", input: "authorization: Basic opaque-basic-secret", secret: "opaque-basic-secret"},
		{name: "negotiate header", input: "Authorization: Negotiate opaque-negotiate-secret", secret: "opaque-negotiate-secret"},
		{name: "custom scheme with route-like tail", input: "Authorization: Custom.Auth opaque-custom-secret, response=opaque-response, provider=secret-provider", secret: "opaque-custom-secret"},
		{name: "digest parameters", input: `Authorization: Digest username="alice", realm="example", nonce="opaque-nonce", response="opaque-proof"`, secret: "opaque-proof"},
		{name: "signature parameter", input: "Authorization: AWS4-HMAC-SHA256 Credential=id, Signature=opaque-signature", secret: "opaque-signature"},
		{name: "folded continuation", input: "Authorization: Digest username=alice\r\n response=opaque-folded-proof", secret: "opaque-folded-proof"},
		{name: "single value without scheme", input: "Authorization: opaque-single-secret; provider=codex", secret: "opaque-single-secret"},
		{name: "scheme without credential", input: "Authorization: unavailable, provider=codex", secret: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := routeDiagnosticText(tc.input)
			if strings.Contains(got, tc.secret) {
				t.Fatalf("diagnostic leaked opaque authorization value: %q", got)
			}
			if !strings.Contains(strings.ToLower(got), "authorization=<redacted>") {
				t.Fatalf("authorization label was not retained as redacted: %q", got)
			}
		})
	}
}

func TestRouteDiagnosticDropsAuthorizationRemainder(t *testing.T) {
	got := routeDiagnosticText("Authorization: Custom.Auth opaque-custom-secret, provider=codex model=claude-sonnet-4")
	require.NotContains(t, got, "provider=codex", "untrusted provider tail must be removed")
	require.NotContains(t, got, "claude-sonnet-4", "untrusted model tail must be removed")
	got = routeDiagnosticText("provider=codex model=claude-sonnet-4\nAuthorization: Digest response=opaque-proof\r\n folded=opaque-proof")
	require.Equal(t, "provider=codex model=claude-sonnet-4\nAuthorization=<redacted>", got)
}

func TestPreflightDiagnosticPreservesTrustedRouteFields(t *testing.T) {
	dispatcher := &routePreflightDispatcher{preflightErr: errors.New("Authorization: Digest response=opaque-proof\r\n requested_provider=attacker model=secret")}
	err := preflightRunnableActionRoute(&config.OrchestratorAction{Provider: "codex", Model: "claude-sonnet-4"}, map[string]runner.AgentDispatcher{"codex": dispatcher})
	require.Error(t, err)
	for _, safe := range []string{"requested_provider=\"codex\"", "requested_model=\"claude-sonnet-4\"", "effective_dispatcher=\"fixture-cli\""} {
		require.Contains(t, err.Error(), safe)
	}
	require.NotContains(t, err.Error(), "opaque-proof")
	require.NotContains(t, err.Error(), "attacker")
	require.NotContains(t, err.Error(), "model=secret")
}

func TestRouteDiagnosticKeepsOrdinaryDetails(t *testing.T) {
	const input = "provider=codex model=claude-sonnet-4 dispatcher=codex-cli"
	require.Equal(t, input, routeDiagnosticText(input))
}

func TestDefaultDispatchersUseSharedProviderAliases(t *testing.T) {
	dispatchers := defaultDispatchers()
	if dispatchers[""] == nil || dispatchers[""] != dispatchers["anthropic"] {
		t.Fatal("empty and anthropic providers must resolve to the same default dispatcher")
	}
	if dispatchers["openai"] == nil || dispatchers["openai"] != dispatchers["codex"] {
		t.Fatal("openai and codex providers must resolve to the same Codex dispatcher")
	}
}

func TestRunRoutePreflightSkipsNonWorkerControlActions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		action    string
		wantClaim bool
	}{
		{name: "pause", action: config.ActionPause},
		{name: "wait_for_triage", action: config.ActionWaitForTriage},
		{name: "archive", action: config.ActionArchive},
		{name: "advance_status", action: config.ActionAdvanceStatus, wantClaim: true},
		{name: "cascade", action: config.ActionCascade, wantClaim: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := &mockRunClaimService{}
			withRunClaimSvcOverride(t, claims)
			actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
				return &config.OrchestratorAction{Action: tc.action}, nil
			}}
			lease, block, _, err := acquireRunLeaseForRunnableAction(
				context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "waiting"}},
				actions, nil, "task", "E01-F01-001", false, services.HarnessIdentity{}, map[string]runner.AgentDispatcher{},
			)
			if err != nil {
				t.Fatalf("control-flow action unexpectedly required provider preflight: %v", err)
			}
			if block != nil || (lease != nil) != tc.wantClaim || len(claims.claims) != boolInt(tc.wantClaim) {
				t.Fatalf("lease=%#v block=%#v claims=%d, want claim=%v", lease, block, len(claims.claims), tc.wantClaim)
			}
			if lease != nil {
				defer func() { _ = lease.Release("test") }()
			}
		})
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestRunRoutePreflightSkipsProviderInDryRun(t *testing.T) {
	var events []string
	claims := &routePreflightClaimService{mockRunClaimService: &mockRunClaimService{}, events: &events}
	withRunClaimSvcOverride(t, claims)
	dispatcher := &routePreflightDispatcher{events: &events, preflightErr: errors.New("provider unavailable")}
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: "alias", Model: "model-x"}, nil
	}}
	lease, block, _, err := acquireRunLeaseForRunnableAction(
		context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "development"}},
		actions, nil, "task", "E01-F01-001", true, services.HarnessIdentity{}, map[string]runner.AgentDispatcher{"alias": dispatcher},
	)
	if err != nil || lease != nil || block != nil || len(claims.claims) != 0 || len(events) != 0 {
		t.Fatalf("dry-run performed route preflight or claim: lease=%#v block=%#v claims=%d events=%v err=%v", lease, block, len(claims.claims), events, err)
	}
}

func TestCheckOrResumePreflightsWithoutAcquiringNewLease(t *testing.T) {
	var events []string
	claims := &routePreflightClaimService{mockRunClaimService: &mockRunClaimService{}, events: &events}
	withRunClaimSvcOverride(t, claims)
	dispatcher := &routePreflightDispatcher{events: &events, preflightErr: errors.New("provider unavailable")}
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		return &config.OrchestratorAction{Action: config.ActionCheckOrResume, Provider: "alias", Model: "model-x"}, nil
	}}
	lease, block, _, err := acquireRunLeaseForRunnableAction(
		context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "code_review"}},
		actions, nil, "task", "T-E01-F01-001", false, services.HarnessIdentity{}, map[string]runner.AgentDispatcher{"alias": dispatcher},
	)
	if err == nil || lease != nil || block != nil || len(claims.claims) != 0 {
		t.Fatalf("check_or_resume must preflight without taking a new lease: lease=%#v block=%#v claims=%d err=%v", lease, block, len(claims.claims), err)
	}
	if strings.Join(events, ",") != "preflight" || dispatcher.preflightModel != "model-x" {
		t.Fatalf("check_or_resume preflight events=%v model=%q", events, dispatcher.preflightModel)
	}
}

func TestCascadeChildPreflightsItsActualWorkerRoute(t *testing.T) {
	var events []string
	claims := &routePreflightClaimService{mockRunClaimService: &mockRunClaimService{}, events: &events}
	withRunClaimSvcOverride(t, claims)
	dispatcher := &routePreflightDispatcher{events: &events}
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: "alias", Model: "model-x"}, nil
	}}
	lease, block, _, err := acquireCascadeChildLease(
		context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "development"}},
		actions, nil, "task", "E01-F01-001", runner.RunOptions{}, map[string]runner.AgentDispatcher{"alias": dispatcher},
	)
	if err != nil || lease == nil || block != nil || len(claims.claims) != 1 {
		t.Fatalf("cascade child worker route was not leased: lease=%#v block=%#v claims=%d err=%v", lease, block, len(claims.claims), err)
	}
	defer func() { _ = lease.Release("test") }()
	if dispatcher.preflightModel != "model-x" || strings.Join(events, ",") != "preflight,claim" {
		t.Fatalf("cascade child events=%v preflight model=%q", events, dispatcher.preflightModel)
	}
}

func TestWorkflowActionLaunchesWorkerMatchesController(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   bool
	}{
		{action: config.ActionSpawnAgent, want: true},
		{action: config.ActionCheckOrResume, want: true},
		{action: config.ActionCascade},
		{action: config.ActionAdvanceStatus},
		{action: config.ActionPause},
		{action: config.ActionArchive},
	} {
		t.Run(tc.action, func(t *testing.T) {
			if got := workflowActionLaunchesWorker(&config.OrchestratorAction{Action: tc.action}); got != tc.want {
				t.Fatalf("workflowActionLaunchesWorker(%q)=%v, want %v", tc.action, got, tc.want)
			}
		})
	}
}
