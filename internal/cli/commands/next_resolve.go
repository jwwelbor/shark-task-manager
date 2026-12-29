package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

type entityResolutionMode uint8

const (
	nextResolutionMode entityResolutionMode = iota
	planResolutionMode
)

type entityResolutionStrategy struct {
	mode         entityResolutionMode
	commandLabel string
	nextCache    *nextAdapterCache
	planCache    *planAdapterCache
}

func nextResolutionStrategy(cache *nextAdapterCache) entityResolutionStrategy {
	return entityResolutionStrategy{mode: nextResolutionMode, commandLabel: "next", nextCache: cache}
}

func planResolutionStrategy(cache *planAdapterCache) entityResolutionStrategy {
	installPlanOverlay(cache.nextAdapterCache)
	return entityResolutionStrategy{
		mode: planResolutionMode, commandLabel: "plan", planCache: cache,
	}
}

// installPlanOverlay makes every later automatic hop on cache virtual, which is
// what keeps a `shark plan` read from writing status or history.
func installPlanOverlay(cache *nextAdapterCache) {
	if cache.planOverlay == nil {
		cache.planOverlay = newPlanOverlay()
		cache.planOverlay.validator = cache.previewValidator
	}
}

func (s entityResolutionStrategy) resolveCascade(
	ctx context.Context,
	entityType, normalizedKey string,
	depth int,
	resp NextResponse,
	nextInfo *services.NextStatusInfo,
	transitioner runner.EntityTransitioner,
) (NextResponse, error) {
	switch s.mode {
	case nextResolutionMode:
		if s.nextCache == nil {
			return NextResponse{}, fmt.Errorf("next resolution strategy requires a next adapter cache")
		}
		return tryCascadeCandidates(
			ctx,
			s.nextCache,
			s,
			s.nextCache.surfaceForks,
			entityType,
			normalizedKey,
			depth,
			resp,
			nextInfo,
			transitioner,
		)
	case planResolutionMode:
		if s.planCache == nil {
			return NextResponse{}, fmt.Errorf("plan resolution strategy requires a plan cache")
		}
		return tryPlanHierarchy(
			ctx, s.planCache, s, entityType, normalizedKey, depth, resp, nextInfo, transitioner,
		)
	default:
		return NextResponse{}, fmt.Errorf("unknown entity resolution strategy %d", s.mode)
	}
}

// resolveNext is the top-level and child-recursion entry point for `shark
// next`. The shared resolver keeps all non-cascade behavior identical to
// keyed `shark plan`; the explicit strategy retains next's sequential/fan-out
// cascade policy.
func resolveNext(ctx context.Context, cache *nextAdapterCache, entityType, normalizedKey string, depth int) (NextResponse, error) {
	return resolveEntity(
		ctx, cache, nextResolutionStrategy(cache), entityType, normalizedKey, depth,
	)
}

// resolveEntity is the shared per-entity status/action/prompt pipeline for
// keyed next and plan. Only a populated cascade action is delegated to the
// command-specific strategy; same-entity recursion retains that strategy.
func resolveEntity(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	depth int,
) (NextResponse, error) {
	if depth > maxCascadeDepth {
		return NextResponse{
			EntityKey:      normalizedKey,
			EntityType:     entityType,
			Action:         "error",
			Error:          fmt.Sprintf("cascade depth limit (%d) exceeded — likely a misconfigured workflow", maxCascadeDepth),
			ResultContract: configworkflow.ResultContractLegacy,
		}, nil
	}

	// Step 2: Resolve the per-entity-type adapter triple (transitioner,
	// placeholder generator, narrowed action service) from the per-invocation
	// cache. On a cold cache the first call for each entity type does the
	// construction work; subsequent recursion hops on the same type are O(1)
	// map lookups (TD-020). Using the same triple as `run` keeps `next` and
	// `run` semantically identical at the per-step level — the only difference
	// is who owns the loop.
	a, err := cache.get(ctx, entityType)
	if err != nil {
		return NextResponse{}, err
	}
	resp, nextInfo, done, err := resolveNextStatus(ctx, cache, strategy, entityType, normalizedKey, a)
	if done {
		return resp, err
	}
	return resolveNextAction(ctx, cache, strategy, depth, a, nextInfo, resp)
}

