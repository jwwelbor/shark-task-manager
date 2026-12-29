package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func approvalAction() *config.OrchestratorAction {
	return &config.OrchestratorAction{
		Action:        config.ActionSpawnAgent,
		AgentType:     "uat-agent",
		Class:         "balanced",
		Effort:        "high",
		IndependentOf: []string{"task.development"},
	}
}

func TestTC09_RouteService_ModelFamilyIndependence(t *testing.T) {
	cfg := loadConfigFromJSON(t, `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-9-9","codex:fixture-sol"]}}}`)
	repo := newInMemoryStepRunRepo()
	repo.authors = []routing.Author{{
		EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development",
		Launcher: "claude", RequestedModel: "fixture-opus", ReportedModel: "claude-opus-4-5-20250929",
	}}
	svc := NewRouteService(cfg, repo, func(routing.Route, string) error { return nil })

	dec, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, repo.authorCalls)
	assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
	assert.Equal(t, routing.IndependenceVerified, dec.Independence)
	assert.Nil(t, dec.Block)
	require.Len(t, dec.Skipped, 2)
	assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)
	assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[1].Reason)

	pop := &config.PopulatedAction{Action: config.ActionSpawnAgent, Class: "balanced", Effort: "high"}
	svc.Apply(pop, dec)
	assert.Equal(t, "openai", pop.Provider)
	assert.Equal(t, "fixture-sol", pop.Model)
}

func TestTC09_RouteService_AuthorQueryErrorPropagates(t *testing.T) {
	repo := newInMemoryStepRunRepo()
	repo.authorsErr = errors.New("sqlite busy")
	svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)

	_, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sqlite busy")
}

func TestTC17_RouteService_UnknownAuthors(t *testing.T) {
	t.Run("zero_authors", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)
		dec, err := svc.Resolve(context.Background(), RouteRequest{
			EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(),
		})
		require.NoError(t, err)
		assert.Equal(t, 1, repo.authorCalls)
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		assert.Contains(t, dec.Notice, "independence unverified")
	})

	t.Run("empty_model_author", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		repo.authors = []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", Launcher: "claude"}}
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)
		dec, err := svc.Resolve(context.Background(), RouteRequest{
			EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(),
		})
		require.NoError(t, err)
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		assert.Contains(t, dec.Notice, "independence unverified")
	})
}

func TestTC17_RouteService_MixedAuthorsAndSkipNonIndependent(t *testing.T) {
	cfg := loadConfigFromJSON(t, `{"routing":{"classes":{"balanced":["claude:opus","codex:fixture-sol"]}}}`)

	t.Run("mixed_known_and_unknown_still_filters_known", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		repo.authors = []routing.Author{
			{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", Launcher: "claude", RequestedModel: "opus"},
			{EntityType: "task", EntityKey: "T-E07-F46-002", Step: "development", Launcher: "claude"},
		}
		svc := NewRouteService(cfg, repo, nil)
		dec, err := svc.Resolve(context.Background(), RouteRequest{
			EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(),
		})
		require.NoError(t, err)
		assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		require.Len(t, dec.Skipped, 1)
		assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)
	})

	t.Run("non_independent_step_skips_author_query", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)
		qaAct := &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "balanced"}
		dec, err := svc.Resolve(context.Background(), RouteRequest{
			EntityType: "feature", EntityKey: "E07-F46", Step: "qa", Action: qaAct,
		})
		require.NoError(t, err)
		assert.Zero(t, repo.authorCalls)
		assert.Equal(t, routing.IndependenceNotRequired, dec.Independence)
	})
}

func makeExact500Reason(t *testing.T) string {
	t.Helper()
	multibyte := "  owner \"ok\"\n日本語  "
	exact := multibyte + strings.Repeat("k", 500-len(multibyte))
	require.Equal(t, 500, len(exact))
	return exact
}

func TestTC18_RouteService_RejectsInvalidAllowSameModelBeforeDB(t *testing.T) {
	exact500 := makeExact500Reason(t)
	repo := newInMemoryStepRunRepo()
	svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)

	badReqs := []RouteRequest{
		{EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(), AllowSameModel: "owner ok"},
		{EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(), Override: "claude:opus", AllowSameModelSet: true},
		{EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(), Override: "claude:opus", AllowSameModel: exact500 + "x"},
		{EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(), Override: "claude:opus", AllowSameModel: "\xff\xfe"},
		{EntityType: "feature", EntityKey: "E07-F46", Step: "approval", Action: approvalAction(), Override: "claude:opus", AllowSameModel: "ok\x00more"},
	}
	for _, req := range badReqs {
		_, err := svc.Resolve(context.Background(), req)
		require.Error(t, err)
	}
	assert.Zero(t, repo.authorCalls, "invalid override flags must fail before querying authors")
}

