// The cascade action: child fan-out and parent auto-advance.

package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func (c *RunController) handleCascade(
	ctx context.Context,
	key, currentStatus string,
	nextInfo *services.NextStatusInfo,
	_ *config.PopulatedAction,
	opts RunOptions,
	result *RunResult,
	stageStart,
	startTime time.Time,
) stageOutcome {
	stage := stageRun{key: key, status: currentStatus, opts: opts, result: result, stageStart: stageStart, startTime: startTime}
	// B100: a dry run cannot resolve a parking parent's exit, so it stops before
	// the integration guard can write or any child is looked up.
	if opts.DryRun && c.anyParking(opts.EntityType, currentStatus, nextInfo) {
		return pauseParkingDryRun(result, currentStatus, startTime)
	}
	if !c.cascadeAllowed(ctx, stage) {
		return stageOutcome{done: true}
	}
	childrenState, err := c.childrenSvc.DescribeDispatchableChildren(ctx, opts.EntityType, key)
	if err != nil {
		return stage.fail(ctx, "cascade_children_lookup", fmt.Sprintf("failed to list dispatchable children for %s %s: %v", opts.EntityType, key, err))
	}

	tally, ok := c.runCascadeChildren(ctx, stage, childrenState.Children)
	if !ok {
		return stageOutcome{done: true}
	}
	if tally.progressed {
		return c.settleProgressedCascade(ctx, stage, nextInfo)
	}

	// If no child completed, either pause (partially available progress) or
	// auto-advance (every child is terminal) depending on child summary.
	if allChildrenTerminal(childrenState) {
		return c.autoAdvanceCascadeParent(ctx, key, currentStatus, nextInfo, opts, result, stageStart, startTime)
	}
	return pauseCascade(result, currentStatus, tally.parkedBlock(), startTime)
}

// cascadeAllowed enforces the cascade preconditions, recording the failure that
// blocks dispatch.
func (c *RunController) cascadeAllowed(ctx context.Context, stage stageRun) bool {
	// REQ-F-004 pre-dispatch integration-evidence guard (UAT round-3
	// rejection Finding 1; docs/plan/tech-debt/TD-208.md): this must run
	// before childrenSvc is ever consulted or any child dispatched, so a
	// capture failure blocks the entire cascade rather than letting feature
	// work start with no integration base ever captured. See
	// CascadeIntegrationGuard's doc comment for why this is injected rather
	// than calling internal/integration directly from this package.
	if c.integrationGuard != nil {
		if err := c.integrationGuard.EnsureBaseCaptured(ctx, stage.opts.EntityType, stage.key); err != nil {
			stage.fail(ctx, "cascade_integration_capture", fmt.Sprintf(
				"integration base capture failed for epic %s: %v — the epic cascade is blocked (no feature will be dispatched under this epic) until the underlying condition is resolved; see `shark epic notes %s` for the durable finding",
				stage.key, err, stage.key,
			))
			return false
		}
	}
	if c.childrenSvc == nil || c.runChild == nil {
		stage.fail(ctx, "cascade", "cascade action configured but no child runner/dependency was injected")
		return false
	}
	return true
}

// cascadeTally summarizes what a cascade's children did.
type cascadeTally struct {
	progressed bool
	// firstBlock keeps the first compact handoff, used only if every cascade
	// child is parked. A directly blocked child is unavailable work, not a
	// reason to prevent a later independent sibling from running.
	firstBlock             *services.QuestionBlock
	nonProgressingChildren int
	questionBlocked        int
}

// parkedBlock returns the first Question handoff when every non-progressing
// child is Question-blocked.
func (t cascadeTally) parkedBlock() *services.QuestionBlock {
	if t.questionBlocked != t.nonProgressingChildren {
		return nil
	}
	return t.firstBlock
}

// runCascadeChildren runs each child in order. It reports false after recording
// a failure.
func (c *RunController) runCascadeChildren(ctx context.Context, stage stageRun, children []services.CascadeChild) (cascadeTally, bool) {
	var tally cascadeTally
	for _, child := range children {
		childOpts := stage.opts
		childOpts.EntityType = string(child.EntityType)
		childResult, err := c.runChild(ctx, string(child.EntityType), child.Key, childOpts)
		if childResult != nil && childResult.Outstanding != nil {
			stage.result.Outstanding = childResult.Outstanding
		}
		if err != nil {
			stage.fail(ctx, "cascade_child_run", fmt.Sprintf("failed to run cascade child %s %s: %v", child.EntityType, child.Key, err))
			return tally, false
		}
		if childResult == nil {
			tally.nonProgressingChildren++
			continue
		}
		stage.result.Stages = append(stage.result.Stages, childResult.Stages...)
		stage.result.StagesCompleted += childResult.StagesCompleted
		// A directly blocked cascade child is parked. Preserve its compact I-03
		// handoff in case every child is parked, but continue to later siblings
		// so cascade run has the same fall-through semantics as keyed next.
		if childResult.QuestionBlock != nil {
			tally.park(childResult.QuestionBlock)
			continue
		}
		if childResult.Outcome == "failed" {
			stage.fail(ctx, "cascade_child", fmt.Sprintf("cascade child %s %s failed: %s", child.EntityType, child.Key, childResult.Error))
			return tally, false
		}

		stage.result.FinalStatus = childResult.FinalStatus
		if childResult.Outcome == "completed" {
			tally.progressed = true
		} else {
			tally.nonProgressingChildren++
		}
	}
	return tally, true
}

