// Package commands provides CLI command implementations.
//
// This file implements `shark plan [entity-key|collection]`: work selection,
// as opposed to next.go's keyed dispatch. Bare `shark plan` selects the next
// eligible epic (or an epic-only parallel tie). `shark plan <epic|feature>`
// evaluates exactly one hierarchy edge and returns direct children as a
// selection — it never recurses into a selected child. `shark plan
// bugs|change-cards|tech-debt` selects the next claimable standalone tier.
// A leaf entity, or a parent currently at its own agent step, returns that
// entity's rendered response in the `shark next` shape. That response is a
// preview; dispatch comes from `shark next <entity-key> --json`.
//
// `shark plan` never claims, heartbeats, releases, steals a lease, or spawns
// an agent — selection responses carry no worker prompt and are not
// claimable. The operator (or harness) re-invokes `shark plan`/`shark next`
// with a selected child key to continue.
package commands

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	sharkconfig "github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

const parallelPlanPrompt = "Multiple workflow-ready entities are available. If parallel execution is desired, run 'shark next <entity-key> --json' for each entity (plan only previews automatic status changes), then claim it and launch one isolated worker with that response's prompt. You may instead choose one entity from entities, take its dispatch the same way and execute it sequentially."

// planAdapterCache extends the shared nextAdapterCache (next.go) with the
// configured max_parallel_items bound. It embeds rather than modifies
// nextAdapterCache so keyed `shark next`'s adapter cache stays byte-for-byte
// identical to its 0e3f0103 baseline.
type planAdapterCache struct {
	*nextAdapterCache
	maxParallelItems int
}

func newPlanAdapterCache(ctx context.Context, maxParallelItems int) (*planAdapterCache, error) {
	base, err := nextNewAdapterCache(ctx)
	if err != nil {
		return nil, err
	}
	return &planAdapterCache{nextAdapterCache: base, maxParallelItems: maxParallelItems}, nil
}

// planGetPortfolioAdvisor, planGetPortfolioPlanner, planGetStandalonePlanner,
// and planGetMaxParallelItems are indirection hooks for testing — production
// code points them at the real cli.Get* service accessors.
var (
	planGetPortfolioAdvisor  = func() portfolioAdvisor { return cli.GetPortfolioAdviceService() }
	planGetPortfolioPlanner  = func() portfolioPlanner { return cli.GetPortfolioPlanningService() }
	planGetStandalonePlanner = func() standalonePlanner { return cli.GetStandalonePlanningService() }
	planGetSprintSelector    = func() sprintSelector { return cli.GetSprintService() }
	planGetMaxParallelItems  = func() int {
		cfg, err := cli.GetConfig()
		if err != nil {
			return sharkconfig.DefaultMaxParallelItems
		}
		return cfg.GetMaxParallelItems()
	}
	planDescribeDispatchableChildren = describePlanDispatchableChildren
)

type portfolioAdvisor interface {
	Advise(ctx context.Context) (*models.PortfolioAdviceEnvelope, error)
}

type portfolioPlanner interface {
	Plan(advice *models.PortfolioAdviceEnvelope) services.PortfolioPlan
}

type standalonePlanner interface {
	Plan(ctx context.Context, collection services.StandalonePlanCollection) (services.StandalonePlan, error)
}

type sprintSelector interface {
	SelectSprint(context.Context, services.SprintSelectionInput) (*services.SprintSelection, error)
	SelectActiveSprint(context.Context, services.SprintSelectionInput) (*services.SprintSelection, error)
}

var planCmd = newPlanCommand()

func newPlanCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plan [entity-key|collection]",
		Short: "Select the next epic, hierarchy tier, or standalone-collection root as JSON",
		Long:  planCommandHelp,
		Args:  cobra.MaximumNArgs(1),
		RunE:  runPlan,
	}
	cmd.Flags().String("agent", "", "Filter sprint candidates by current workflow role")
	return cmd
}

func init() {
	cli.RootCmd.AddCommand(planCmd)
}