func TestTC18_RouteService_HostRunIndependenceAndOverride(t *testing.T) {
	exact500 := makeExact500Reason(t)

	t.Run("stores_overridden_reason_byte_exact", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		repo.authors = []routing.Author{{Launcher: "claude", RequestedModel: "opus"}}
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)

		id, err := svc.StartHostRun(context.Background(), HostRunInput{
			EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
			SessionID: "sess-ov", Route: "claude:opus", Action: approvalAction(),
			AllowSameModel: exact500, AllowSameModelSet: true,
		})
		require.NoError(t, err)
		assert.Equal(t, models.StepRunIndependenceOverridden, repo.rows[id].Independence)
		assert.Equal(t, exact500, repo.rows[id].OverrideReason)
		assert.Equal(t, "flag", repo.rows[id].RouteSource)
	})

	t.Run("blocks_colliding_override_without_allow_flag", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		repo.authors = []routing.Author{{Launcher: "claude", RequestedModel: "opus"}}
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)

		_, err := svc.StartHostRun(context.Background(), HostRunInput{
			EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
			SessionID: "sess-blk", Route: "claude:opus", Action: approvalAction(),
		})
		require.ErrorContains(t, err, routing.BlockReasonNoIndependentRoute)
		assert.Empty(t, repo.rows)
	})

	t.Run("preserves_stock_single_route_degrade", func(t *testing.T) {
		repo := newInMemoryStepRunRepo()
		repo.authors = []routing.Author{{Launcher: "claude", RequestedModel: "sonnet"}}
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)

		id, err := svc.StartHostRun(context.Background(), HostRunInput{
			EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
			SessionID: "sess-stock", Route: "claude:sonnet", Action: approvalAction(),
		})
		require.NoError(t, err)
		assert.Equal(t, models.StepRunIndependenceUnverifiedSingleRoute, repo.rows[id].Independence)
		assert.Equal(t, "workflow_step", repo.rows[id].RouteSource)
		assert.Equal(t, "balanced", repo.rows[id].ModelClass)
	})
}

type tc22Case struct {
	name         string
	cfgJSON      string
	action       *config.OrchestratorAction
	authors      []routing.Author
	override     string
	wantIndep    string
	wantNotice   string
	wantBlock    bool
	wantBlockSub []string
}

func runTC22Cases(t *testing.T, cases []tc22Case) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newInMemoryStepRunRepo()
			repo.authors = tc.authors
			svc := NewRouteService(loadConfigFromJSON(t, tc.cfgJSON), repo, nil)

			dec, err := svc.Resolve(context.Background(), RouteRequest{
				EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
				Action: tc.action, Override: tc.override,
			})
			require.NoError(t, err)
			if tc.wantBlock {
				require.NotNil(t, dec.Block)
				assert.Equal(t, routing.BlockReasonNoIndependentRoute, dec.Block.Reason)
				for _, sub := range tc.wantBlockSub {
					assert.Contains(t, dec.Block.Detail, sub)
				}
				return
			}
			assert.Nil(t, dec.Block)
			assert.Equal(t, tc.wantIndep, dec.Independence)
			assert.Equal(t, tc.wantNotice, dec.Notice)
		})
	}
}

func TestTC22_RouteService_NonStrictRows(t *testing.T) {
	sonnetAuthor := []routing.Author{{Launcher: "claude", RequestedModel: "sonnet"}}
	runTC22Cases(t, []tc22Case{
		{
			name: "row1_no_independent_of", cfgJSON: `{}`,
			action:  &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "balanced"},
			authors: sonnetAuthor, wantIndep: routing.IndependenceNotRequired,
		},
		{
			name: "row6_stock_single_route_degrades", cfgJSON: `{}`,
			action: approvalAction(), authors: sonnetAuthor,
			wantIndep:  routing.IndependenceUnverifiedSingleRoute,
			wantNotice: routing.NoticeUnverifiedSingleRoute,
		},
		{
			name: "row7_stock_single_route_verified", cfgJSON: `{}`,
			action:    approvalAction(),
			authors:   []routing.Author{{Launcher: "codex", RequestedModel: "fixture-terra"}},
			wantIndep: routing.IndependenceVerified,
		},
	})
}

