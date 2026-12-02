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
	if cache.nextAdapterCache.planOverlay == nil {
		cache.nextAdapterCache.planOverlay = newPlanOverlay()
	}
	return entityResolutionStrategy{
		mode: planResolutionMode, commandLabel: "plan", planCache: cache,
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
	// REQ-F-004 cascade wiring (T-E34-F08-008): the epic `active` step's
	// cascade action captures the epic's integration-run base commit here —
	// this is the confirmed real handler for `action: cascade` (see this
	// function's callers in resolveEntity). Scoped to keyed `shark next`
	// dispatch only: `shark plan` (planResolutionMode) is a read-only
	// advisory surface and must never side-effect the filesystem, and
	// scoped to entityType == epic so a nested feature-level cascade (e.g.
	// a feature's own `active` step cascading into tasks) never re-fires
	// it for the wrong entity.
	//
	// UAT rework round 2, Finding 1 (uat-20260905-142000-E34-F08.md): a
	// CaptureBase failure — of ANY kind, including an ordinary I/O or git
	// error (e.g. the project root is not a git repository, so `git
	// rev-parse HEAD` fails) and not only a *integration.CorruptRunError —
	// must stop this cascade from ever dispatching a feature under this
	// epic. The previous fix here treated an ordinary error as a
	// best-effort side channel (mirroring services' indexEntityIfConfigured
	// / search_indexer.go) and let dispatch proceed regardless; that
	// silently produced exactly the state REQ-F-004 forbids — feature work
	// dispatched with no integration base ever captured, so the
	// terminal-transition hook in feature_service.go later finds no
	// IntegrationRun and records nothing, either. run.go states the
	// governing principle for this whole feature's fail-closed posture:
	// "the parent cannot acknowledge active entry or dispatch a feature
	// until head and note reconcile" (architecture.md "Epic integration
	// candidate identity") — that applies just as much to the base capture
	// itself as it does to RegisterRun's own reconciliation. There is no
	// carve-out for a git-less project: spec.md's REQ-F-004 has no such
	// exception, and a project that can never resolve a base commit can
	// never produce integration_review's required evidence anyway, so
	// blocking the cascade until an operator resolves the underlying
	// condition (initializes git, fixes permissions, or otherwise makes
	// CaptureBase succeed) is the correct fail-closed behavior rather than
	// a silent, permanently-unauditable gap.
	//
	// This still costs a stderr warning line per corrupt-run failure (kept
	// from the prior fix, since a corrupt run file is a genuinely
	// exceptional, non-recurring state) and a durable, deduped epic-level
	// `review-finding` note via nextRecordCaptureFailureNote for every
	// failure kind (nextIntegrationCaptureFailureNoteExists keeps a
	// persistently-failing epic — e.g. one with no git repository, which
	// CaptureBase is invoked against on every cascade attempt per this
	// function's own idempotent-call convention — from accumulating a new
	// note on every `shark next` poll).
	//
	// This capture-or-block call is shared verbatim with `shark run`'s
	// cascade path (cascadeIntegrationGuard in
	// run_cascade_integration_guard.go, wired via
	// runner.RunControllerDeps.IntegrationGuard) — see
	// ensureEpicIntegrationBaseCaptured's doc comment (UAT round-3 rejection
	// Finding 1; docs/plan/tech-debt/TD-208.md).
	if s.mode == nextResolutionMode && entityType == string(models.EntityTypeEpic) {
		if err := ensureEpicIntegrationBaseCaptured(ctx, s.commandLabel, normalizedKey); err != nil {
			resp.Action = "pause"
			resp.Error = fmt.Sprintf(
				"integration base capture failed for epic %s: %v — the epic cascade is blocked (no feature will be dispatched under this epic) until the underlying condition is resolved; see `shark epic notes %s` for the durable finding",
				normalizedKey, err, normalizedKey,
			)
			return resp, nil
		}
	}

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

	step, final, err := loadEntityStep(ctx, cache, strategy, entityType, normalizedKey)
	if err != nil {
		return NextResponse{}, err
	}
	if final {
		return step.resp, nil
	}
	resp := step.resp
	vars, err := buildDispatchVars(ctx, cache, entityType, normalizedKey, step.adapters, &resp)
	if err != nil {
		return NextResponse{}, err
	}
	populated, final, err := populateStepAction(ctx, strategy, step.adapters, entityType, vars, &resp)
	if err != nil {
		return NextResponse{}, err
	}
	if final {
		return resp, nil
	}

	return routePopulatedAction(ctx, cache, strategy, step, depth, vars, populated, resp)
}