func runPlan(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	maxParallelItems := planGetMaxParallelItems()

	tracer := cli.GetTracer("shark.cli")
	ctx, span := tracer.Start(ctx, "shark.plan")
	defer span.End()

	if len(args) == 0 {
		return runPortfolioPlan(ctx, cmd, span, maxParallelItems)
	}
	if args[0] == "sprint" || keys.IsSprintKey(args[0]) {
		agent, err := cmd.Flags().GetString("agent")
		if err != nil {
			return err
		}
		return runPlanSprintSelection(ctx, cmd, args[0], agent, maxParallelItems)
	}

	if collection, ok := parseStandaloneCollection(args[0]); ok {
		return runStandalonePlan(ctx, span, collection, maxParallelItems)
	}

	entityType, normalizedKey, err := ParseGetArgs(args)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("invalid entity key %q: %w", args[0], err)
	}

	cache, err := newPlanAdapterCache(ctx, maxParallelItems)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	resp, err := resolvePlanDispatch(ctx, cache, entityType, normalizedKey, 0)
	if err != nil {
		return handlePlanResolutionError(span, entityType, normalizedKey, err)
	}
	return outputPlanResult(span, resp)
}

func outputPlanResult(span trace.Span, resp NextResponse) error {
	if resp.selection != nil {
		selection := *resp.selection
		span.SetAttributes(
			attribute.String("mode", selection.Mode),
			attribute.String("action", selection.Action),
			attribute.String("root_type", selection.RootType),
			attribute.Int("selection.entity_count", hierarchyPlanSelectionCandidateCount(selection)),
			attribute.String("exit_status", "ok"),
		)
		return outputHierarchyPlanSelectionJSON(selection)
	}
	resp = preparePlanNextResponseForOutput(resp)
	span.SetAttributes(
		attribute.String("entity_key", resp.EntityKey),
		attribute.String("entity_type", resp.EntityType),
		attribute.String("status", resp.Status),
		attribute.String("action", resp.Action),
		attribute.String("agent_type", resp.AgentType),
		attribute.String("model", resp.Model),
		attribute.Int("prompt_bytes", len(resp.Prompt)),
		attribute.Int("unresolved_placeholders", len(resp.UnresolvedPlaceholders)),
		attribute.String("exit_status", "ok"),
	)
	return outputNextJSON(resp)
}

func preparePlanNextResponseForOutput(resp NextResponse) NextResponse {
	resp = annotateUnresolvedPlaceholders(resp)
	warnUnresolvedPlaceholdersToStderr(resp)
	return resp
}

func handlePlanResolutionError(span trace.Span, entityType, key string, err error) error {
	var tokErr *templates.UnrenderedTokenError
	if errors.As(err, &tokErr) {
		span.SetStatus(codes.Error, err.Error())
		span.SetAttributes(
			attribute.String("entity_key", key),
			attribute.String("entity_type", entityType),
			attribute.String("exit_status", "error"),
		)
		return fmt.Errorf("[shark plan] %s (entity %s)", tokErr.Error(), key)
	}
	span.SetStatus(codes.Error, err.Error())
	span.SetAttributes(
		attribute.String("entity_key", key),
		attribute.String("entity_type", entityType),
		attribute.String("exit_status", "error"),
	)
	return err
}

func boundedParallelItemCount(itemCount, configuredMax int) int {
	if itemCount <= 0 {
		return 0
	}
	if configuredMax <= 0 {
		configuredMax = sharkconfig.DefaultMaxParallelItems
	}
	if configuredMax < itemCount {
		return configuredMax
	}
	return itemCount
}

// resolvePlanDispatch is the keyed `shark plan <entity-key>` entry point. It
// uses the shared entity resolver with plan's one-level cascade strategy.
func resolvePlanDispatch(ctx context.Context, cache *planAdapterCache, entityType, normalizedKey string, depth int) (NextResponse, error) {
	return resolveEntity(
		ctx,
		cache.nextAdapterCache,
		planResolutionStrategy(cache),
		entityType,
		normalizedKey,
		depth,
	)
}
