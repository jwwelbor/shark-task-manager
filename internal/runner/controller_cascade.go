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
	// REQ-F-004 pre-dispatch integration-evidence guard (UAT round-3
	// rejection Finding 1; docs/plan/tech-debt/TD-208.md): this must run
	// before childrenSvc is ever consulted or any child dispatched, so a
	// capture failure blocks the entire cascade rather than letting feature
	// work start with no integration base ever captured. See
	// CascadeIntegrationGuard's doc comment for why this is injected rather
	// than calling internal/integration directly from this package.
	if c.integrationGuard != nil {
		if err := c.integrationGuard.EnsureBaseCaptured(ctx, opts.EntityType, key); err != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "cascade_integration_capture",
				Error: fmt.Sprintf(
					"integration base capture failed for epic %s: %v — the epic cascade is blocked (no feature will be dispatched under this epic) until the underlying condition is resolved; see `shark epic notes %s` for the durable finding",
					key, err, key,
				),
				RunID: opts.RunID,
			})
			return stageOutcome{done: true}
		}
	}
	if c.childrenSvc == nil || c.runChild == nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "cascade",
			Error:     "cascade action configured but no child runner/dependency was injected",
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}
	childrenState, err := c.childrenSvc.DescribeDispatchableChildren(ctx, opts.EntityType, key)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "cascade_children_lookup",
			Error:     fmt.Sprintf("failed to list dispatchable children for %s %s: %v", opts.EntityType, key, err),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	progressed := false
	// Keep the first compact handoff only if every cascade child is parked.
	// A directly blocked child is unavailable work, not a reason to prevent a
	// later independent sibling from running.
	var allParkedQuestionBlock *services.QuestionBlock
	nonProgressingChildren := 0
	questionBlockedChildren := 0
	for _, child := range childrenState.Children {
		childOpts := opts
		childOpts.EntityType = string(child.EntityType)
		childResult, err := c.runChild(ctx, string(child.EntityType), child.Key, childOpts)
		if err != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "cascade_child_run",
				Error:     fmt.Sprintf("failed to run cascade child %s %s: %v", child.EntityType, child.Key, err),
				RunID:     opts.RunID,
			})
			return stageOutcome{done: true}
		}
		if childResult != nil {
			result.Stages = append(result.Stages, childResult.Stages...)
			result.StagesCompleted += childResult.StagesCompleted
		}
		// A directly blocked cascade child is parked. Preserve its compact I-03
		// handoff in case every child is parked, but continue to later siblings
		// so cascade run has the same fall-through semantics as keyed next.
		if childResult != nil && childResult.QuestionBlock != nil {
			nonProgressingChildren++
			questionBlockedChildren++
			if allParkedQuestionBlock == nil {
				allParkedQuestionBlock = childResult.QuestionBlock
			}
			continue
		}
		if childResult != nil && childResult.Outcome == "failed" {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "cascade_child",
				Error:     fmt.Sprintf("cascade child %s %s failed: %s", child.EntityType, child.Key, childResult.Error),
				RunID:     opts.RunID,
			})
			return stageOutcome{done: true}
		}

		if childResult != nil {
			result.FinalStatus = childResult.FinalStatus
		}
		if childResult != nil && childResult.Outcome == "completed" {
			progressed = true
		} else {
			nonProgressingChildren++
		}
	}

	if progressed {
		// Child progress may have moved the parent status, so refresh once and
		// let the top-level loop resolve the next status transition. When the
		// parent itself remains at the cascade status, stopping here preserves
		// the sibling's successful result: re-entering the same cascade would
		// see only the earlier parked child and incorrectly resurrect its
		// Question handoff (and loops forever in dry-run, where no child write
		// can change the hierarchy).
		refreshed, err := c.transitioner.GetNextStatus(ctx, key)
		if err != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "cascade_parent_status",
				Error:     fmt.Sprintf("failed to refresh parent status after cascade children: %v", err),
				RunID:     opts.RunID,
			})
			return stageOutcome{done: true}
		}
		if refreshed.CurrentStatus == currentStatus {
			refreshedChildren, err := c.childrenSvc.DescribeDispatchableChildren(ctx, opts.EntityType, key)
			if err != nil {
				recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
					EntityKey: key,
					Status:    currentStatus,
					Phase:     "cascade_children_refresh",
					Error:     fmt.Sprintf("failed to refresh cascade children for %s %s: %v", opts.EntityType, key, err),
					RunID:     opts.RunID,
				})
				return stageOutcome{done: true}
			}
			if refreshedChildren.TotalChildren > 0 && refreshedChildren.NonTerminalChildren == 0 {
				return c.autoAdvanceCascadeParent(ctx, key, currentStatus, nextInfo, opts, result, stageStart, startTime)
			}
			return pauseCascade(result, currentStatus, nil, startTime)
		}
		return stageOutcome{nextStatus: refreshed.CurrentStatus, nextInfo: refreshed}
	}

	// If no child completed, either pause (partially available progress) or
	// auto-advance (every child is terminal) depending on child summary.
	if childrenState.TotalChildren > 0 && childrenState.NonTerminalChildren == 0 {
		return c.autoAdvanceCascadeParent(ctx, key, currentStatus, nextInfo, opts, result, stageStart, startTime)
	}
	if questionBlockedChildren != nonProgressingChildren {
		allParkedQuestionBlock = nil
	}
	return pauseCascade(result, currentStatus, allParkedQuestionBlock, startTime)
}

