// The advance_status action and dry-run status simulation.

package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// handleAdvanceStatus handles the advance_status action type: transitions the
// entity to the next status without dispatching an agent.
func (c *RunController) handleAdvanceStatus(
	ctx context.Context, key, currentStatus string,
	nextInfo *services.NextStatusInfo,
	action *config.PopulatedAction, opts RunOptions,
	result *RunResult, stageStart, startTime time.Time,
) stageOutcome {
	if opts.DryRun {
		result.Stages = append(result.Stages, StageLog{
			EntityKey: key,
			Status:    currentStatus,
			Action:    action.Action,
			AgentType: action.AgentType,
			Provider:  action.Provider,
			Duration:  time.Since(stageStart),
		})
		result.StagesCompleted++
		postInfo, ok := c.dryRunPostActionStatus(ctx, key, currentStatus, nextInfo, "advance_status", opts, result, startTime)
		if !ok {
			return stageOutcome{done: true}
		}
		return c.dryRunNextOutcome(currentStatus, postInfo, result, startTime, opts.EntityType)
	}

	nextInfo, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "advance_status",
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	if len(nextInfo.AvailableTransitions) == 0 {
		result.FinalStatus = currentStatus
		result.Outcome = "completed"
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}

	targetStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	transResult, err := c.transitioner.TransitionStatus(ctx, key, targetStatus, guardedTransitionOptions(opts, currentStatus, targetStatus, nextInfo))
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "transition",
			Error:     fmt.Sprintf("transition to %s failed: %v", targetStatus, err),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	// Emit run.stage.transition after a successful transition.
	emitStageTransition(ctx, opts.Observability, stageTransitionParams{
		EntityKey:  key,
		FromStatus: currentStatus,
		ToStatus:   transResult.ToStatus,
		RunID:      opts.RunID,
	})

	result.Stages = append(result.Stages, StageLog{
		EntityKey: key,
		Status:    currentStatus,
		Action:    action.Action,
		AgentType: action.AgentType,
		Provider:  action.Provider,
		Duration:  time.Since(stageStart),
	})
	result.StagesCompleted++

	if c.workflowSvc.ForLevel(opts.EntityType).IsTerminalStatus(transResult.ToStatus) {
		result.FinalStatus = transResult.ToStatus
		result.Outcome = "completed"
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}
	return stageOutcome{nextStatus: transResult.ToStatus}
}

func (c *RunController) dryRunNextOutcome(
	currentStatus string,
	nextInfo *services.NextStatusInfo,
	result *RunResult,
	startTime time.Time,
	entityType string,
) stageOutcome {
	if nextInfo == nil || nextInfo.IsTerminal || len(nextInfo.AvailableTransitions) == 0 {
		result.FinalStatus = currentStatus
		result.Outcome = "completed"
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}

	nextStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	return stageOutcome{
		nextStatus: nextStatus,
		nextInfo:   c.simulatedDryRunNextStatus(nextStatus, entityType),
	}
}

// simulatedDryRunNextStatus's entityType parameter (opts.EntityType from
// every caller) scopes IsTerminalStatus to the dispatched entity's own
// workflow level, mirroring the round-8 code-review fix applied to every
// other IsTerminalStatus call site in this file — a dry run for a non-task
// entity (e.g. tech_debt, whose terminal names are resolved/wont_fix) must
// not report IsTerminal using the unscoped task-level default.
func (c *RunController) simulatedDryRunNextStatus(status, entityType string) *services.NextStatusInfo {
	transitions := c.workflowSvc.GetTransitionInfo(status)
	wrapped := make([]services.TransitionInfoWithAction, 0, len(transitions))
	for _, transition := range transitions {
		wrapped = append(wrapped, services.TransitionInfoWithAction{
			TransitionInfo: transition,
		})
	}
	return &services.NextStatusInfo{
		EntityKey:            "__dry_run_simulated__",
		CurrentStatus:        status,
		AvailableTransitions: wrapped,
		IsTerminal:           c.workflowSvc.ForLevel(entityType).IsTerminalStatus(status),
	}
}

func (c *RunController) dryRunPostActionStatus(
	ctx context.Context,
	key, currentStatus string,
	nextInfo *services.NextStatusInfo,
	phase string,
	opts RunOptions,
	result *RunResult,
	startTime time.Time,
) (*services.NextStatusInfo, bool) {
	if nextInfo != nil && nextInfo.EntityKey == "__dry_run_simulated__" {
		return nextInfo, true
	}
	if nextInfo != nil && !strings.EqualFold(nextInfo.CurrentStatus, currentStatus) {
		return nextInfo, true
	}

	postInfo, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     phase,
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return nil, false
	}
	return postInfo, true
}
