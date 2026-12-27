// Package commands provides CLI command implementations.
//
// This file implements `shark plan [entity-key|collection]`: work selection,
// as opposed to next.go's keyed dispatch. Bare `shark plan` selects the next
// eligible epic (or an epic-only parallel tie). `shark plan <epic|feature>`
// evaluates exactly one hierarchy edge and returns direct children as a
// selection — it never recurses into a selected child. `shark plan
// bugs|change-cards|tech-debt` selects the next claimable standalone tier.
// A leaf entity, or a parent currently at its own agent step, returns that
// entity's rendered dispatch response exactly like `shark next` would.
//
// `shark plan` never claims, heartbeats, releases, steals a lease, or spawns
// an agent — selection responses carry no worker prompt and are not
// claimable. The operator (or harness) re-invokes `shark plan`/`shark next`
// with a selected child key to continue.
package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	sharkconfig "github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

const parallelPlanPrompt = "Multiple workflow-ready entities are available. If parallel execution is desired, claim each entity and launch one isolated worker with that entity's prompt. You may instead choose one entity from entities and execute it sequentially."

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

type SprintPlanSelectionResponse struct {
	Mode             string                      `json:"mode"`
	Action           string                      `json:"action"`
	SprintKey        string                      `json:"sprint_key,omitempty"`
	Preview          bool                        `json:"preview,omitempty"`
	Entity           *services.BacklogItemView   `json:"entity,omitempty"`
	Entities         []*services.BacklogItemView `json:"entities,omitempty"`
	PortfolioEpicKey string                      `json:"portfolio_epic_key,omitempty"`
	ExcludedByReason map[string]int              `json:"excluded_by_reason,omitempty"`
}

// PortfolioPlanCandidate is the bounded epic projection returned by bare
// `shark plan`. It deliberately contains no dispatch action or worker prompt.
type PortfolioPlanCandidate struct {
	EntityKey     string  `json:"entity_key"`
	EntityType    string  `json:"entity_type"`
	Title         string  `json:"title"`
	Status        string  `json:"status"`
	Priority      string  `json:"priority"`
	BusinessValue *string `json:"business_value,omitempty"`
}

