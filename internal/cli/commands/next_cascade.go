package commands

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// tryCascadeCandidates owns keyed-next child enumeration and traversal for
// both emission modes. Every mode consumes the same set-oriented hierarchy
// snapshot and leading-tier policy. surfaceForks controls only whether the
// first live candidate returns immediately or a surviving tie is emitted.
//
// A selected child that
// resolves to pause/archive is dropped and the tier is recomputed over the
// remaining siblings, because "the next available work" excludes work that is
// parked. Sequential mode short-circuits at the first live candidate; fork
// mode resolves the leading tier far enough to exclude parked candidates.
func tryCascadeCandidates(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	surfaceForks bool,
	entityType, normalizedKey string,
	depth int,
	resp NextResponse,
	nextInfo *services.NextStatusInfo,
	transitioner runner.EntityTransitioner,
) (NextResponse, error) {
	childrenState, err := planDescribeDispatchableChildren(ctx, entityType, normalizedKey)
	if err != nil {
		return NextResponse{}, fmt.Errorf("cascade lookup failed for %s: %w", normalizedKey, err)
	}

	remaining := childrenState.Children
	tally := &cascadeTally{}
	for len(remaining) > 0 {
		selected, reason := selectPlanChildTier(remaining)
		if len(selected) == 0 {
			break
		}
		tier, err := resolveCascadeTier(ctx, cache, strategy, surfaceForks, selected, normalizedKey, depth, tally)
		if err != nil {
			return NextResponse{}, err
		}
		if tier.early != nil {
			return *tier.early, nil
		}
		if len(tier.dispatchable) == 0 {
			// The whole tier is parked. Drop it and re-tier over the siblings
			// behind it. selected is always the leading run of remaining.
			remaining = remaining[len(selected):]
			continue
		}
		return emitCascadeTier(ctx, entityType, normalizedKey, reason, tier, resp)
	}

	if childrenState.TotalChildren > 0 && childrenState.NonTerminalChildren == 0 {
		return autoAdvanceCascadeParent(
			ctx, cache, strategy, entityType, normalizedKey, depth, resp, nextInfo, transitioner,
		)
	}
	// All children either non-dispatchable or absent — pause the parent.
	resp.Action = "pause"
	resp.QuestionBlock = tally.parkedQuestionBlock()
	return resp, nil
}

// cascadeTally counts parked candidates across tiers. It preserves the first
// compact Question handoff encountered while every candidate is parked: if a
// later sibling is dispatchable the handoff is intentionally discarded with
// the parked child; if none is, the parent pause must retain the actionable
// reason that made the cascade unavailable.
type cascadeTally struct {
	allParkedQuestionBlock    *services.QuestionBlock
	nonProgressingCandidates  int
	questionBlockedCandidates int
}

// record tallies childResp and reports whether it is live work. A nested
// selection means the child has dispatchable descendants of its own, so it
// counts as live work.
func (t *cascadeTally) record(childResp NextResponse) bool {
	if childResp.QuestionBlock != nil && t.allParkedQuestionBlock == nil {
		t.allParkedQuestionBlock = childResp.QuestionBlock
	}
	if childResp.selection != nil || childResp.Action == "spawn_agent" {
		return true
	}
	t.nonProgressingCandidates++
	if childResp.QuestionBlock != nil {
		t.questionBlockedCandidates++
	}
	return false
}

func (t *cascadeTally) parkedQuestionBlock() *services.QuestionBlock {
	if t.questionBlockedCandidates != t.nonProgressingCandidates {
		return nil
	}
	return t.allParkedQuestionBlock
}

// cascadeTier is one resolved candidate tier. early is a final response that
// ends the traversal (a child error, or the first live candidate when forks
// are not surfaced).
type cascadeTier struct {
	dispatchable  []services.PlanHierarchyChild
	firstDispatch NextResponse
	early         *NextResponse
}

// resolveCascadeTier resolves candidates in tier order until the active
// emission mode has enough information to return. DescribeChildren filters on
// terminal / claimed / dependency state but has no view of the workflow
// *action*, so a child it hands back can still resolve to pause (e.g. parked
// at a human gate). Emitting such a tier as parallel_candidates would strand
// the run, so parked candidates are dropped, for a tie as much as a lone child.
func resolveCascadeTier(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	surfaceForks bool,
	selected []services.PlanHierarchyChild,
	normalizedKey string,
	depth int,
	tally *cascadeTally,
) (cascadeTier, error) {
	tier := cascadeTier{dispatchable: make([]services.PlanHierarchyChild, 0, len(selected))}
	for _, child := range selected {
		childResp, err := resolveEntity(
			ctx, cache, strategy, string(child.EntityType), child.Key, depth+1,
		)
		if err != nil {
			return cascadeTier{}, err
		}
		if childResp.Action == "error" {
			// Propagate child errors up untouched.
			early := prependFanoutParent(childResp, normalizedKey)
			return cascadeTier{early: &early}, nil
		}
		if !tally.record(childResp) {
			continue
		}
		if !surfaceForks {
			early := prependFanoutParent(childResp, normalizedKey)
			return cascadeTier{early: &early}, nil
		}
		if len(tier.dispatchable) == 0 {
			tier.firstDispatch = childResp
		}
		tier.dispatchable = append(tier.dispatchable, child)
	}
	return tier, nil
}

