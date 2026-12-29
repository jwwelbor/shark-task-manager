package commands

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadTestRoutingConfig(t *testing.T, rawJSON string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(path, []byte(rawJSON), 0o600))
	cfg, err := config.NewManager(path).Load()
	require.NoError(t, err)
	return cfg
}

func routingNextMockActionSvc(
	t *testing.T,
	rawAction *config.OrchestratorAction,
	templateBody string,
	capturedVars *map[string]string,
) *action.MockActionService {
	t.Helper()
	renderer, templateName := harnessDispatchRenderer(t, templateBody)
	return &action.MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*action.OrchestratorAction, error) {
			if rawAction == nil {
				return nil, nil
			}
			cp := *rawAction
			return &cp, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, _ string, vars map[string]string) (*action.PopulatedAction, error) {
			if capturedVars != nil {
				cp := make(map[string]string, len(vars))
				for k, v := range vars {
					cp[k] = v
				}
				*capturedVars = cp
			}
			if rawAction == nil {
				return nil, nil
			}
			rendered, err := renderer.Render(templateName, vars)
			require.NoError(t, err)
			return &action.PopulatedAction{
				Action: rawAction.Action, AgentType: rawAction.AgentType,
				Provider: rawAction.Provider, Model: rawAction.Model,
				Effort: rawAction.Effort, Class: rawAction.Class,
				Instruction: rendered,
			}, nil
		},
	}
}

func routingNextTestCache(
	t *testing.T,
	entityType, status string,
	rawAction *config.OrchestratorAction,
	templateBody string,
	cfg *config.Config,
	usable services.RouteUsabilityFunc,
	capturedVars *map[string]string,
) *nextAdapterCache {
	t.Helper()
	actionSvc := routingNextMockActionSvc(t, rawAction, templateBody, capturedVars)
	return &nextAdapterCache{
		entries: map[string]*nextAdapters{
			entityType: {
				transitioner: fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: status}},
				generator:    fixedNextPlaceholders{vars: map[string]string{}},
				actionSvc:    actionSvc,
			},
		},
		actionSvcRoot:   actionSvc,
		harnessResolver: services.NewHarnessResolver(&harnessMockClaimReader{}),
		routeService:    services.NewRouteService(cfg, nil, usable),
	}
}

func decodeNextMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &out), "stdout=%s", raw)
	return out
}

// TestTC03_NextLegacyWorkflowPinOverriddenByRoutingSteps verifies TC-03 (AC-03):
// legacy workflow provider/model pin is overridden by routing.steps and
// preserved untouched when no routing.steps override exists.
func TestTC03_NextLegacyWorkflowPinOverriddenByRoutingSteps(t *testing.T) {
	legacyAction := &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "architect",
		Provider: "anthropic", Model: "opus", Effort: "high",
	}
	cases := []struct {
		name       string
		cfgJSON    string
		wantRoute  string
		wantLaunch string
		wantProv   string
		wantModel  string
		wantClass  string
		wantSource string
	}{
		{"case_A_direct_step_override", `{"routing":{"steps":{"feature.specification":"agy:fixture-neon"}}}`, "agy:fixture-neon", "agy", "agy", "fixture-neon", "", "config_step"},
		{"case_B_class_step_override", `{"routing":{"classes":{"deep":["codex:fixture-sol"]},"steps":{"feature.specification":"deep"}}}`, "codex:fixture-sol", "codex", "openai", "fixture-sol", "deep", "config_step"},
		{"case_C_legacy_without_override_preserved", `{}`, "claude:opus", "claude", "anthropic", "opus", "", "workflow_step"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadTestRoutingConfig(t, tc.cfgJSON)
			cache := routingNextTestCache(t, "feature", "specification", legacyAction, "spec prompt", cfg, nil, nil)
			stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
			require.NoError(t, err)
			m := decodeNextMap(t, stdout)
			assert.Equal(t, tc.wantRoute, m["route"])
			assert.Equal(t, tc.wantLaunch, m["launcher"])
			assert.Equal(t, tc.wantProv, m["provider"])
			assert.Equal(t, tc.wantModel, m["model"])
			assert.Equal(t, tc.wantSource, m["route_source"])
			assert.Equal(t, "high", m["effort"])
			if tc.wantClass == "" {
				_, hasClass := m["model_class"]
				assert.False(t, hasClass, "direct/legacy route must omit model_class")
			} else {
				assert.Equal(t, tc.wantClass, m["model_class"])
			}
		})
	}
}