// park counts a Question-blocked child.
func (t *cascadeTally) park(block *services.QuestionBlock) {
	t.nonProgressingChildren++
	t.questionBlocked++
	if t.firstBlock == nil {
		t.firstBlock = block
	}
}

func allChildrenTerminal(state services.CascadeChildrenState) bool {
	return state.TotalChildren > 0 && state.NonTerminalChildren == 0
}

// settleProgressedCascade resolves the parent after at least one child
// completed.
func (c *RunController) settleProgressedCascade(ctx context.Context, stage stageRun, nextInfo *services.NextStatusInfo) stageOutcome {
	// Child progress may have moved the parent status, so refresh once and
	// let the top-level loop resolve the next status transition. When the
	// parent itself remains at the cascade status, stopping here preserves
	// the sibling's successful result: re-entering the same cascade would
	// see only the earlier parked child and incorrectly resurrect its
	// Question handoff (and loops forever in dry-run, where no child write
	// can change the hierarchy).
	refreshed, err := c.transitioner.GetNextStatus(ctx, stage.key)
	if err != nil {
		return stage.fail(ctx, "cascade_parent_status", fmt.Sprintf("failed to refresh parent status after cascade children: %v", err))
	}
	if refreshed.CurrentStatus != stage.status {
		return stageOutcome{nextStatus: refreshed.CurrentStatus, nextInfo: refreshed}
	}
	children, err := c.childrenSvc.DescribeDispatchableChildren(ctx, stage.opts.EntityType, stage.key)
	if err != nil {
		return stage.fail(ctx, "cascade_children_refresh", fmt.Sprintf("failed to refresh cascade children for %s %s: %v", stage.opts.EntityType, stage.key, err))
	}
	if allChildrenTerminal(children) {
		return c.autoAdvanceCascadeParent(ctx, stage.key, stage.status, nextInfo, stage.opts, stage.result, stage.stageStart, stage.startTime)
	}
	return pauseCascade(stage.result, stage.status, nil, stage.startTime)
}

// pauseCascade records a cascade parent's stall (partial or fully blocked
// progress, no auto-advance) as a completed-but-paused run stage. block is
// nil when the parent simply has non-terminal children still pending, or the
// compact handoff when every candidate is Question-blocked.
func pauseCascade(result *RunResult, currentStatus string, block *services.QuestionBlock, startTime time.Time) stageOutcome {
	result.QuestionBlock = block
	return finishRun(result, currentStatus, "paused", startTime)
}

func (c *RunController) autoAdvanceCascadeParent(
	ctx context.Context,
	key, currentStatus string,
	nextInfo *services.NextStatusInfo,
	opts RunOptions,
	result *RunResult,
	stageStart,
	startTime time.Time,
) stageOutcome {
	if nextInfo == nil || len(nextInfo.AvailableTransitions) == 0 {
		result.Error = fmt.Sprintf(
			"all child work is terminal, but %s has no forward transition to auto-advance to",
			key,
		)
		return finishRun(result, currentStatus, "paused", startTime)
	}

	stage := stageRun{key: key, status: currentStatus, opts: opts, result: result, stageStart: stageStart, startTime: startTime}
	if c.anyParking(opts.EntityType, currentStatus, nextInfo) {
		if opts.DryRun {
			return pauseParkingDryRun(result, currentStatus, startTime)
		}
		return c.failParkingAutoExit(ctx, stage, "parking_auto_exit")
	}
	targetStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	if opts.DryRun {
		return c.dryRunCascadeParent(ctx, stage, nextInfo)
	}

	transitionOpts := guardedTransitionOptions(opts, currentStatus, targetStatus, nextInfo)
	transitionOpts.ExpectedSource = currentStatus
	transitionResult, err := c.transitioner.TransitionStatus(ctx, key, targetStatus, transitionOpts)
	if err != nil {
		return stage.fail(ctx, "cascade_auto_advance", fmt.Sprintf("cascade completion auto-advance from %s to %s failed: %v", currentStatus, targetStatus, err))
	}

	outcome := c.completeTransitionedStage(ctx, stage, StageLog{
		EntityKey: key,
		Status:    currentStatus,
		Action:    config.ActionAdvanceStatus,
		ExitCode:  intPointer(0),
	}, transitionResult.ToStatus)
	result.FinalStatus = transitionResult.ToStatus
	return outcome
}

// dryRunCascadeParent simulates the parent's auto-advance.
func (c *RunController) dryRunCascadeParent(ctx context.Context, stage stageRun, nextInfo *services.NextStatusInfo) stageOutcome {
	stage.result.Stages = append(stage.result.Stages, StageLog{
		EntityKey: stage.key,
		Status:    stage.status,
		Action:    config.ActionAdvanceStatus,
		Simulated: true,
		Duration:  0,
	})
	postInfo, ok := c.dryRunPostActionStatus(ctx, stage.key, stage.status, nextInfo, "cascade", stage.opts, stage.result, stage.startTime)
	if !ok {
		return stageOutcome{done: true}
	}
	stage.result.FinalStatus = stage.status
	return c.dryRunNextOutcome(stage.status, postInfo, stage.result, stage.startTime, stage.opts.EntityType)
}
