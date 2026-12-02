package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// applyWireAction maps the YAML internal verb onto a wire-vocabulary action
// and handles the two non-trivial branches inline:
//
//   - "advance_and_recurse": the engine transitions the entity forward to
//     transitionalTarget and recurses on the same key, returning whatever the
//     next status dispatches to. Used for auto-advance placeholder statuses
//     (advance_status with no agent_type).
//   - "error": the verb is unknown — surface as pause with a clear Error
//     field rather than silently dropping the entity.
//
// For the simple wire actions (spawn_agent, pause, archive), the function
// fills resp with the populated action's fields and returns handled=false
// so the caller can run any remaining post-processing (e.g., agent body
// inlining). When handled=true, the returned NextResponse is final and
// should be returned to the caller untouched.
func applyWireAction(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	depth int,
	internalAction string,
	populated *action.PopulatedAction,
	nextInfo *services.NextStatusInfo,
	transitioner runner.EntityTransitioner,
	resp NextResponse,
) (NextResponse, bool, error) {
	wireAction, transitionalTarget := normalizeWireAction(internalAction, populated.AgentType, nextInfo)
	switch wireAction {
	case "advance_and_recurse":
		recursed, err := advanceAndRecurse(
			ctx, cache, strategy, entityType, normalizedKey, depth, transitionalTarget, transitioner, resp,
		)
		return recursed, true, err

	case "error":
		// Unknown verb — surface to the harness as pause with a clear error
		// field so the harness shows the failure to the user instead of
		// silently dropping the entity.
		resp.Action = "pause"
		resp.Error = fmt.Sprintf("unknown internal action verb %q for status %q", internalAction, resp.Status)
		return resp, true, nil
	}

	// Simple wire action — fill the response and hand back to the caller
	// for any remaining post-processing (e.g., agent body inlining).
	return fillWireResponse(cache, wireAction, populated, resp), false, nil
}

// advanceAndRecurse handles internal verb advance_status with no agent_type:
// this status is an auto-transition placeholder. The engine performs the
// advance and recurses on the same key, returning whatever the next status
// dispatches to. We didn't move to a different entity, only a different
// status, so resolved_via isn't appropriate (it audits cross-entity hops).
func advanceAndRecurse(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	depth int,
	transitionalTarget string,
	transitioner runner.EntityTransitioner,
	resp NextResponse,
) (NextResponse, error) {
	if transitionalTarget == "" {
		// No safe forward transition — leave the entity for human review.
		resp.Action = "pause"
		return resp, nil
	}
	if origin, refused := parkingExitTarget(ctx, cache, strategy, entityType, normalizedKey, resp, transitioner); refused != nil {
		return *refused, nil
	} else if origin != "" {
		transitionalTarget = origin
	}
	if _, err := transitioner.TransitionStatus(ctx, normalizedKey, transitionalTarget, services.TransitionOptions{}); err != nil {
		return NextResponse{}, fmt.Errorf("auto-advance from %s to %s failed for %s: %w", resp.Status, transitionalTarget, normalizedKey, err)
	}
	return resolveEntity(ctx, cache, strategy, entityType, normalizedKey, depth+1)
}

// fillWireResponse copies a populated simple wire action into resp.
func fillWireResponse(cache *nextAdapterCache, wireAction string, populated *action.PopulatedAction, resp NextResponse) NextResponse {
	resp.Action = wireAction
	resp.AgentType = populated.AgentType
	resp.Provider = populated.Provider
	resp.Model = populated.Model
	resp.Effort = populated.Effort
	if cache != nil && cache.benchmarkCatalogEffort && wireAction == action.ActionSpawnAgent && isCodexOrOpenAIProvider(populated.Provider) {
		if raw := populated.RawEffort(); raw != "" {
			resp.Effort = raw
		}
	}
	resp.Prompt = populated.Instruction
	return resp
}

func isCodexOrOpenAIProvider(provider string) bool {
	p := strings.TrimSpace(provider)
	return strings.EqualFold(p, "codex") || strings.EqualFold(p, "openai")
}

// isArchivedStatus reports whether a status name indicates an archived /
// terminal entity for the given entity type. The canonical terminal set is
// resolved against the entity's own workflow.Service (so custom workflows
// that rename "completed" still route correctly — see B028), and we also
// keep a loose `_archived` suffix match for the cross-vocabulary cases
// where some workflows use names like "in_qa_archived".
func isArchivedStatus(entityType, status string) bool {
	s := strings.ToLower(status)
	if strings.HasSuffix(s, "_archived") {
		return true
	}
	wf := cli.GetWorkflowService()
	if entityType != "" {
		// B034: narrow against the normalized type or change-cards silently
		// fall back to the task workflow's terminal-status set.
		wf = wf.ForLevel(normalizeEntityTypeForWorkflow(entityType))
	}
	return wf.IsTerminalStatus(status)
}

