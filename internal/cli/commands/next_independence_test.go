package commands

import (
	"context"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type authorStubStepRunRepo struct {
	fakeStepRunRepo
	authors []routing.Author
}

func (r *authorStubStepRunRepo) ListAuthorsForHierarchy(context.Context, models.EntityType, string, []string) ([]routing.Author, error) {
	return r.authors, nil
}

func independenceNextTestCache(
	t *testing.T,
	entityType, status string,
	rawAction *config.OrchestratorAction,
	cfgJSON string,
	authors []routing.Author,
) *nextAdapterCache {
	t.Helper()
	cfg := loadTestRoutingConfig(t, cfgJSON)
	repo := &authorStubStepRunRepo{authors: authors}
	actionSvc := routingNextMockActionSvc(t, rawAction, "review prompt", nil)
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
		routeService:    services.NewRouteService(cfg, repo, nil),
	}
}

// TestNextCmd_RegistersAllowSameModelFlag ensures newNextCommand registers --allow-same-model.
func TestNextCmd_RegistersAllowSameModelFlag(t *testing.T) {
	cmd := newNextCommand()
	assert.NotNil(t, cmd.Flags().Lookup("allow-same-model"), "next command must register --allow-same-model")
}

// TestTC10_NextStrictIndependencePauseAndOverride verifies TC-10 (AC-10, REQ-F-019, REQ-F-025, REQ-F-026):
// strict all-collide returns action=pause with route_block.reason=no_independent_route
// naming author family & dropped routes; --route + --allow-same-model dispatches with
// independence=overridden.
func TestTC10_NextStrictIndependencePauseAndOverride(t *testing.T) {
	approvalAction := &config.OrchestratorAction{
		Action:        config.ActionSpawnAgent,
		AgentType:     "product-manager",
		Class:         "balanced",
		IndependentOf: []string{"task.development"},
	}
	authors := []routing.Author{{
		EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development",
		RequestedModel: "opus", ReportedModel: "claude-opus-4-5-20250929",
	}}
	cfgJSON := `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`

	t.Run("strict_collision_pauses_with_route_block", func(t *testing.T) {
		cache := independenceNextTestCache(t, "feature", "approval", approvalAction, cfgJSON, authors)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "pause", m["action"])
		rb, ok := m["route_block"].(map[string]any)
		require.True(t, ok, "expected route_block object in NextResponse: %s", stdout)
		assert.Equal(t, routing.BlockReasonNoIndependentRoute, rb["reason"])
		detail, _ := rb["detail"].(string)
		assert.Contains(t, detail, "claude-opus")
		assert.Contains(t, detail, "claude:opus")
		assert.Contains(t, detail, "agy:claude-opus-5-5")
	})

	t.Run("override_with_allow_same_model_returns_spawn_agent_overridden", func(t *testing.T) {
		cache := independenceNextTestCache(t, "feature", "approval", approvalAction, cfgJSON, authors)
		stdout, err := runHarnessNextCommand(t, cache, []string{"E07-F46", "--route", "claude:opus", "--allow-same-model", "owner ok"})
		require.NoError(t, err)
		m := decodeNextMap(t, stdout)
		assert.Equal(t, "spawn_agent", m["action"])
		assert.Equal(t, "claude:opus", m["route"])
		assert.Equal(t, "flag", m["route_source"])
		assert.Equal(t, routing.IndependenceOverridden, m["independence"])
		_, hasBlock := m["route_block"]
		assert.False(t, hasBlock)
	})
}

