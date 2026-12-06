package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type routePreflightDispatcher struct {
	preflightModel string
	dispatchModel  string
	preflightErr   error
}

func (d *routePreflightDispatcher) Name() string { return "fixture-cli" }

func (d *routePreflightDispatcher) Preflight(model string) error {
	d.preflightModel = model
	return d.preflightErr
}

func (d *routePreflightDispatcher) BuildCommand(input runner.DispatchInput) (string, error) {
	return "fixture " + input.Model, nil
}

func (d *routePreflightDispatcher) Dispatch(_ context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
	d.dispatchModel = input.Model
	return &runner.DispatchResult{}, nil
}

func TestRunRoutePreflightUsesSelectedDispatcherBeforeClaim(t *testing.T) {
	claims := &mockRunClaimService{}
	withRunClaimSvcOverride(t, claims)
	dispatcher := &routePreflightDispatcher{}
	dispatchers := map[string]runner.AgentDispatcher{"alias": dispatcher}
	transitioner := fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "development"}}
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: "alias", Model: "model-x"}, nil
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

	selected := dispatchers["alias"]
	if selected != runner.AgentDispatcher(dispatcher) {
		t.Fatal("run launch selected a different dispatcher from preflight")
	}
	if _, err := selected.Dispatch(context.Background(), runner.DispatchInput{Model: "model-x"}); err != nil {
		t.Fatal(err)
	}
	if dispatcher.dispatchModel != dispatcher.preflightModel {
		t.Fatalf("preflight model=%q launch model=%q", dispatcher.preflightModel, dispatcher.dispatchModel)
	}
}

func TestRunRoutePreflightBlocksUnknownAndUnavailableRoutesBeforeClaim(t *testing.T) {
	for _, tc := range []struct {
		name        string
		provider    string
		dispatchers map[string]runner.AgentDispatcher
		want        string
	}{
		{name: "unsupported provider", provider: "secret-provider-value", dispatchers: map[string]runner.AgentDispatcher{}, want: "no dispatcher configured"},
		{name: "long provider", provider: strings.Repeat("p", 6000), dispatchers: map[string]runner.AgentDispatcher{}, want: "no dispatcher configured"},
		{name: "missing executable", provider: "codex", dispatchers: map[string]runner.AgentDispatcher{"codex": &routePreflightDispatcher{preflightErr: errors.New("executable unavailable")}}, want: "executable unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := &mockRunClaimService{}
			withRunClaimSvcOverride(t, claims)
			actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
				return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: tc.provider, Model: "model-y"}, nil
			}}
			lease, block, _, err := acquireRunLeaseForRunnableAction(context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "development"}}, actions, nil, "task", "E01-F01-001", false, services.HarnessIdentity{}, tc.dispatchers)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("preflight error=%v, want %q", err, tc.want)
			}
			if len(err.Error()) > 4096 {
				t.Fatalf("preflight diagnostic is too large: %d bytes", len(err.Error()))
			}
			if lease != nil || block != nil || len(claims.claims) != 0 {
				t.Fatalf("failed route acquired lease=%#v block=%#v claims=%d", lease, block, len(claims.claims))
			}
			if strings.Contains(err.Error(), "secret-provider-value") && tc.name != "unsupported provider" {
				t.Fatal("unexpected diagnostic content")
			}
		})
	}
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

func TestRunRoutePreflightSkipsNonDispatchActions(t *testing.T) {
	claims := &mockRunClaimService{}
	actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
		return &config.OrchestratorAction{Action: config.ActionPause}, nil
	}}
	lease, block, _, err := acquireRunLeaseForRunnableAction(context.Background(), fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "waiting"}}, actions, nil, "task", "E01-F01-001", false, services.HarnessIdentity{}, map[string]runner.AgentDispatcher{})
	if err != nil || lease != nil || block != nil || len(claims.claims) != 0 {
		t.Fatalf("pause preflight lease=%#v block=%#v claims=%d err=%v", lease, block, len(claims.claims), err)
	}
}