// normalizeWireAction maps an internal YAML verb (the orchestrator_action.action
// field as authored by workflow YAMLs) onto the wire vocabulary the harness
// understands: spawn_agent, pause, archive. Two additional internal returns
// are used by the caller:
//
//   - "advance_and_recurse" — the engine should perform a status transition
//     to autoAdvanceTarget and recurse on the same key. Used for
//     advance_status verbs that have no agent_type (a no-op workflow stage
//     authored as a transient placeholder).
//   - "error" — the verb is not one we know how to handle.
//
// The autoAdvanceTarget return is only meaningful when the wire action is
// "advance_and_recurse"; otherwise it is empty.
//
// Inputs:
//   - internalAction: the verb authored in YAML
//   - agentType: the agent_type populated for this status (may be empty)
//   - nextInfo: the workflow's transition options for the current status
//
// The mapping table (kept in lock-step with the design doc):
//
//	cascade           -> already handled by resolveNext; not reached here
//	spawn_agent       -> spawn_agent
//	check_or_resume   -> spawn_agent (worker decides whether to resume)
//	advance_status w/ agent_type     -> spawn_agent
//	advance_status w/o agent_type    -> advance_and_recurse (auto-transition)
//	pause / ""        -> pause   (or spawn_agent if "" but agent_type present)
//	archive           -> archive
//	other             -> error
func normalizeWireAction(internalAction, agentType string, nextInfo *services.NextStatusInfo) (wireAction, autoAdvanceTarget string) {
	switch internalAction {
	case "spawn_agent", "check_or_resume":
		return "spawn_agent", ""
	case "advance_status":
		if agentType != "" {
			return "spawn_agent", ""
		}
		return "advance_and_recurse", pickAutoAdvanceTarget(nextInfo)
	case "pause":
		return "pause", ""
	case "archive":
		return "archive", ""
	case "":
		// Empty verb falls back on whether an agent_type was authored.
		if agentType != "" {
			return "spawn_agent", ""
		}
		return "pause", ""
	}
	// Anything not in the mapping is an authoring bug — surface as error
	// so the post-render layer can shape a useful response.
	return "error", ""
}

// isStatusNotFoundError reports whether err (or any error in its chain) is an
// *action.StatusNotFoundError, indicating the entity's current status is not
// defined in the workflow YAML. Used by resolveNext to apply graceful
// degradation (pause) instead of propagating an error.
//
// See B022: "shark next exits 1 on legacy task statuses instead of degrading".
func isStatusNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	var snfe *action.StatusNotFoundError
	return errors.As(err, &snfe)
}

// pickAutoAdvanceTarget returns the natural forward transition for an
// auto-advance status. Workflow authors who use `advance_status` without
// an agent_type implicitly declare the status is a no-op placeholder with
// exactly one productive forward path.
//
// For route-based workflows that path is declared explicitly: the step's
// `pass` outcome. Selecting by outcome key (rather than scanning the ordered
// transition slice for the first "forward-looking" status) means a terminal
// pass target — e.g. a placeholder whose pass ends the workflow — is honored
// instead of being skipped in favor of the fail target. A pass self-loop
// yields "" (pause): the step declares no forward motion.
//
// When the pass outcome cannot be resolved (legacy workflow, or a status not
// in the step graph), we fall back to the transition scan: filter out the
// obviously non-productive transitions (a self-loop back to the current
// status, a terminal/abandonment state, a parking step, or any step in the
// blocked phase) and take the first remaining option. Classification is
// derived from the workflow step metadata via the workflow.Service, not from
// hardcoded status names (B028) — so custom workflows that rename
// "completed"/"blocked"/etc. still route correctly.
//
// Returns "" when there is no safe forward transition — the caller treats
// that as "pause" so a misconfigured workflow is surfaced to the user
// rather than spinning.
func pickAutoAdvanceTarget(nextInfo *services.NextStatusInfo) string {
	if nextInfo == nil {
		return ""
	}
	wf := cli.GetWorkflowService()
	if nextInfo.EntityType != "" {
		wf = wf.ForLevel(string(nextInfo.EntityType))
	}
	if wf.IsRouteBased() {
		if target, err := wf.Release(nextInfo.CurrentStatus, configworkflow.OutcomePass); err == nil {
			if strings.EqualFold(target, nextInfo.CurrentStatus) {
				return ""
			}
			return target
		}
	}
	return scanForwardTransition(wf, nextInfo)
}

// scanForwardTransition preserves the legacy auto-advance fallback for
// workflows without a usable route-based pass outcome.
func scanForwardTransition(wf *workflow.Service, nextInfo *services.NextStatusInfo) string {
	for _, t := range nextInfo.AvailableTransitions {
		// A transition back to the current status (e.g. a fail self-loop) is
		// never a forward move.
		if strings.EqualFold(t.TargetStatus, nextInfo.CurrentStatus) {
			continue
		}
		if wf.IsTerminalStatus(t.TargetStatus) ||
			wf.IsParkingStatus(t.TargetStatus) ||
			wf.IsBlockedStatus(t.TargetStatus) {
			continue
		}
		return t.TargetStatus
	}
	return ""
}

// nextIsParkingStatus reports whether status is a parking step of the entity
// level's workflow (B100). Tests swap it to mark an arbitrary status as
// parking without a custom workflow file.
var nextIsParkingStatus = func(entityType, status string) bool {
	return status != "" && cli.GetWorkflowService().ForLevel(entityType).IsParkingStatus(status)
}

// refuseParkingAutoExit stops a live keyed-next automatic hop that would leave a
// parking step (B100). A parking step's return target is the step the entity
// was parked from, which only its history names; the sorted transition list
// never does, and no live adapter certifies the history against competing
// writers. The result is an "error" response, not "pause": a parent cascade
// drops a paused child and tries its siblings, which would hide the refusal,
// while an error child propagates to the harness. Keyed `shark plan` stops the
// same way: its read-only preview takes no hypothetical exit from a parking step.
func refuseParkingAutoExit(_ entityResolutionStrategy, entityType string, resp NextResponse) (bool, NextResponse) {
	if !nextIsParkingStatus(entityType, resp.Status) {
		return false, resp
	}
	resp.Action = "error"
	resp.Error = runner.ParkingAutoExitMessage(resp.Status)
	return true, resp
}