// routePopulatedAction sends a populated action down the cascade, wire-action
// or simple-dispatch path.
func routePopulatedAction(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	step entityStep,
	depth int,
	vars map[string]string,
	populated *action.PopulatedAction,
	resp NextResponse,
) (NextResponse, error) {
	entityType, normalizedKey, nextInfo := resp.EntityType, resp.EntityKey, step.nextInfo
	// Cascade resolution. The YAML's "cascade" verb must never reach the
	// harness — the engine traverses down to the first dispatchable child
	// here, then returns that child's dispatch step.
	internalAction := strings.TrimSpace(populated.Action)
	if actionRequiresInstruction(internalAction) && strings.TrimSpace(populated.Instruction) == "" {
		return NextResponse{}, fmt.Errorf("workflow action for %s status %q rendered an empty instruction; check the configured prompt path/template", normalizedKey, resp.Status)
	}
	if internalAction == "cascade" {
		return strategy.resolveCascade(
			ctx, entityType, normalizedKey, depth, resp, nextInfo, step.adapters.transitioner,
		)
	}

	// Verb normalization + action application. The YAML's internal verb
	// vocabulary is richer than the harness wire vocabulary {spawn_agent,
	// pause, archive}. applyWireAction maps onto the wire set and handles
	// the special-case branches (advance_and_recurse, error) inline.
	wireResp, handled, err := applyWireAction(
		ctx, cache, strategy, entityType, normalizedKey, depth,
		internalAction, populated, nextInfo, step.adapters.transitioner, resp,
	)
	if err != nil {
		return NextResponse{}, err
	}
	if handled {
		return wireResp, nil
	}
	return finishDispatchResponse(ctx, cache, strategy, entityType, normalizedKey, vars, wireResp)
}

// entityStep is the status snapshot resolveEntity builds before any placeholder
// or action work.
type entityStep struct {
	resp     NextResponse
	adapters *nextAdapters
	nextInfo *services.NextStatusInfo
}

// loadEntityStep resolves the per-entity-type adapter triple from the
// per-invocation cache (TD-020), reads the current status, and detects the
// terminal, archived, claimed and Question-held states. final reports that
// step.resp is the complete answer.
func loadEntityStep(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
) (entityStep, bool, error) {
	a, err := cache.get(ctx, entityType)
	if err != nil {
		return entityStep{}, true, err
	}
	nextInfo, err := a.transitioner.GetNextStatus(ctx, normalizedKey)
	if err != nil {
		return entityStep{}, true, fmt.Errorf("failed to read status for %s: %w", normalizedKey, err)
	}
	currentStatus := nextInfo.CurrentStatus
	if err := validateBugNextWorkflow(cache, strategy, entityType); err != nil {
		return entityStep{}, true, err
	}
	resp := NextResponse{
		EntityKey:      normalizedKey,
		EntityType:     entityType,
		Status:         currentStatus,
		ResultContract: resolvedResultContract(nextInfo),
		OutcomeRoles:   nextInfo.OutcomeRoles,
	}
	step := entityStep{resp: resp, adapters: a, nextInfo: nextInfo}
	// Terminal status: nothing to dispatch.
	if nextInfo.IsTerminal || isArchivedStatus(entityType, currentStatus) {
		step.resp.Action = "pause"
		if isArchivedStatus(entityType, currentStatus) {
			step.resp.Action = "archive"
		}
		return step, true, nil
	}
	// A live lease is an operational dispatch boundary, not a terminal
	// workflow state. Pause a competing keyed-next caller, while preserving
	// the non-terminal NextStatusInfo used by the owning parent to advance and
	// release its worker stage.
	if nextInfo.IsClaimed {
		step.resp.Action = "pause"
		return step, true, nil
	}
	final, err := checkQuestionHold(ctx, cache, strategy, entityType, normalizedKey, &step)
	return step, final, err
}

// checkQuestionHold applies keyed next's F03 dispatch gate. Planning remains
// advisory; it deliberately reuses this resolver without turning ordinary
// planning reads into a blocking surface. The check occurs after identity and
// status are known and before placeholders, action/prompt work, or cascade
// traversal.
func checkQuestionHold(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	step *entityStep,
) (bool, error) {
	if strategy.mode != nextResolutionMode || cache.questionBlocker == nil {
		return false, nil
	}
	block, err := cache.questionBlocker.Check(ctx, models.EntityType(entityType), normalizedKey)
	if err != nil {
		return true, fmt.Errorf("check Question block for %s: %w", normalizedKey, err)
	}
	if block == nil {
		return false, nil
	}
	step.resp.Action = action.ActionPause
	step.resp.QuestionBlock = block
	return true, nil
}