// PortfolioPlanSelectionResponse is the root-selection contract returned by
// bare `shark plan`.
type PortfolioPlanSelectionResponse struct {
	Mode              string                    `json:"mode"`
	Action            string                    `json:"action"`
	SelectionReason   string                    `json:"selection_reason,omitempty"`
	Entity            *PortfolioPlanCandidate   `json:"entity,omitempty"`
	ParallelExecution string                    `json:"parallel_execution,omitempty"`
	Entities          []PortfolioPlanCandidate  `json:"entities,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
	Warnings          []models.PortfolioWarning `json:"warnings,omitempty"`
}

// CandidateEdge is one dependency, blocker, or link endpoint of a hierarchy
// plan candidate. Status is reported raw so a consumer can tell a satisfied
// prerequisite from an outstanding one.
type CandidateEdge struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	Type   string `json:"type"`
}

// CandidateEdgeWarning reports a relationship row whose far endpoint could
// not be resolved. Consumers must treat this as an integration-evidence gap,
// not as proof that the omitted edge never existed.
type CandidateEdgeWarning struct {
	Code             string `json:"code"`
	Direction        string `json:"direction"`
	RelationshipID   int64  `json:"relationship_id"`
	EndpointType     string `json:"endpoint_type"`
	EndpointID       int64  `json:"endpoint_id"`
	RelationshipType string `json:"relationship_type"`
}

// HierarchyPlanCandidate is one direct feature or task selected beneath a
// keyed planning parent.
//
// DependsOn/Blocks/Links carry the candidate's relationship neighbourhood so a
// consumer stopping at a fork can decide which candidates are safe to run in
// parallel. They are omitempty and are left unpopulated by `shark plan`, whose
// selection output is deliberately edge-less; callers that want edges attach
// them with applyCandidateEdges after buildHierarchyPlanSelection returns.
type HierarchyPlanCandidate struct {
	EntityKey      string                 `json:"entity_key"`
	EntityType     string                 `json:"entity_type"`
	Title          string                 `json:"title"`
	Status         string                 `json:"status"`
	ExecutionOrder *int                   `json:"execution_order,omitempty"`
	Priority       *int                   `json:"priority,omitempty"`
	DependsOn      []CandidateEdge        `json:"depends_on,omitempty"`
	Blocks         []CandidateEdge        `json:"blocks,omitempty"`
	Links          []CandidateEdge        `json:"links,omitempty"`
	Warnings       []CandidateEdgeWarning `json:"warnings,omitempty"`
}

// HierarchyPlanSelectionResponse is the one-level selection contract returned
// when a keyed epic or feature is currently at a cascade workflow step.
type HierarchyPlanSelectionResponse struct {
	Mode              string                   `json:"mode"`
	Action            string                   `json:"action"`
	RootKey           string                   `json:"root_key"`
	RootType          string                   `json:"root_type"`
	SelectionReason   string                   `json:"selection_reason"`
	ResolvedVia       []string                 `json:"resolved_via,omitempty"`
	Entity            *HierarchyPlanCandidate  `json:"entity,omitempty"`
	ParallelExecution string                   `json:"parallel_execution,omitempty"`
	Entities          []HierarchyPlanCandidate `json:"entities,omitempty"`
}

// ParallelPlanResponse is the distinct JSON envelope returned when two or
// more workflow-ready standalone entities are available in the same tier.
type ParallelPlanResponse struct {
	Action            string         `json:"action"`
	RootKey           string         `json:"root_key"`
	RootType          string         `json:"root_type"`
	ParallelExecution string         `json:"parallel_execution"`
	Entities          []NextResponse `json:"entities"`
	Prompt            string         `json:"prompt"`
}

const planCommandHelp = `With no entity key, select the next eligible epic. Return one epic
normally, or an epic-only parallel candidate list when equally ranked roots
are ready. Bare plan never resolves features or tasks and never assembles a
worker prompt.

With an entity key, evaluate only that entity and one hierarchy edge. An epic
at a cascade step selects feature(s); a feature at a cascade step selects
task(s). The command never skips from an epic directly to tasks. A leaf entity
or a parent at its own agent step returns that entity's dispatch prompt,
exactly like 'shark next' would. Keyed plan previews automatic status hops
without writing them; it resolves a parking return from history and stops if
the virtual route repeats a status.

Collection roots select non-terminal, unclaimed standalone work by stored
priority tier:
  bugs         severity: critical, high, medium, low
  change-cards numeric priority: lower numbers first
  tech-debt    severity: critical, high, medium, low

Tied candidate lists in every mode are capped by .sharkconfig.json
max_parallel_items. The default is 5.

'shark plan' never claims, heartbeats, releases, or spawns an agent.
Selection responses carry no worker prompt and cannot be claimed directly —
re-invoke 'shark plan' or 'shark next' with the selected child key to
continue. 'shark next <entity-key>' remains the canonical keyed dispatch API
used by the claim/execute/advance/release loop.

Bare epic-selection JSON shape:
  {
    "mode":             "portfolio_selection",
    "action":           "select_epic" | "parallel_candidates" | "pause",
    "selection_reason": "dependency_order" | "roadmap_order" | "priority" | "parallel_tie",
    "entity":           {"entity_key": "E07", "entity_type": "epic", ...},
    "entities":         [{"entity_key": "E07", "entity_type": "epic", ...}]
  }

Keyed hierarchy-selection JSON shape:
  {
    "mode":             "hierarchy_selection",
    "action":           "select_feature" | "select_task" | "parallel_candidates",
    "root_key":         "<requested parent key>",
    "root_type":        "epic" | "feature",
    "selection_reason": "execution_order" | "priority" | "repository_order" | "parallel_tie",
    "entity":           {"entity_key": "<direct child>", ...},
    "entities":         [{"entity_key": "<direct child>", ...}]
  }

Standalone parallel-dispatch JSON shape:
  {
    "action":             "parallel_dispatch",
    "root_key":           "<collection>",
    "root_type":          "<entity type>",
    "parallel_execution": "available",
    "entities":           [<keyed dispatch responses, unchanged>],
    "prompt":             "<parallel execution guidance>"
  }

Examples:
  shark plan                           # Select the next epic root
  shark plan bugs                      # Highest-severity claimable bug tier
  shark plan change-cards              # Highest-priority claimable change-card tier
  shark plan tech-debt                 # Highest-severity claimable tech-debt tier
  shark plan E07                       # Direct feature(s) beneath the epic
  shark plan E07-F01                   # Direct task(s) beneath the feature
  shark plan E07-F01-001              # Rendered dispatch for a leaf task

Errors:
  - Unknown entity key  → exit 1
  - Entity in a state with no orchestrator action → action="pause" (not error)
	  - Internal failure rendering the prompt → exit 2 with stderr context`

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

func runPlanSprintSelection(ctx context.Context, cmd *cobra.Command, root, agent string, limit int) error {
	selector := planGetSprintSelector()
	input := services.SprintSelectionInput{AgentType: agent, Limit: limit}
	var selection *services.SprintSelection
	var err error
	if root == "sprint" {
		selection, err = selector.SelectActiveSprint(ctx, input)
	} else {
		input.SprintKey = root
		selection, err = selector.SelectSprint(ctx, input)
	}
	if err != nil {
		return err
	}
	response := SprintPlanSelectionResponse{Mode: "sprint_selection", SprintKey: selection.SprintKey, Preview: selection.Preview, PortfolioEpicKey: selection.PortfolioEpicKey, ExcludedByReason: selection.ExcludedByReason}
	switch len(selection.Items) {
	case 0:
		response.Action = "pause"
	case 1:
		response.Action = "select_item"
		response.Entity = selection.Items[0]
	default:
		response.Action = "parallel_candidates"
		response.Entities = selection.Items
	}
	return cli.OutputJSON(response)
}

func runPortfolioPlan(ctx context.Context, cmd *cobra.Command, span trace.Span, maxParallelItems int) error {
	advice, err := planGetPortfolioAdvisor().Advise(ctx)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("failed to get portfolio advice: %w", err)
	}
	if advice == nil {
		err := errors.New("portfolio advisor returned no advice")
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	plan := planGetPortfolioPlanner().Plan(advice)
	response := buildPortfolioPlanSelection(advice, plan, maxParallelItems)
	span.SetAttributes(
		attribute.String("mode", response.Mode),
		attribute.String("action", response.Action),
		attribute.Int("portfolio.candidate_count", portfolioPlanSelectionCandidateCount(response)),
		attribute.Int("portfolio.warning_count", len(response.Warnings)),
		attribute.Bool("portfolio.evidence_complete", advice.EvidenceComplete),
	)
	if err := outputPortfolioPlanSelectionJSON(cmd, response); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	return nil
}

func buildPortfolioPlanSelection(
	advice *models.PortfolioAdviceEnvelope,
	plan services.PortfolioPlan,
	maxParallelItems int,
) PortfolioPlanSelectionResponse {
	response := PortfolioPlanSelectionResponse{
		Mode:            "portfolio_selection",
		SelectionReason: plan.SelectionReason,
	}
	if len(plan.RootKeys) == 0 {
		response.Action = "pause"
		response.Reason = plan.PauseReason
		response.Warnings = append(response.Warnings, advice.Warnings...)
		response.Warnings = append(response.Warnings, advice.Ordering.Warnings...)
		return response
	}

	epicsByKey := make(map[string]models.PortfolioEpicEvidence, len(advice.Epics))
	for _, epic := range advice.Epics {
		epicsByKey[epic.Key] = epic
	}
	candidates := make([]PortfolioPlanCandidate, 0, len(plan.RootKeys))
	for _, key := range plan.RootKeys {
		epic, ok := epicsByKey[key]
		if !ok {
			continue
		}
		candidates = append(candidates, PortfolioPlanCandidate{
			EntityKey:     epic.Key,
			EntityType:    string(models.EntityTypeEpic),
			Title:         epic.Title,
			Status:        epic.Status,
			Priority:      epic.Priority,
			BusinessValue: epic.BusinessValue,
		})
	}
	if len(candidates) == 0 {
		response.Action = "pause"
		response.Reason = "selected_epic_evidence_unavailable"
		return response
	}
	candidates = candidates[:boundedParallelItemCount(len(candidates), maxParallelItems)]
	if len(candidates) == 1 {
		response.Action = "select_epic"
		response.Entity = &candidates[0]
		return response
	}
	response.Action = "parallel_candidates"
	response.ParallelExecution = "available"
	response.Entities = candidates
	return response
}

func portfolioPlanSelectionCandidateCount(response PortfolioPlanSelectionResponse) int {
	if response.Entity != nil {
		return 1
	}
	return len(response.Entities)
}

func runStandalonePlan(
	ctx context.Context,
	span trace.Span,
	collection services.StandalonePlanCollection,
	maxParallelItems int,
) error {
	plan, err := planGetStandalonePlanner().Plan(ctx, collection)
	if err != nil {
		return handlePlanResolutionError(span, "collection", string(collection), err)
	}
	if len(plan.Layers) == 0 {
		return outputPlanResult(span, standalonePlanNoWorkResponse(collection))
	}
	cache, err := newPlanAdapterCache(ctx, maxParallelItems)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	for _, layer := range plan.Layers {
		entities, err := resolvePlanStandaloneLayer(ctx, cache.nextAdapterCache, layer, maxParallelItems)
		if err != nil {
			return handlePlanResolutionError(span, "collection", string(collection), err)
		}
		switch len(entities) {
		case 0:
			continue
		case 1:
			return outputPlanResult(span, entities[0])
		default:
			batch := newParallelPlanResponse(string(collection), "collection", entities)
			prepared := preparePlanParallelForOutput(*batch)
			span.SetAttributes(
				attribute.String("mode", "collection_dispatch"),
				attribute.String("action", prepared.Action),
				attribute.Int("parallel.entity_count", len(prepared.Entities)),
			)
			return outputParallelPlanJSON(prepared)
		}
	}

	return outputPlanResult(span, standalonePlanNoWorkResponse(collection))
}

func standalonePlanNoWorkResponse(collection services.StandalonePlanCollection) NextResponse {
	return NextResponse{
		EntityKey:  string(collection),
		EntityType: standaloneCollectionEntityType(collection),
		Status:     "no_dispatchable_work",
		Action:     "pause",
	}
}

func resolvePlanStandaloneLayer(
	ctx context.Context,
	cache *nextAdapterCache,
	layer []services.StandalonePlanCandidate,
	maxParallelItems int,
) ([]NextResponse, error) {
	limit := boundedParallelItemCount(len(layer), maxParallelItems)
	entities := make([]NextResponse, 0, limit)
	for _, candidate := range layer {
		resp, err := resolveNext(ctx, cache, string(candidate.EntityType), candidate.Key, 0)
		if err != nil {
			return nil, fmt.Errorf("resolve %s %s: %w", candidate.EntityType, candidate.Key, err)
		}
		if resp.Action == "error" {
			return nil, fmt.Errorf("resolve %s %s: %s", candidate.EntityType, candidate.Key, resp.Error)
		}
		if resp.Action == "spawn_agent" {
			entities = append(entities, resp)
			if len(entities) == limit {
				break
			}
		}
	}
	return entities, nil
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

func hierarchyPlanSelectionCandidateCount(response HierarchyPlanSelectionResponse) int {
	if response.Entity != nil {
		return 1
	}
	return len(response.Entities)
}

func preparePlanNextResponseForOutput(resp NextResponse) NextResponse {
	resp = annotateUnresolvedPlaceholders(resp)
	warnUnresolvedPlaceholdersToStderr(resp)
	return resp
}

func preparePlanParallelForOutput(batch ParallelPlanResponse) ParallelPlanResponse {
	for i := range batch.Entities {
		batch.Entities[i] = preparePlanNextResponseForOutput(batch.Entities[i])
	}
	return batch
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

func parseStandaloneCollection(value string) (services.StandalonePlanCollection, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "bugs":
		return services.StandalonePlanBugs, true
	case "change-cards", "changes":
		return services.StandalonePlanChangeCards, true
	case "tech-debt", "tech-debts":
		return services.StandalonePlanTechDebt, true
	default:
		return "", false
	}
}

func standaloneCollectionEntityType(collection services.StandalonePlanCollection) string {
	switch collection {
	case services.StandalonePlanBugs:
		return string(models.EntityTypeBug)
	case services.StandalonePlanChangeCards:
		return string(models.EntityTypeChange)
	case services.StandalonePlanTechDebt:
		return string(models.EntityTypeTechDebt)
	default:
		return "unknown"
	}
}

func newParallelPlanResponse(rootKey, rootType string, entities []NextResponse) *ParallelPlanResponse {
	return &ParallelPlanResponse{
		Action:            "parallel_dispatch",
		RootKey:           rootKey,
		RootType:          rootType,
		ParallelExecution: "available",
		Entities:          entities,
		Prompt:            parallelPlanPrompt,
	}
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

// tryPlanHierarchy owns one-level hierarchy selection for the "cascade" verb.
// It returns direct features beneath an epic or direct tasks beneath a
// feature as a selection envelope — it never resolves a selected child's own
// dispatch response or recurses into it.
//
// When all children are non-dispatchable, the parent normally pauses. The one
// exception is when the service can prove there were children and every one of
// them is terminal; in that case the parent is auto-advanced one configured
// step and the shared resolver recurses on the same entity so feature/epic
// workflows move into code_review/completed instead of stalling at 100% child
// completion.
func tryPlanHierarchy(
	ctx context.Context,
	cache *planAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	depth int,
	resp NextResponse,
	nextInfo *services.NextStatusInfo,
	transitioner runner.EntityTransitioner,
) (NextResponse, error) {
	childrenState, err := planDescribeDispatchableChildren(ctx, entityType, normalizedKey)
	if err != nil {
		return NextResponse{}, fmt.Errorf("plan hierarchy lookup failed for %s: %w", normalizedKey, err)
	}
	selected, reason := selectPlanChildTier(planFilterSelectableChildren(entityType, childrenState.Children))
	if len(selected) > 0 {
		selection := buildHierarchyPlanSelection(
			normalizedKey,
			entityType,
			selected,
			reason,
			cache.maxParallelItems,
		)
		resp.selection = &selection
		return resp, nil
	}
	if childrenState.TotalChildren > 0 && childrenState.NonTerminalChildren == 0 {
		return autoAdvanceCascadeParent(
			ctx,
			cache.nextAdapterCache,
			strategy,
			entityType,
			normalizedKey,
			depth,
			resp,
			nextInfo,
			transitioner,
		)
	}
	// All children either non-dispatchable or absent — pause the parent.
	resp.Action = "pause"
	return resp, nil
}

type planChildTierIdentity struct {
	dimension string
	value     int
}

func planChildTier(
	child services.PlanHierarchyChild,
) (planChildTierIdentity, string) {
	if child.ExecutionOrder != nil {
		return planChildTierIdentity{
			dimension: "execution_order",
			value:     *child.ExecutionOrder,
		}, "execution_order"
	}
	if child.EntityType == models.EntityTypeTask && child.Priority != nil {
		return planChildTierIdentity{
			dimension: "priority",
			value:     *child.Priority,
		}, "priority"
	}
	return planChildTierIdentity{dimension: "repository_order"}, "repository_order"
}

func selectPlanChildTier(children []services.PlanHierarchyChild) ([]services.PlanHierarchyChild, string) {
	if len(children) == 0 {
		return []services.PlanHierarchyChild{}, ""
	}
	firstTier, reason := planChildTier(children[0])
	end := 1
	for end < len(children) {
		tier, _ := planChildTier(children[end])
		if tier != firstTier {
			break
		}
		end++
	}
	selected := children[:end]
	if len(selected) > 1 {
		reason = "parallel_tie"
	}
	return selected, reason
}

func buildHierarchyPlanSelection(
	rootKey, rootType string,
	children []services.PlanHierarchyChild,
	reason string,
	maxParallelItems int,
) HierarchyPlanSelectionResponse {
	response := HierarchyPlanSelectionResponse{
		Mode:            "hierarchy_selection",
		RootKey:         rootKey,
		RootType:        rootType,
		SelectionReason: reason,
	}
	children = children[:boundedParallelItemCount(len(children), maxParallelItems)]
	candidates := make([]HierarchyPlanCandidate, 0, len(children))
	for _, child := range children {
		candidates = append(candidates, HierarchyPlanCandidate{
			EntityKey:      child.Key,
			EntityType:     string(child.EntityType),
			Title:          child.Title,
			Status:         child.Status,
			ExecutionOrder: child.ExecutionOrder,
			Priority:       child.Priority,
		})
	}
	if len(candidates) == 1 {
		response.Action = "select_" + candidates[0].EntityType
		response.Entity = &candidates[0]
		return response
	}
	response.Action = "parallel_candidates"
	response.ParallelExecution = "available"
	response.Entities = candidates
	return response
}

func describePlanDispatchableChildren(ctx context.Context, entityType, key string) (services.PlanHierarchyChildrenState, error) {
	return cli.GetPlanHierarchyService().DescribeChildren(ctx, entityType, key)
}

// describePlanCandidateEdges loads dependency/blocker/link edges for already
// selected candidates of one entity type. `shark plan` never calls this — its
// selection output stays edge-less; keyed fork callers do.
func describePlanCandidateEdges(
	ctx context.Context,
	entityType string,
	keys []string,
) (map[string]services.PlanHierarchyEdges, error) {
	return cli.GetPlanHierarchyService().DescribeChildEdges(ctx, entityType, keys)
}

// applyCandidateEdges attaches loaded edges to an existing hierarchy selection,
// covering both envelope shapes: the singleton Entity pointer and the
// parallel_candidates Entities slice.
//
// edges must be keyed by canonical entity key, which is what
// PlanHierarchyService.DescribeChildEdges returns. Candidates with no entry are
// left edge-less rather than zeroed, so a partial edge load never silently
// rewrites a candidate that already carries edges.
func applyCandidateEdges(
	response *HierarchyPlanSelectionResponse,
	edges map[string]services.PlanHierarchyEdges,
) {
	if response == nil || len(edges) == 0 {
		return
	}
	if response.Entity != nil {
		applyCandidateEdgesTo(response.Entity, edges)
	}
	for index := range response.Entities {
		applyCandidateEdgesTo(&response.Entities[index], edges)
	}
}

func applyCandidateEdgesTo(
	candidate *HierarchyPlanCandidate,
	edges map[string]services.PlanHierarchyEdges,
) {
	found, ok := edges[candidate.EntityKey]
	if !ok {
		return
	}
	candidate.DependsOn = toCandidateEdges(found.DependsOn)
	candidate.Blocks = toCandidateEdges(found.Blocks)
	candidate.Links = toCandidateEdges(found.Links)
	candidate.Warnings = toCandidateEdgeWarnings(found.Warnings)
}

// toCandidateEdges returns nil for an empty input so the omitempty json tags
// keep an edge-free candidate byte-identical to its pre-edges shape.
func toCandidateEdges(edges []services.PlanHierarchyEdge) []CandidateEdge {
	if len(edges) == 0 {
		return nil
	}
	converted := make([]CandidateEdge, 0, len(edges))
	for _, edge := range edges {
		converted = append(converted, CandidateEdge{
			Key:    edge.Key,
			Status: edge.Status,
			Type:   edge.Type,
		})
	}
	return converted
}

func toCandidateEdgeWarnings(warnings []services.PlanHierarchyEdgeWarning) []CandidateEdgeWarning {
	if len(warnings) == 0 {
		return nil
	}
	converted := make([]CandidateEdgeWarning, 0, len(warnings))
	for _, warning := range warnings {
		converted = append(converted, CandidateEdgeWarning{
			Code:             warning.Code,
			Direction:        warning.Direction,
			RelationshipID:   warning.RelationshipID,
			EndpointType:     string(warning.EndpointType),
			EndpointID:       warning.EndpointID,
			RelationshipType: string(warning.RelationshipType),
		})
	}
	return converted
}

func outputParallelPlanJSON(resp ParallelPlanResponse) error {
	out, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal parallel plan response: %w", err)
	}
	fmt.Println(string(out))
	return nil
}

func outputHierarchyPlanSelectionJSON(response HierarchyPlanSelectionResponse) error {
	out, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal hierarchy plan selection: %w", err)
	}
	fmt.Println(string(out))
	return nil
}

func outputPortfolioPlanSelectionJSON(cmd *cobra.Command, response PortfolioPlanSelectionResponse) error {
	out, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal portfolio plan selection: %w", err)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), string(out)); err != nil {
		return fmt.Errorf("failed to write portfolio plan selection: %w", err)
	}
	return nil
}
