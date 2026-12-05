package commands

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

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

	// Preserve the first compact Question handoff encountered while every
	// candidate is parked. If a later sibling is dispatchable it is intentionally
	// discarded with the parked child; if none is, the parent pause must retain
	// the actionable reason that made the cascade unavailable.
	var parked nextParkedChildren
	for remaining := childrenState.Children; len(remaining) > 0; {
		selected, reason := selectPlanChildTier(remaining)
		if len(selected) == 0 {
			break
		}

		dispatchable, firstDispatch, done, err := resolveNextCascadeTier(ctx, cache, strategy, surfaceForks, normalizedKey, depth, selected, &parked)
		if done {
			return firstDispatch, err
		}

		switch {
		case len(dispatchable) == 0:
			// The whole tier is parked. Drop it and re-tier over the siblings
			// behind it. selected is always the leading run of remaining.
			remaining = remaining[len(selected):]
			continue

		case len(dispatchable) == 1:
			return prependFanoutParent(firstDispatch, normalizedKey), nil
		}

		// A cap below 2 means the operator has asked for no fan-out. Honor it
		// by dispatching the first surviving candidate: letting
		// buildHierarchyPlanSelection truncate the tier to one would emit a
		// singleton `select_<type>` envelope, which carries no prompt and is
		// outside the keyed-next wire vocabulary, stalling the harness.
		maxParallelItems := planGetMaxParallelItems()
		if maxParallelItems < 2 {
			return prependFanoutParent(firstDispatch, normalizedKey), nil
		}

		return buildNextCascadeSelection(ctx, resp, normalizedKey, entityType, reason, dispatchable, maxParallelItems)
	}

	if childrenState.TotalChildren > 0 && childrenState.NonTerminalChildren == 0 {
		return autoAdvanceCascadeParent(
			ctx, cache, strategy, entityType, normalizedKey, depth, resp, nextInfo, transitioner,
		)
	}
	return parked.pauseParent(resp), nil
}

// resolveSequentialDispatch reports whether `shark next` should collapse a
// surviving fork to its first eligible candidate. Precedence: an explicitly
// passed --sequential flag wins, else the sequential_dispatch config value,
// else the default (surface forks).
//
// This is a named function rather than three lines inline in runNext so a test
// can exercise the real resolution instead of restating it.
func resolveSequentialDispatch(cmd *cobra.Command) bool {
	if cmd != nil && cmd.Flags().Changed("sequential") {
		sequential, err := cmd.Flags().GetBool("sequential")
		if err == nil {
			return sequential
		}
	}
	return nextGetSequentialDispatch()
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
		Reason:         "cascade completion: all child work terminal",
		Agent:          "shark-cascade",
		ExpectedSource: resp.Status,
	}
	if _, err := transitioner.TransitionStatus(ctx, normalizedKey, targetStatus, opts); err != nil {
		return NextResponse{}, fmt.Errorf(
			"cascade completion advance from %s to %s failed for %s: %w",
			resp.Status, targetStatus, normalizedKey, err,
		)
	}
	return resolveEntity(ctx, cache, strategy, entityType, normalizedKey, depth+1)
}

type nextParkedChildren struct {
	firstBlock                      *services.QuestionBlock
	nonProgressing, questionBlocked int
}

// pauseParent returns a pause when all children are non-dispatchable or absent.
func (p nextParkedChildren) pauseParent(resp NextResponse) NextResponse {
	resp.Action = "pause"
	if p.questionBlocked == p.nonProgressing {
		resp.QuestionBlock = p.firstBlock
	}
	return resp
}

// record returns whether the child is parked and remembers its Question block.
func (p *nextParkedChildren) record(child NextResponse) bool {
	if child.QuestionBlock != nil && p.firstBlock == nil {
		p.firstBlock = child.QuestionBlock
	}
	// A nested selection means the child has dispatchable descendants.
	if child.selection != nil || child.Action == "spawn_agent" {
		return false
	}
	p.nonProgressing++
	if child.QuestionBlock != nil {
		p.questionBlocked++
	}
	return true
}

func resolveNextCascadeTier(ctx context.Context, cache *nextAdapterCache, strategy entityResolutionStrategy, surfaceForks bool, normalizedKey string, depth int, selected []services.PlanHierarchyChild, parked *nextParkedChildren) ([]services.PlanHierarchyChild, NextResponse, bool, error) {
	// Resolve candidates in tier order until the active emission mode has
	// enough information to return.
	// DescribeChildren filters on terminal / claimed / dependency state but
	// has no view of the workflow *action*, so a child it hands back can
	// still resolve to pause (e.g. parked at a human gate). Emitting such a
	// tier as parallel_candidates would strand the run: the rider
	// dispatches each candidate, gets pause for each, and stops — never
	// reaching a dispatchable sibling behind them. That is the fall-through
	// keyed next has always had, and it has to apply to a tie as much as to
	// a lone child.
	dispatchable := make([]services.PlanHierarchyChild, 0, len(selected))
	var firstDispatch NextResponse
	for _, child := range selected {
		childResp, err := resolveEntity(
			ctx, cache, strategy, string(child.EntityType), child.Key, depth+1,
		)
		if err != nil {
			return nil, NextResponse{}, true, err
		}
		if childResp.Action == "error" {
			// Propagate child errors up untouched.
			return nil, prependFanoutParent(childResp, normalizedKey), true, nil
		}
		if parked.record(childResp) {
			continue
		}
		if !surfaceForks {
			return nil, prependFanoutParent(childResp, normalizedKey), true, nil
		}
		if len(dispatchable) == 0 {
			firstDispatch = childResp
		}
		dispatchable = append(dispatchable, child)
	}
	return dispatchable, firstDispatch, false, nil
}

func buildNextCascadeSelection(ctx context.Context, resp NextResponse, normalizedKey, entityType, reason string, dispatchable []services.PlanHierarchyChild, maxParallelItems int) (NextResponse, error) {
	// Fork: hand the surviving tied candidates back and let the rider
	// decide which subset is integration-safe to run concurrently.
	selection := buildHierarchyPlanSelection(
		normalizedKey,
		entityType,
		dispatchable,
		reason,
		maxParallelItems,
	)
	if err := attachForkCandidateEdges(ctx, &selection); err != nil {
		return NextResponse{}, err
	}
	selection.ResolvedVia = []string{normalizedKey}
	resp.selection = &selection
	return resp, nil
}