// buildDispatchVars generates the placeholder map consumed by the agent body
// and instruction template (AugmentPlaceholderAliases adds the dash-form and
// shorthand keys agent files use), then merges the resolved harness identity
// into it (spec.md §3.2/§3.4 AC-T2) and mirrors that identity onto resp.
func buildDispatchVars(
	ctx context.Context,
	cache *nextAdapterCache,
	entityType, normalizedKey string,
	a *nextAdapters,
	resp *NextResponse,
) (map[string]string, error) {
	var vars map[string]string
	if a.generator != nil {
		var err error
		vars, err = a.generator.GeneratePlaceholders(ctx, normalizedKey)
		if err != nil {
			return nil, fmt.Errorf("failed to generate placeholders for %s: %w", normalizedKey, err)
		}
	}
	if vars == nil {
		vars = map[string]string{}
	}
	templates.AugmentPlaceholderAliases(vars)

	// All three vars keys are always present — HarnessIdentity.Vars() never
	// omits a key, even when unresolved (D-F01-07) — and
	// resp.Harness/Version/Model mirror the resolution onto the wire response
	// (`omitempty` keeps an unresolved run byte-identical, REQ-NF-001).
	identity, hErr := services.MergeResolvedHarness(ctx, cache.harnessResolver, entityType, normalizedKey, cache.harnessOverride, vars)
	if hErr != nil {
		// HarnessResolver.Resolve is documented to always return a nil
		// error (claim-read failures degrade internally per D-F01-05);
		// this branch exists only to fail loudly if that contract is
		// ever violated, rather than silently dropping the error.
		return nil, fmt.Errorf("failed to resolve harness identity for %s: %w", normalizedKey, hErr)
	}
	resp.Harness = identity.Type
	resp.HarnessVersion = identity.Version
	resp.HarnessModel = identity.Model
	return vars, nil
}

// populateStepAction renders the status action (template rendered + skills
// inlined). Graceful degradation (B022): a status that the workflow YAML does
// not define (e.g. a removed legacy "in_approval") is a terminal pause with a
// stderr warning, not a crash. final reports that resp is the complete answer.
func populateStepAction(
	ctx context.Context,
	strategy entityResolutionStrategy,
	a *nextAdapters,
	entityType string,
	vars map[string]string,
	resp *NextResponse,
) (*action.PopulatedAction, bool, error) {
	currentStatus := resp.Status
	populated, err := a.actionSvc.GetStatusActionPopulated(ctx, currentStatus, vars)
	if err != nil {
		if !isStatusNotFoundError(err) {
			return nil, true, fmt.Errorf("failed to populate action for status %q: %w", currentStatus, err)
		}
		fmt.Fprintf(
			os.Stderr,
			"[shark %s] warning: status %q is not defined in the workflow configuration for entity type %q — treating as pause (B022)\n",
			strategy.commandLabel,
			currentStatus,
			entityType,
		)
		resp.Action = "pause"
		resp.Error = fmt.Sprintf("status %q is not defined in the workflow configuration; this may be a legacy status that has been removed", currentStatus)
		return nil, true, nil
	}
	// No action defined for this status → pause; harness shows it to user.
	if populated == nil {
		resp.Action = "pause"
		return nil, true, nil
	}
	return populated, false, nil
}

// finishDispatchResponse completes a simple wire action: Question handling,
// agent-body inlining, bug enrichment and the prompt hash.
func finishDispatchResponse(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	vars map[string]string,
	resp NextResponse,
) (NextResponse, error) {
	if entityType == string(models.EntityTypeQuestion) {
		resp.CurrentResponder = vars["current_responder"]
	}
	// Question's F01 workflow is an explicit read-only pause/archive fixture.
	// It is not a worker dispatch, so its exact response envelope intentionally
	// omits both an instruction and the parent-loop ownership preamble.
	if entityType == "question" && (resp.Action == action.ActionPause || resp.Action == action.ActionArchive) {
		resp.AgentType = ""
		resp.Provider = ""
		resp.Model = ""
		resp.Effort = ""
		resp.Prompt = ""
		return resp, nil
	}

	// Auto-inline the agent body so the harness receives the agent persona /
	// config alongside the action prompt. attachAgentBody runs the agent-body
	// region through RenderAndLintAgentBody, which fails loudly if any
	// `<token>` is unmapped.
	attached, err := assembleDispatchPrompt(resp.Prompt, resp.AgentType, vars)
	if err != nil {
		return NextResponse{}, err
	}
	resp.Prompt = attached
	resp.Prompt, err = enrichBugNextPrompt(ctx, cache, strategy, entityType, normalizedKey, resp.Status, resp.Prompt)
	if err != nil {
		return NextResponse{}, err
	}

	// Hash the fully assembled prompt — post-assembly, including the
	// ownership preamble and agent body (D-004) — so PromptSHA256/PromptBytes
	// always describe exactly what the harness receives and what --prompt-out
	// writes (REQ-NF-007).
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
	if cache.bugWorkflow.GetResultContract("plan_review") != configworkflow.ResultContractGateResultV1 || cache.approvedBugPlan == nil || !runner.BugNeedsApprovedPlan(cache.bugWorkflow.ResolveAlias(status)) {
		return prompt, nil
	}
	plan, err := cache.approvedBugPlan(ctx, key, cache.bugWorkingDir)
	if err != nil {
		return "", fmt.Errorf("resolve approved plan for %s: %w", key, err)
	}
	return runner.AppendApprovedBugPlan(prompt, plan), nil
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