// TestTC16a_NextThreeTierRoutePrecedence verifies TC-16a (AC-16):
// --route > routing.steps > workflow step class.
func TestTC16a_NextThreeTierRoutePrecedence(t *testing.T) {
	classAction := &config.OrchestratorAction{
		Action:    config.ActionSpawnAgent,
		AgentType: "architect",
		Class:     "deep",
		Effort:    "high",
	}
	cfgWithStep := loadTestRoutingConfig(t, `{"routing":{"steps":{"feature.specification":"codex:fixture-sol"}}}`)

	t.Run("flag_direct_route_wins_over_config_step", func(t *testing.T) {
		cache := routingNextTestCache(t, "feature", "specification", classAction, "spec", cfgWithStep, nil, nil)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46", "--route", "agy:fixture-neon"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "agy:fixture-neon", m["route"])
		assert.Equal(t, "flag", m["route_source"])
		_, hasClass := m["model_class"]
		assert.False(t, hasClass, "direct --route must not leak lower-tier model_class")
	})

	t.Run("flag_class_wins_over_config_step", func(t *testing.T) {
		cache := routingNextTestCache(t, "feature", "specification", classAction, "spec", cfgWithStep, nil, nil)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46", "--route", "fast"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "claude:haiku", m["route"])
		assert.Equal(t, "flag", m["route_source"])
		assert.Equal(t, "fast", m["model_class"])
	})

	t.Run("config_step_wins_over_workflow_step", func(t *testing.T) {
		cache := routingNextTestCache(t, "feature", "specification", classAction, "spec", cfgWithStep, nil, nil)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "codex:fixture-sol", m["route"])
		assert.Equal(t, "config_step", m["route_source"])
	})

	t.Run("workflow_step_used_without_flag_or_config", func(t *testing.T) {
		cfgEmpty := loadTestRoutingConfig(t, `{}`)
		cache := routingNextTestCache(t, "feature", "specification", classAction, "spec", cfgEmpty, nil, nil)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "claude:opus", m["route"])
		assert.Equal(t, "workflow_step", m["route_source"])
		assert.Equal(t, "deep", m["model_class"])
	})
}

// TestTC04b_NextMissingCLIReadOnlyNotice verifies TC-04b (REQ-F-010, TD-06):
// shark next never blocks when CLIs are missing; partial availability picks
// the usable candidate and zero availability returns candidate 1 with notice.
func TestTC04b_NextMissingCLIReadOnlyNotice(t *testing.T) {
	classAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
	cfg := loadTestRoutingConfig(t, `{"routing":{"classes":{"deep":["codex:fixture-sol","agy:fixture-neon"]}}}`)

	t.Run("partial_availability_picks_agy", func(t *testing.T) {
		usable := func(r routing.Route, _ string) error {
			if r.Launcher == routing.LauncherCodex {
				return errors.New("codex: executable file not found in $PATH")
			}
			return nil
		}
		cache := routingNextTestCache(t, "feature", "specification", classAction, "spec", cfg, usable, nil)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "agy:fixture-neon", m["route"])
		assert.Equal(t, "agy", m["launcher"])
	})

	t.Run("zero_availability_returns_first_candidate_with_missing_cli_notice", func(t *testing.T) {
		usable := func(r routing.Route, _ string) error {
			return errors.New(r.Launcher + ": not found; Authorization: Bearer sk-secret-123 api_key=topsecret")
		}
		cache := routingNextTestCache(t, "feature", "specification", classAction, "spec", cfg, usable, nil)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "spawn_agent", m["action"])
		assert.Equal(t, "codex:fixture-sol", m["route"])
		notice, _ := m["route_notice"].(string)
		assert.Contains(t, notice, "missing_cli")
		assert.Contains(t, notice, "codex:fixture-sol")
		assert.Contains(t, notice, "agy:fixture-neon")
		assert.NotContains(t, notice, "sk-secret-123")
		assert.NotContains(t, notice, "topsecret")
	})
}

// TestTC04c_NextIgnoresUnknownRoutingStepKey verifies TC-04c (REQ-F-008):
// dispatch command shark next ignores unknown routing.steps keys.
func TestTC04c_NextIgnoresUnknownRoutingStepKey(t *testing.T) {
	act := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}
	cfg := loadTestRoutingConfig(t, `{"routing":{"steps":{"task.nonexistent_step":"fast","task.development":"balanced"}}}`)
	cache := routingNextTestCache(t, "task", "development", act, "dev", cfg, nil, nil)

	stdout, err := runHarnessNextCommand(t, cache, []string{"T-E07-F46-001"})
	require.NoError(t, err)
	m := decodeNextMap(t, stdout)
	assert.Equal(t, "claude:sonnet", m["route"])
	assert.Equal(t, "balanced", m["model_class"])
}