// emitCascadeTier returns the response for a tier with live candidates: the
// lone candidate, or a fork selection for a surviving tie.
func emitCascadeTier(
	ctx context.Context,
	entityType, normalizedKey, reason string,
	tier cascadeTier,
	resp NextResponse,
) (NextResponse, error) {
	if len(tier.dispatchable) == 1 {
		return prependFanoutParent(tier.firstDispatch, normalizedKey), nil
	}
	// A cap below 2 means the operator has asked for no fan-out. Honor it
	// by dispatching the first surviving candidate: letting
	// buildHierarchyPlanSelection truncate the tier to one would emit a
	// singleton `select_<type>` envelope, which carries no prompt and is
	// outside the keyed-next wire vocabulary, stalling the harness.
	maxParallelItems := planGetMaxParallelItems()
	if maxParallelItems < 2 {
		return prependFanoutParent(tier.firstDispatch, normalizedKey), nil
	}
	// Fork: hand the surviving tied candidates back and let the rider decide
	// which subset is integration-safe to run concurrently.
	selection := buildHierarchyPlanSelection(
		normalizedKey, entityType, tier.dispatchable, reason, maxParallelItems,
	)
	if err := attachForkCandidateEdges(ctx, &selection); err != nil {
		return NextResponse{}, err
	}
	selection.ResolvedVia = []string{normalizedKey}
	resp.selection = &selection
	return resp, nil
}

// prependFanoutParent records parentKey as the entity traversed to reach this
// response, on whichever trail the response carries: a nested fork's
// resolved_via, or a dispatch's ResolvedVia.
func prependFanoutParent(resp NextResponse, parentKey string) NextResponse {
	if resp.selection != nil {
		resp.selection.ResolvedVia = append(
			[]string{parentKey}, resp.selection.ResolvedVia...)
		return resp
	}
	resp.ResolvedVia = append([]string{parentKey}, resp.ResolvedVia...)
	return resp
}

// fanoutDescribeCandidateEdges is a test seam for the fork path's edge load.
// It lives here rather than beside plan.go's hooks because the keyed fork is
// the only caller — `shark plan` selections stay deliberately edge-less.
var fanoutDescribeCandidateEdges = describePlanCandidateEdges

// attachForkCandidateEdges loads each fork candidate's dependency, blocker,
// and link edges and attaches them to the selection.
//
// A load failure is fatal rather than fail-soft, unlike the claim lookup in
// the historical per-child cascade. The asymmetry is deliberate: a missing claim errs toward
// offering work that turns out to be taken, which the next call corrects,
// whereas missing edges are indistinguishable on the wire from "this
// candidate has no dependencies" and would invite the rider to launch
// genuinely coupled work in parallel. Silence is the dangerous answer here,
// so the fork fails loudly instead.
func attachForkCandidateEdges(ctx context.Context, selection *HierarchyPlanSelectionResponse) error {
	if selection == nil {
		return nil
	}
	// Cover both envelope shapes. Entities is the fork case; Entity is the
	// singleton buildHierarchyPlanSelection emits when the tier holds one
	// candidate. Skipping the singleton would ship it edge-less, which is
	// exactly the silently-dependency-free state this function exists to
	// prevent.
	candidates := selection.Entities
	if selection.Entity != nil {
		candidates = append(append([]HierarchyPlanCandidate{}, candidates...), *selection.Entity)
	}
	if len(candidates) == 0 {
		return nil
	}
	keys := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		keys = append(keys, candidate.EntityKey)
	}
	edges, err := fanoutDescribeCandidateEdges(ctx, candidates[0].EntityType, keys)
	if err != nil {
		return fmt.Errorf(
			"failed to load dependency edges for the %s fork under %s: %w",
			candidates[0].EntityType, selection.RootKey, err,
		)
	}
	applyCandidateEdges(selection, edges)
	return nil
}

// autoAdvanceCascadeParent handles keyed-next's all-children-terminal case:
// the parent is advanced one happy-path step and resolveNext recurses on the
// same entity, so feature/epic workflows move into code_review/completed
// instead of stalling at 100% child completion.
//
// The target is the pass-first default transition (AvailableTransitions[0]) —
// cascade statuses normally expose several transitions (pass/fail/blocked
// targets), so demanding exactly one would never fire against the shipped
// workflows. A status with no forward transition pauses the parent with a
// descriptive error.
func autoAdvanceCascadeParent(
	ctx context.Context,
	cache *nextAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	depth int,
	resp NextResponse,
	nextInfo *services.NextStatusInfo,
	transitioner runner.EntityTransitioner,
) (NextResponse, error) {
	if nextInfo == nil || len(nextInfo.AvailableTransitions) == 0 {
		resp.Action = "pause"
		resp.Error = fmt.Sprintf(
			"all child work is terminal, but %s %s at status %q has no forward transition to auto-advance to",
			entityType, normalizedKey, resp.Status,
		)
		return resp, nil
	}
	targetStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	if origin, refused := parkingExitTarget(ctx, cache, strategy, entityType, normalizedKey, resp, transitioner); refused != nil {
		return *refused, nil
	} else if origin != "" {
		targetStatus = origin
	}
	opts := services.TransitionOptions{
		Reason: "cascade completion: all child work terminal",
		Agent:  "shark-cascade",
	}
	if _, err := transitioner.TransitionStatus(ctx, normalizedKey, targetStatus, opts); err != nil {
		return NextResponse{}, fmt.Errorf(
			"cascade completion advance from %s to %s failed for %s: %w",
			resp.Status, targetStatus, normalizedKey, err,
		)
	}
	return resolveEntity(ctx, cache, strategy, entityType, normalizedKey, depth+1)
}