func resolveNextStatus(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, entityType, normalizedKey string, a *nextAdapters) (NextResponse, *services.NextStatusInfo, bool, error) {
	nextInfo, err := a.transitioner.GetNextStatus(ctx, normalizedKey)
	if err != nil {
		return NextResponse{}, nil, true, fmt.Errorf("failed to read status for %s: %w", normalizedKey, err)
	}
	currentStatus := nextInfo.CurrentStatus
	if err := validateBugNextWorkflow(cache, strategy, entityType); err != nil {
		return NextResponse{}, nil, true, err
	}

	resp := NextResponse{
		EntityKey:      normalizedKey,
		EntityType:     entityType,
		Status:         currentStatus,
		ResultContract: resolvedResultContract(nextInfo),
		OutcomeRoles:   nextInfo.OutcomeRoles,
	}
	if terminal, done := terminalNextResponse(entityType, currentStatus, nextInfo, resp); done {
		return terminal, nil, true, nil
	}
	// A live lease is an operational dispatch boundary, not a terminal
	// workflow state. Pause a competing keyed-next caller, while preserving
	// the non-terminal NextStatusInfo used by the owning parent to advance and
	// release its worker stage.
	if nextInfo.IsClaimed {
		resp.Action = "pause"
		return resp, nil, true, nil
	}

	// Keyed next alone owns the F03 dispatch gate. Planning remains advisory;
	// it deliberately reuses this resolver without turning ordinary planning
	// reads into a blocking surface. The check occurs after identity/status are
	// known and before placeholders, action/prompt work, or cascade traversal.
	if strategy.mode != nextResolutionMode {
		return resp, nextInfo, false, nil
	}
	if paused, err := nextDispatchPause(ctx, cache, models.EntityType(entityType), normalizedKey, &resp); paused || err != nil {
		return resp, nil, true, err
	}
	return resp, nextInfo, false, nil
}

// nextDispatchPause applies keyed next's pre-dispatch pauses: a blocking
// Question, then the native rework stop. Both run before any auto-advance,
// claim or prompt work.
func nextDispatchPause(ctx context.Context, cache *nextAdapterCache, entityType models.EntityType, key string, resp *NextResponse) (bool, error) {
	if cache.questionBlocker != nil {
		block, err := cache.questionBlocker.Check(ctx, entityType, key)
		if err != nil {
			return true, fmt.Errorf("check Question block for %s: %w", key, err)
		}
		if block != nil {
			resp.Action, resp.QuestionBlock = action.ActionPause, block
			return true, nil
		}
	}
	if cache.reworkStop == nil {
		return false, nil
	}
	stop, err := cache.reworkStop.Evaluate(ctx, entityType, key)
	if err != nil || !stop.ShouldPause {
		return err != nil, wrapReworkStopErr(key, err)
	}
	resp.Action, resp.ReworkStop = action.ActionPause, &stop
	return true, nil
}

func wrapReworkStopErr(key string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("check rework stop for %s: %w", key, err)
}

func terminalNextResponse(entityType, currentStatus string, nextInfo *services.NextStatusInfo, resp NextResponse) (NextResponse, bool) {
	// Terminal status: nothing to dispatch.
	if nextInfo.IsTerminal || isArchivedStatus(entityType, currentStatus) {
		if isArchivedStatus(entityType, currentStatus) {
			resp.Action = "archive"
		} else {
			resp.Action = "pause"
		}
		return resp, true
	}
	return resp, false
}

func resolveNextAction(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, depth int, a *nextAdapters, nextInfo *services.NextStatusInfo, resp NextResponse) (NextResponse, error) {
	entityType, normalizedKey := resp.EntityType, resp.EntityKey
	var err error
	// Step 5: Generate placeholders for template rendering. The agent body
	// and instruction template both consume this map; AugmentPlaceholderAliases
	// adds the dash-form and shorthand keys agent files use (e.g. `<task-id>`
	// resolves against `task_id`).
	var vars map[string]string
	if a.generator != nil {
		vars, err = a.generator.GeneratePlaceholders(ctx, normalizedKey)
		if err != nil {
			return NextResponse{}, fmt.Errorf("failed to generate placeholders for %s: %w", normalizedKey, err)
		}
	}
	if vars == nil {
		vars = map[string]string{}
	}
	templates.AugmentPlaceholderAliases(vars)

	// Resolve harness identity (spec.md §3.2/§3.4 AC-T2) and merge it into
	// vars before the template renders, so `{{if isClaude .harness}}`
	// branches see real values. All three vars keys are always present —
	// HarnessIdentity.Vars() never omits a key, even when unresolved
	// (D-F01-07) — and resp.Harness/Version/Model mirror the resolution onto
	// the wire response (`omitempty` keeps an unresolved run byte-identical
	// to today's JSON, REQ-NF-001).
	identity, hErr := services.MergeResolvedHarness(ctx, cache.harnessResolver, entityType, normalizedKey, cache.harnessOverride, vars)
	if hErr != nil {
		// HarnessResolver.Resolve is documented to always return a nil
		// error (claim-read failures degrade internally per D-F01-05);
		// this branch exists only to fail loudly if that contract is
		// ever violated, rather than silently dropping the error.
		return NextResponse{}, fmt.Errorf("failed to resolve harness identity for %s: %w", normalizedKey, hErr)
	}
	resp.Harness = identity.Type
	resp.HarnessVersion = identity.Version
	resp.HarnessModel = identity.Model
	// Always present (D-F01-07 / REQ-F-011): updated by resolveNextStepRoute
	// before template rendering for dispatch actions, empty otherwise.
	vars["model_class"] = ""

	return populateNextAction(ctx, cache, strategy, depth, a, nextInfo, vars, resp)
}

