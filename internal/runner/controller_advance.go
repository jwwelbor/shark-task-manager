// The advance_status action and dry-run status simulation.

package runner

import (
	"context"
	"fmt"
	"regexp"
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
	stage := stageRun{key: key, status: currentStatus, opts: opts, result: result, stageStart: stageStart, startTime: startTime}
	if opts.DryRun {
		return c.dryRunAction(ctx, stage, nextInfo, action, "advance_status")
	}

	original := nextInfo
	nextInfo, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return stage.fail(ctx, "advance_status", err.Error())
	}
	// B100: compare the action snapshot and its refresh before choosing a
	// target; a parking step on either side has no sorted-first default.
	if c.anyParking(opts.EntityType, currentStatus, original, nextInfo) {
		return c.failParkingAutoExit(ctx, stage, "parking_auto_exit")
	}

	if !strings.EqualFold(c.workflowSvc.ForLevel(opts.EntityType).NormalizeStatus(currentStatus), c.workflowSvc.ForLevel(opts.EntityType).NormalizeStatus(nextInfo.CurrentStatus)) {
		return stage.fail(ctx, "advance_status", services.ErrAdvanceGuardStaleFromStatus.Error())
	}

	if len(nextInfo.AvailableTransitions) == 0 {
		return finishRun(result, currentStatus, "completed", startTime)
	}

	targetStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	transitionOpts := guardedTransitionOptions(opts, currentStatus, targetStatus, nextInfo)
	transitionOpts.ExpectedSource = currentStatus
	transResult, err := c.transitioner.TransitionStatus(ctx, key, targetStatus, transitionOpts)
	if err != nil {
		return stage.fail(ctx, "transition", fmt.Sprintf("transition to %s failed: %v", targetStatus, err))
	}

	return c.completeTransitionedStage(ctx, stage, StageLog{
		EntityKey: key,
		Status:    currentStatus,
		Action:    action.Action,
		AgentType: action.AgentType,
		Provider:  action.Provider,
	}, transResult.ToStatus)
}

// dryRunAction logs the stage a dry run would run and follows its next outcome.
// phase names the failure phase of the status read.
func (c *RunController) dryRunAction(ctx context.Context, stage stageRun, nextInfo *services.NextStatusInfo, action *config.PopulatedAction, phase string) stageOutcome {
	if c.anyParking(stage.opts.EntityType, stage.status, nextInfo) {
		return pauseParkingDryRun(stage.result, stage.status, stage.startTime)
	}
	routeAvailability := ""
	if action.Action == config.ActionSpawnAgent || action.Action == config.ActionCheckOrResume {
		routeAvailability = "not_checked"
	}
	stage.result.Stages = append(stage.result.Stages, StageLog{
		EntityKey:         stage.key,
		Status:            stage.status,
		Action:            action.Action,
		AgentType:         action.AgentType,
		Provider:          dryRunProviderLabel(action.Provider),
		RouteAvailability: routeAvailability,
		Duration:          time.Since(stage.stageStart),
	})
	stage.result.StagesCompleted++
	postInfo, ok := c.dryRunPostActionStatus(ctx, stage.key, stage.status, nextInfo, phase, stage.opts, stage.result, stage.startTime)
	if !ok {
		return stageOutcome{done: true}
	}
	return c.dryRunNextOutcome(stage.status, postInfo, stage.result, stage.startTime, stage.opts.EntityType)
}

var dryRunSensitiveProvider = regexp.MustCompile(`(?i)(api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|bearer|sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,}|xox[baprs]-[a-z0-9-]{8,}|akia[0-9a-z]{16}|eyj[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]{8,})`)
var dryRunProviderIdentifier = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// dryRunProviderLabel keeps ordinary provider identifiers useful in previews
// while suppressing credential-shaped or unbounded configuration values.
func dryRunProviderLabel(provider string) string {
	provider = strings.TrimSpace(provider)
	if !dryRunProviderIdentifier.MatchString(provider) || dryRunSensitiveProvider.MatchString(provider) {
		return "<redacted>"
	}
	return provider
}

func (c *RunController) dryRunNextOutcome(
	currentStatus string,
	nextInfo *services.NextStatusInfo,
	result *RunResult,
	startTime time.Time,
	entityType string,
) stageOutcome {
	if nextInfo == nil || nextInfo.IsTerminal || len(nextInfo.AvailableTransitions) == 0 {
		return finishRun(result, currentStatus, "completed", startTime)
	}

	nextStatus := nextInfo.AvailableTransitions[0].TargetStatus //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	return stageOutcome{
		nextStatus: nextStatus,
		nextInfo:   c.simulatedDryRunNextStatus(nextStatus, entityType),
	}
}

// simulatedDryRunNextStatus's entityType parameter (opts.EntityType from
// every caller) scopes IsTerminalStatus to the dispatched entity's own
// workflow level, as in the round-8 code-review fix. A dry run for a non-task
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

// dryRunPostActionStatus reuses a simulated dry-run status when available and
// otherwise reads the post-action status without mutating workflow state.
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