// TestTC18_NextAllowSameModelValidation verifies TC-18 (AC-18, AC-T2, REQ-F-026):
// --allow-same-model without --route is a usage error; BVA reasons (0B, 1B, 500B,
// 501B, invalid UTF-8, embedded NUL) are validated strictly.
func TestTC18_NextAllowSameModelValidation(t *testing.T) {
	approvalAction := &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "product-manager", Class: "balanced", IndependentOf: []string{"task.development"},
	}
	authors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "opus"}}

	t.Run("without_route_fails_with_usage_error", func(t *testing.T) {
		cache := independenceNextTestCache(t, "feature", "approval", approvalAction, `{}`, authors)
		_, err := runHarnessNextCommand(t, cache, []string{"E07-F46", "--allow-same-model", "owner ok"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--route")
	})

	valid500 := "  \"ok\"\n日本語  " + strings.Repeat("a", 500-len("  \"ok\"\n日本語  "))
	require.Equal(t, 500, len(valid500))
	cases := []struct {
		name    string
		reason  string
		wantErr bool
	}{
		{"empty_0B_rejected", "", true},
		{"single_1B_accepted", "x", false},
		{"exact_500B_multibyte_accepted", valid500, false},
		{"over_501B_rejected", valid500 + "z", true},
		{"invalid_utf8_rejected", "\xff\xfe", true},
		{"embedded_nul_rejected", "ok\x00more", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := independenceNextTestCache(t, "feature", "approval", approvalAction, `{}`, authors)
			_, err := runHarnessNextCommand(t, cache, []string{"E07-F46", "--route", "claude:opus", "--allow-same-model", tc.reason})
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestTC22_NextIndependenceDecisionTable verifies TC-22 (AC-22, REQ-F-025, R-2026-12-28-03 D2):
// stock single-route degrades with exact notice; 2-route, project single-route, and
// --route collisions pause; non-colliding stock verifies; no independent_of is not_required.
func TestTC22_NextIndependenceDecisionTable(t *testing.T) {
	approval := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "product-manager", Class: "balanced", IndependentOf: []string{"task.development"}}
	qa := &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "qa", Class: "balanced"}
	sonnetAuthors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "sonnet"}}
	codexAuthors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "fixture-terra"}}

	cases := []struct {
		name        string
		status      string
		act         *config.OrchestratorAction
		cfgJSON     string
		authors     []routing.Author
		extraArgs   []string
		wantAction  string
		wantInd     string
		wantNotice  string
		wantBlocked bool
	}{
		{"row6_stock_single_route_degrades", "approval", approval, `{}`, sonnetAuthors, nil, "spawn_agent", routing.IndependenceUnverifiedSingleRoute, routing.NoticeUnverifiedSingleRoute, false},
		{"row4_two_route_same_family_pauses", "approval", approval, `{"routing":{"classes":{"balanced":["claude:sonnet","claude:sonnet-alt"]}}}`, sonnetAuthors, nil, "pause", "", "", true},
		{"row4_project_single_route_pauses", "approval", approval, `{"routing":{"steps":{"feature.approval":"claude:sonnet"}}}`, sonnetAuthors, nil, "pause", "", "", true},
		{"row4_flag_route_collision_pauses", "approval", approval, `{}`, sonnetAuthors, []string{"--route", "claude:sonnet"}, "pause", "", "", true},
		{"row7_stock_non_colliding_verifies", "approval", approval, `{}`, codexAuthors, nil, "spawn_agent", routing.IndependenceVerified, "", false},
		{"row1_no_independent_of_not_required", "qa", qa, `{}`, sonnetAuthors, nil, "spawn_agent", routing.IndependenceNotRequired, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := independenceNextTestCache(t, "feature", tc.status, tc.act, tc.cfgJSON, tc.authors)
			args := append([]string{"E07-F46"}, tc.extraArgs...)
			stdout, err := runHarnessNextCommand(t, cache, args)
			require.NoError(t, err)
			m := decodeNextMap(t, stdout)
			assert.Equal(t, tc.wantAction, m["action"])
			if tc.wantBlocked {
				rb, ok := m["route_block"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, routing.BlockReasonNoIndependentRoute, rb["reason"])
				return
			}
			assert.Equal(t, tc.wantInd, m["independence"])
			gotNotice, _ := m["route_notice"].(string)
			assert.Equal(t, tc.wantNotice, gotNotice)
		})
	}
}