func canonicalNextInfoKey(fallback string, info *services.NextStatusInfo) string {
	if info != nil && strings.TrimSpace(info.EntityKey) != "" {
		return info.EntityKey
	}
	return fallback
}

func populateNextAction(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, depth int, a *nextAdapters, nextInfo *services.NextStatusInfo, vars map[string]string, resp NextResponse) (NextResponse, error) {
	entityType, normalizedKey, currentStatus := resp.EntityType, resp.EntityKey, resp.Status
	routeKey := canonicalNextInfoKey(normalizedKey, nextInfo)
	decision, degraded, err := resolveNextStepRoute(ctx, cache, strategy, a, entityType, routeKey, currentStatus, vars, &resp)
	if err != nil {
		return NextResponse{}, err
	}
	if degraded {
		return resp, nil
	}

	populated, err := a.actionSvc.GetStatusActionPopulated(ctx, currentStatus, vars)
	if err != nil {
		if isStatusNotFoundError(err) {
			degradeUnknownNextStatus(strategy, currentStatus, entityType, &resp)
			return resp, nil
		}
		return NextResponse{}, fmt.Errorf("failed to populate action for status %q: %w", currentStatus, err)
	}

	if populated == nil {
		resp.Action = "pause"
		return resp, nil
	}

	internalAction := strings.TrimSpace(populated.Action)
	if actionRequiresInstruction(internalAction) && strings.TrimSpace(populated.Instruction) == "" {
		return NextResponse{}, fmt.Errorf("workflow action for %s status %q rendered an empty instruction; check the configured prompt path/template", normalizedKey, currentStatus)
	}
	if internalAction == "cascade" {
		return strategy.resolveCascade(
			ctx, entityType, normalizedKey, depth, resp, nextInfo, a.transitioner,
		)
	}

	return finalizeNextAction(ctx, cache, strategy, depth, a, nextInfo, vars, resp, internalAction, populated, decision)
}