func TestTC22_RouteService_StrictPauseRows(t *testing.T) {
	sonnetAuthor := []routing.Author{{Launcher: "claude", RequestedModel: "sonnet"}}
	runTC22Cases(t, []tc22Case{
		{
			name:    "row4_two_route_same_family_pauses",
			cfgJSON: `{"routing":{"classes":{"balanced":["claude:sonnet","claude:sonnet-alt"]}}}`,
			action:  approvalAction(), authors: sonnetAuthor, wantBlock: true,
			wantBlockSub: []string{"claude-sonnet", "claude:sonnet", "claude:sonnet-alt"},
		},
		{
			name:    "row4_project_steps_single_route_pauses",
			cfgJSON: `{"routing":{"steps":{"feature.approval":"claude:sonnet"}}}`,
			action:  approvalAction(), authors: sonnetAuthor, wantBlock: true,
			wantBlockSub: []string{"claude-sonnet", "claude:sonnet"},
		},
		{
			name:    "row4_project_classes_single_route_pauses",
			cfgJSON: `{"routing":{"classes":{"balanced":["claude:sonnet"]}}}`,
			action:  approvalAction(), authors: sonnetAuthor, wantBlock: true,
			wantBlockSub: []string{"claude-sonnet", "claude:sonnet"},
		},
		{
			name: "row4_flag_collision_pauses", cfgJSON: `{}`,
			action: approvalAction(), authors: sonnetAuthor, override: "claude:sonnet",
			wantBlock: true, wantBlockSub: []string{"claude-sonnet", "claude:sonnet"},
		},
	})
}

// TestRouteService_PreflightHostRun_SharesPolicyWithStartHostRun verifies that
// PreflightHostRun applies the exact same validation, route-matching, and
// independence policy as StartHostRun without inserting any step_runs row.
func TestRouteService_PreflightHostRun_SharesPolicyWithStartHostRun(t *testing.T) {
	repo := newInMemoryStepRunRepo()
	repo.authors = []routing.Author{{Launcher: "claude", RequestedModel: "opus"}}
	cfg := loadConfigFromJSON(t, `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`)
	svc := NewRouteService(cfg, repo, nil)

	require.ErrorContains(t, svc.PreflightHostRun(context.Background(), HostRunInput{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
		Action: approvalAction(), AllowSameModel: "owner ok", AllowSameModelSet: true,
	}), "--route")

	require.ErrorContains(t, svc.PreflightHostRun(context.Background(), HostRunInput{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
		Route: "claude:opus", Action: approvalAction(),
	}), routing.BlockReasonNoIndependentRoute)

	require.NoError(t, svc.PreflightHostRun(context.Background(), HostRunInput{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
		Route: "claude:opus", Action: approvalAction(),
		AllowSameModel: "owner ok", AllowSameModelSet: true,
	}))
	assert.Empty(t, repo.rows, "PreflightHostRun must never insert step_runs rows")

	stockSvc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)
	repo.authors = []routing.Author{{Launcher: "claude", RequestedModel: "sonnet"}}
	require.NoError(t, stockSvc.PreflightHostRun(context.Background(), HostRunInput{
		EntityType: "feature", EntityKey: "E07-F46", Step: "approval",
		Route: "claude:sonnet", Action: approvalAction(),
	}))
}

// TestRouteService_CanonicalizesAliasedEntityKeys verifies that lexical key
// aliases (short task key, slugged task/feature/epic keys) canonicalize before
// step_runs writes and hierarchy author lookups.
func TestRouteService_CanonicalizesAliasedEntityKeys(t *testing.T) {
	repo := newInMemoryStepRunRepo()
	svc := NewRouteService(loadConfigFromJSON(t, `{}`), repo, nil)
	devAct := &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "balanced"}

	idHost, err := svc.StartHostRun(context.Background(), HostRunInput{
		EntityType: "task", EntityKey: "e07-f46-001", Step: "development",
		SessionID: "s1", Route: "claude:sonnet", Action: devAct,
	})
	require.NoError(t, err)
	assert.Equal(t, "T-E07-F46-001", repo.rows[idHost].EntityKey)

	idAttempt, err := svc.StartAttempt(context.Background(), models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E07-F46-001-my-slug", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", RouteSource: "workflow_step",
	})
	require.NoError(t, err)
	assert.Equal(t, "T-E07-F46-001", repo.rows[idAttempt].EntityKey)
}