// TestTC20a_NextUnconditionalModelClassInjection verifies TC-20a (REQ-F-011):
// populateNextAction injects model_class unconditionally before render for
// class-routed steps, direct routes, and non-dispatch actions.
func TestTC20a_NextUnconditionalModelClassInjection(t *testing.T) {
	tmpl := `CLASS={{if isDeep .model_class}}DEEP{{else}}OTHER{{end}}`
	cfg := loadTestRoutingConfig(t, `{}`)

	t.Run("class_routed_deep", func(t *testing.T) {
		var vars map[string]string
		act := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
		cache := routingNextTestCache(t, "feature", "specification", act, tmpl, cfg, nil, &vars)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		val, exists := vars["model_class"]
		require.True(t, exists, "model_class key must exist in vars")
		assert.Equal(t, "deep", val)
		assert.Contains(t, decodeNextMap(t, stdout)["prompt"], "CLASS=DEEP")
	})

	t.Run("direct_route_sets_empty_model_class", func(t *testing.T) {
		var vars map[string]string
		act := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
		cache := routingNextTestCache(t, "feature", "specification", act, tmpl, cfg, nil, &vars)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46", "--route", "agy:fixture-neon"})
		require.NoError(t, err)
		val, exists := vars["model_class"]
		require.True(t, exists, "model_class key must exist on direct route")
		assert.Equal(t, "", val)
		assert.Contains(t, decodeNextMap(t, stdout)["prompt"], "CLASS=OTHER")
	})

	t.Run("non_dispatch_action_sets_empty_model_class", func(t *testing.T) {
		var vars map[string]string
		act := &config.OrchestratorAction{Action: config.ActionPause}
		cache := routingNextTestCache(t, "feature", "blocked", act, tmpl, cfg, nil, &vars)
		_, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		val, exists := vars["model_class"]
		require.True(t, exists, "model_class key must exist on non-dispatch action")
		assert.Equal(t, "", val)
	})
}

// TestTC21b_NextFailsOnMalformedRoutingConfig verifies TC-21b (TD-03, REQ-F-007):
// shark next fails naming the offending JSON path when routing config is malformed,
// while ConfigService (shark admin config) still loads the config cleanly.
func TestTC21b_NextFailsOnMalformedRoutingConfig(t *testing.T) {
	badJSON := `{"routing":{"classes":{"deep":["claude:opus","badlauncher:x"]}}}`
	path := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(path, []byte(badJSON), 0o600))

	// Non-routing surface (shark admin config via ConfigService) still succeeds.
	cfg, err := config.NewManager(path).Load()
	require.NoError(t, err)
	assert.NotNil(t, cfg)
	origCfgFile := cli.GlobalConfig.ConfigFile
	cli.GlobalConfig.ConfigFile = path
	t.Cleanup(func() { cli.GlobalConfig.ConfigFile = origCfgFile })
	_, svcErr := cli.GetConfigService().BuildShowConfig(path, true, false, false)
	require.NoError(t, svcErr, "admin config read must survive malformed routing block")

	act := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"}
	cache := routingNextTestCache(t, "feature", "specification", act, "spec", cfg, nil, nil)
	_, err = runHarnessNextCommand(t, cache, []string{"E07-F46"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "routing.classes.deep[1]")
}

// TestTC21b_NextAdapterCachePropagatesConfigLoadErrors verifies F1 (config-load):
// newNextAdapterCache fails loudly on invalid JSON or unreadable config instead
// of silently substituting defaults.
func TestTC21b_NextAdapterCachePropagatesConfigLoadErrors(t *testing.T) {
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

			cache, err := newNextAdapterCache(context.Background())
			require.Error(t, err)
			assert.Nil(t, cache)
			assert.Contains(t, err.Error(), "load config")
		})
	}

	t.Run("missing_file_preserves_shipped_defaults", func(t *testing.T) {
		origCfg, origRepo := cli.GlobalConfig.ConfigFile, routeStepRunRepo
		cli.GlobalConfig.ConfigFile = filepath.Join(t.TempDir(), "missing.json")
		routeStepRunRepo = func(context.Context) (services.StepRunRepository, error) { return &fakeStepRunRepo{}, nil }
		t.Cleanup(func() { cli.GlobalConfig.ConfigFile, routeStepRunRepo = origCfg, origRepo })

		router, err := buildNextRouteService(context.Background())
		require.NoError(t, err)
		dec, err := router.Resolve(context.Background(), services.RouteRequest{
			EntityType: "feature", EntityKey: "E07-F46", Step: "specification",
			Action: &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep"},
		})
		require.NoError(t, err)
		assert.Equal(t, "claude:opus", dec.Chosen.String())
	})

	t.Run("step_run_repo_error_is_propagated", func(t *testing.T) {
		origCfg, origRepo := cli.GlobalConfig.ConfigFile, routeStepRunRepo
		cli.GlobalConfig.ConfigFile = filepath.Join(t.TempDir(), "missing.json")
		repoErr := errors.New("step_runs db unavailable")
		routeStepRunRepo = func(context.Context) (services.StepRunRepository, error) { return nil, repoErr }
		t.Cleanup(func() { cli.GlobalConfig.ConfigFile, routeStepRunRepo = origCfg, origRepo })

		router, err := buildNextRouteService(context.Background())
		require.ErrorIs(t, err, repoErr)
		assert.Nil(t, router)
	})
}