func resolveNextStepRoute(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	a *nextAdapters,
	entityType, normalizedKey, currentStatus string,
	vars map[string]string,
	resp *NextResponse,
) (*routing.Decision, bool, error) {
	if cache == nil || cache.routeService == nil {
		return nil, false, nil
	}
	rawAction, err := a.actionSvc.GetStatusAction(ctx, currentStatus)
	if err != nil {
		if isStatusNotFoundError(err) {
			degradeUnknownNextStatus(strategy, currentStatus, entityType, resp)
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("failed to get action for status %q: %w", currentStatus, err)
	}
	if !nextActionDispatches(rawAction) {
		return nil, false, nil
	}
	dec, err := cache.routeService.Resolve(ctx, services.RouteRequest{
		EntityType:        entityType,
		EntityKey:         normalizedKey,
		Step:              currentStatus,
		Action:            rawAction,
		Override:          cache.routeOverride,
		AllowSameModel:    cache.allowSameModel,
		AllowSameModelSet: cache.allowSameModelSet,
	})
	if err != nil {
		return nil, false, fmt.Errorf("failed to resolve route for %s (%s): %w", normalizedKey, currentStatus, err)
	}
	if dec.Block != nil {
		resp.Action = action.ActionPause
		resp.RouteBlock = dec.Block
		return nil, true, nil
	}
	vars["model_class"] = dec.Class
	return &dec, false, nil
}

func degradeUnknownNextStatus(strategy entityResolutionStrategy, currentStatus, entityType string, resp *NextResponse) {
	fmt.Fprintf(
		os.Stderr,
		"[shark %s] warning: status %q is not defined in the workflow configuration for entity type %q — treating as pause (B022)\n",
		strategy.commandLabel,
		currentStatus,
		entityType,
	)
	resp.Action = "pause"
	resp.Error = fmt.Sprintf("status %q is not defined in the workflow configuration; this may be a legacy status that has been removed", currentStatus)
}

func finalizeNextAction(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, depth int, a *nextAdapters, nextInfo *services.NextStatusInfo, vars map[string]string, resp NextResponse, internalAction string, populated *action.PopulatedAction, decision *routing.Decision) (NextResponse, error) {
	entityType, normalizedKey := resp.EntityType, resp.EntityKey
	applyNextRouteBeforeWire(cache, populated, decision)
	wireResp, handled, err := applyWireAction(
		ctx, cache, strategy, entityType, normalizedKey, depth,
		internalAction, populated, nextInfo, a.transitioner, resp,
	)
	if err != nil || handled {
		return wireResp, err
	}
	resp = wireResp
	applyNextRouteAfterWire(&resp, decision)
	if entityType == string(models.EntityTypeQuestion) {
		resp.CurrentResponder = vars["current_responder"]
	}
	if clearQuestionNonDispatch(&resp, entityType) {
		return resp, nil
	}
	return finishNextPrompt(ctx, cache, strategy, resp, vars)
}

func applyNextRouteBeforeWire(cache *nextAdapterCache, populated *action.PopulatedAction, decision *routing.Decision) {
	if decision != nil && cache != nil && cache.routeService != nil {
		cache.routeService.Apply(populated, *decision)
	}
}

func applyNextRouteAfterWire(resp *NextResponse, decision *routing.Decision) {
	if decision != nil && resp.Action == action.ActionSpawnAgent {
		applyDecisionToNextResponse(resp, *decision)
	}
}

func clearQuestionNonDispatch(resp *NextResponse, entityType string) bool {
	if entityType != "question" || (resp.Action != action.ActionPause && resp.Action != action.ActionArchive) {
		return false
	}
	resp.AgentType = ""
	resp.Provider = ""
	resp.Model = ""
	resp.Effort = ""
	resp.Prompt = ""
	return true
}

func finishNextPrompt(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, resp NextResponse, vars map[string]string) (NextResponse, error) {
	entityType, normalizedKey, currentStatus := resp.EntityType, resp.EntityKey, resp.Status
	// Step 9: Auto-inline the agent body so the harness receives the agent
	// persona / config alongside the action prompt. attachAgentBody runs
	// the agent-body region through RenderAndLintAgentBody, which fails
	// loudly if any `<token>` is unmapped — the lint that used to live as
	// a post-render guard on the whole prompt, now scoped to just the
	// agent body region.
	attached, err := assembleDispatchPrompt(resp.Prompt, resp.AgentType, vars)
	if err != nil {
		return NextResponse{}, err
	}
	resp.Prompt = attached
	resp.Prompt, err = enrichBugNextPrompt(ctx, cache, strategy, entityType, normalizedKey, currentStatus, resp.Prompt)
	if err != nil {
		return NextResponse{}, err
	}

	// Hash the fully assembled prompt — post-assembly, including the
	// ownership preamble and agent body (D-004) — so PromptSHA256/PromptBytes
	// always describe exactly what the harness receives and what --prompt-out
	// writes. Computed once here; runNext's OTel span attribute and the
	// --prompt-out write both reuse resp.Prompt/resp.PromptBytes rather than
	// re-hashing or re-measuring (REQ-NF-007).
	sum := sha256.Sum256([]byte(resp.Prompt))
	resp.PromptSHA256 = hex.EncodeToString(sum[:])
	resp.PromptBytes = len(resp.Prompt)

	return resp, nil
}

func validateBugNextWorkflow(cache *nextAdapterCache, strategy entityResolutionStrategy, entityType string) error {
	if strategy.mode != nextResolutionMode || entityType != "bug" || cache.bugWorkflow == nil {
		return nil
	}
	if err := configworkflow.ValidateBugEvidenceRoutes(cache.bugWorkflow); err != nil {
		return fmt.Errorf("invalid bug workflow: %w", err)
	}
	return nil
}

func enrichBugNextPrompt(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, entityType, key, status, prompt string) (string, error) {
	if strategy.mode != nextResolutionMode || entityType != "bug" || cache.bugWorkflow == nil {
		return prompt, nil
	}
	prompt, err := bugParentProjectInstructions(ctx, prompt, cache.bugWorkingDir)
	if err != nil {
		return "", fmt.Errorf("resolve parent project for %s: %w", key, err)
	}
	return prompt, nil
}

// resolvedResultContract returns nextInfo's REQ-F-006 result_contract,
// defaulting to "legacy" when nil or unset — e.g. a NextStatusInfo built by
// a caller that predates the field (Question's handoff literals in
// question_service.go) or a legacy (non-route-based) workflow. This keeps
// the "always populated, legacy by default" wire contract even though not
// every NextStatusInfo constructor sets ResultContract explicitly.
func resolvedResultContract(nextInfo *services.NextStatusInfo) string {
	if nextInfo == nil || nextInfo.ResultContract == "" {
		return configworkflow.ResultContractLegacy
	}
	return nextInfo.ResultContract
}

func actionRequiresInstruction(internalAction string) bool {
	return internalAction == action.ActionSpawnAgent || internalAction == action.ActionCheckOrResume
}