// pauseCascade records a cascade parent's stall (partial or fully blocked
// progress, no auto-advance) as a completed-but-paused run stage. block is
// nil when the parent simply has non-terminal children still pending, or the
// compact handoff when every candidate is Question-blocked.
func pauseCascade(result *RunResult, currentStatus string, block *services.QuestionBlock, startTime time.Time) stageOutcome {
	result.FinalStatus = currentStatus
	result.Outcome = "paused"
	result.QuestionBlock = block
	result.TotalDuration = time.Since(startTime)
	return stageOutcome{done: true}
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
		result.FinalStatus = currentStatus
		result.Outcome = "paused"
		result.Error = fmt.Sprintf(
			"all child work is terminal, but %s has no forward transition to auto-advance to",
			key,
		)
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}

	targetStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	if opts.DryRun {
		result.Stages = append(result.Stages, StageLog{
			EntityKey: key,
			Status:    currentStatus,
			Action:    config.ActionAdvanceStatus,
			Duration:  0,
		})
		postInfo, ok := c.dryRunPostActionStatus(ctx, key, currentStatus, nextInfo, "cascade", opts, result, startTime)
		if !ok {
			return stageOutcome{done: true}
		}
		result.FinalStatus = currentStatus
		return c.dryRunNextOutcome(currentStatus, postInfo, result, startTime, opts.EntityType)
	}

	transitionResult, err := c.transitioner.TransitionStatus(ctx, key, targetStatus, guardedTransitionOptions(opts, currentStatus, targetStatus, nextInfo))
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "cascade_auto_advance",
			Error:     fmt.Sprintf("cascade completion auto-advance from %s to %s failed: %v", currentStatus, targetStatus, err),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	emitStageTransition(ctx, opts.Observability, stageTransitionParams{
		EntityKey:  key,
		FromStatus: currentStatus,
		ToStatus:   transitionResult.ToStatus,
		RunID:      opts.RunID,
	})
	result.Stages = append(result.Stages, StageLog{
		EntityKey: key,
		Status:    currentStatus,
		Action:    config.ActionAdvanceStatus,
		Duration:  time.Since(stageStart),
	})
	result.StagesCompleted++
	if c.workflowSvc.ForLevel(opts.EntityType).IsTerminalStatus(transitionResult.ToStatus) {
		result.FinalStatus = transitionResult.ToStatus
		result.Outcome = "completed"
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}
	result.FinalStatus = transitionResult.ToStatus
	return stageOutcome{nextStatus: transitionResult.ToStatus}
}
