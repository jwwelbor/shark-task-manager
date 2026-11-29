// The orchestration loop of RunController.

package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

// stageOutcome is the return value from per-action handler methods. It tells the
// main loop whether to continue, stop, or report a failure.
type stageOutcome struct {
	// nextStatus is the status to use for the next iteration (when done == false).
	nextStatus string
	// nextInfo is the simulated status metadata to use for the next iteration.
	// It is populated by dry-run paths that must not re-read live entity state.
	nextInfo *services.NextStatusInfo
	// done signals the loop should return result immediately.
	done bool
}

// Run executes the orchestration loop for the given entity key.
//
// The loop:
//  1. Reads entity's current status via GetNextStatus.
//  2. Returns immediately if entity is already in a terminal status.
//  3. Gets orchestrator action for the current status via ActionSvc.
//  4. Handles the action type: spawn_agent/check_or_resume, advance_status, pause/wait_for_triage, archive.
//  5. For spawn_agent/check_or_resume: dispatches agent, gates advancement on exit code 0.
//  6. After successful advance, checks for terminal and loops.
//  7. Stops on non-zero exit, missing dispatcher, or context cancellation.
func (c *RunController) Run(ctx context.Context, key string, opts RunOptions) (*RunResult, error) {
	startTime := time.Now()
	result := &RunResult{
		EntityKey: key,
		Stages:    make([]StageLog, 0),
	}

	// Step 1: Get initial entity status.
	nextInfo, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get status for %s: %w", key, err)
	}

	currentStatus := nextInfo.CurrentStatus

	// Step 2: Already terminal? Return immediately.
	if nextInfo.IsTerminal {
		result.FinalStatus = currentStatus
		// Question uses NextStatusInfo.IsTerminal as a non-dispatching signal
		// for responder-less checkpoints as well as durable terminal states.
		// Those checkpoints must preserve keyed-next's pause semantics in every
		// runner entry point; only resolved/withdrawn/superseded are completed
		// Question terminals.
		if isQuestionResponderPauseCheckpoint(opts.EntityType, currentStatus) {
			result.Outcome = "paused"
		} else {
			result.Outcome = "already_terminal"
		}
		result.TotalDuration = time.Since(startTime)
		return result, nil
	}

	// Gate a direct runner invocation after identity/status are known but before
	// any placeholder, action, worker, or transition work. CLI preflight uses
	// this same checker before lease acquisition; retaining it here protects
	// direct controller consumers and cascade child controllers as well.
	if c.questionBlocker != nil && opts.EntityType != "" {
		block, err := c.questionBlocker.Check(ctx, models.EntityType(opts.EntityType), key)
		if err != nil {
			return nil, fmt.Errorf("check Question block for %s: %w", key, err)
		}
		if block != nil {
			result.FinalStatus = currentStatus
			result.Outcome = "paused"
			result.QuestionBlock = block
			result.TotalDuration = time.Since(startTime)
			return result, nil
		}
	}

	// Main loop.
	iteration := 0
	// transcriptDisabled is a RUN-SCOPED latch: once any transcript write fails,
	// we emit run.transcript.warning exactly once (see handleSpawnAgent) and set
	// this flag to true to suppress all further write attempts for the remainder
	// of the run — at most one warning per run, without caching prior errors.
	transcriptDisabled := false
	for {
		// Check context cancellation at the top of each iteration.
		select {
		case <-ctx.Done():
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "context",
				Error:     ctx.Err().Error(),
				RunID:     opts.RunID,
			})
			return result, nil
		default:
		}

		// Emit run.stage.start for this iteration.
		iteration++
		if opts.Progress != nil {
			opts.Progress(RunProgress{
				Iteration: iteration,
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "iteration",
			})
		}
		emitStageStart(ctx, opts.Observability, stageStartParams{
			EntityKey: key,
			Status:    currentStatus,
			Iteration: iteration,
			RunID:     opts.RunID,
		})

		stageStart := time.Now()

		// Step 3: Get template variables for instruction rendering.
		var vars map[string]string
		if c.placeholders != nil {
			vars, err = c.placeholders.GeneratePlaceholders(ctx, key)
			if err != nil {
				recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
					EntityKey: key,
					Status:    currentStatus,
					Phase:     "placeholders",
					Error:     fmt.Sprintf("failed to generate placeholders for %s: %v", key, err),
					RunID:     opts.RunID,
				})
				return result, nil
			}
		}
		if vars == nil {
			vars = map[string]string{}
		}
		templates.AugmentPlaceholderAliases(vars)

		// Resolve harness identity (spec.md REQ-F-006/AC-08) and merge it
		// into vars before the action renders, mirroring next.go's
		// resolveEntity so `{{if isClaude .harness}}` branches see the same
		// values under `shark run` as under `shark next` for identical
		// inputs. HarnessIdentity.Vars() never omits a key, even when
		// unresolved (D-F01-07).
		if _, hErr := services.MergeResolvedHarness(ctx, c.harnessResolver, opts.EntityType, key, opts.HarnessOverride, vars); hErr != nil {
			// HarnessResolver.Resolve is documented to always return a
			// nil error (claim-read failures degrade internally per
			// D-F01-05); this branch exists only to fail loudly if that
			// contract is ever violated, rather than silently dropping
			// the error.
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "harness_resolution",
				Error:     fmt.Sprintf("failed to resolve harness identity for %s: %v", key, hErr),
				RunID:     opts.RunID,
			})
			return result, nil
		}

		// Step 4: Get populated orchestrator action for current status.
		action, err := c.actionSvc.GetStatusActionPopulated(ctx, currentStatus, vars)
		if err != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "action_lookup",
				Error:     fmt.Sprintf("failed to get action for status %s: %v", currentStatus, err),
				RunID:     opts.RunID,
			})
			return result, nil
		}
		// Step 5: No action configured for this status — stop with no_action.
		if action == nil {
			result.FinalStatus = currentStatus
			result.Outcome = "no_action"
			result.TotalDuration = time.Since(startTime)
			return result, nil
		}
		if opts.Progress != nil {
			opts.Progress(RunProgress{
				Iteration: iteration,
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "action",
				Action:    action.Action,
				AgentType: action.AgentType,
				Provider:  action.Provider,
			})
		}

		// Step 6: Route by action type.
		var outcome stageOutcome
		switch action.Action {
		case config.ActionPause, config.ActionWaitForTriage:
			result.FinalStatus = currentStatus
			result.Outcome = "paused"
			result.TotalDuration = time.Since(startTime)
			return result, nil

		case config.ActionArchive:
			result.Stages = append(result.Stages, StageLog{
				EntityKey: key,
				Status:    currentStatus,
				Action:    action.Action,
				Duration:  time.Since(stageStart),
			})
			result.StagesCompleted++
			result.FinalStatus = currentStatus
			result.Outcome = "completed"
			result.TotalDuration = time.Since(startTime)
			return result, nil

		case config.ActionAdvanceStatus:
			outcome = c.handleAdvanceStatus(ctx, key, currentStatus, nextInfo, action, opts, result, stageStart, startTime)

		case config.ActionSpawnAgent, config.ActionCheckOrResume:
			outcome = c.handleSpawnAgent(ctx, key, currentStatus, nextInfo, action, vars, opts, result, stageStart, startTime, iteration, &transcriptDisabled)

		case config.ActionCascade:
			outcome = c.handleCascade(ctx, key, currentStatus, nextInfo, action, opts, result, stageStart, startTime)

		default:
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "unknown_action",
				Error:     fmt.Sprintf("unknown action type %q for status %s", action.Action, currentStatus),
				RunID:     opts.RunID,
			})
			return result, nil
		}

		if outcome.done {
			return result, nil
		}
		// A bug worker that routes to its own status has not advanced.
		// Stop this invocation rather than repeatedly dispatching without progress.
		if opts.EntityType == "bug" && (action.Action == config.ActionSpawnAgent || action.Action == config.ActionCheckOrResume) && strings.EqualFold(c.workflowSvc.ForLevel("bug").NormalizeStatus(outcome.nextStatus), c.workflowSvc.ForLevel("bug").NormalizeStatus(currentStatus)) {
			result.FinalStatus = currentStatus
			result.Outcome = "paused"
			result.TotalDuration = time.Since(startTime)
			return result, nil
		}
		currentStatus = outcome.nextStatus
		if outcome.nextInfo != nil {
			nextInfo = outcome.nextInfo
		} else if !opts.DryRun {
			// code-review round-7 Finding 1 sweep: handleAdvanceStatus and
			// handleSpawnAgent's live (non-dry-run) paths return a bare
			// nextStatus with no nextInfo, so without this refresh the `nextInfo`
			// this loop hands to the NEXT iteration's handleSpawnAgent would
			// still be whatever NextStatusInfo was current BEFORE this stage
			// transitioned — a stale snapshot of an earlier status. handleSpawnAgent
			// pins that parameter as `stepInfo` and resolves resultContractFor,
			// outcome_roles, AND the gate_result_v1 target-status Outcomes map
			// from it, so a second consecutive spawn_agent stage in one Run()
			// invocation (e.g. code_review -> qa) would silently resolve gate
			// outcomes against the FIRST stage's configuration instead of its
			// own — for a self-transition outcome map (a stage whose "pass"
			// outcome happens to equal its own status) this manifests as an
			// infinite dispatch loop that never reaches a terminal status,
			// discovered by TestRunController_Run_MultiStageGateResultV1DispatchDoesNotReuseRunID.
			// A dry run intentionally skips this: it must not re-read live
			// entity state (see dryRunPostActionStatus's own doc comment) and
			// already carries its own simulated nextInfo via
			// simulatedDryRunNextStatus in every non-terminal dryRunNextOutcome
			// return.
			refreshed, err := c.transitioner.GetNextStatus(ctx, key)
			if err != nil {
				recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
					EntityKey: key,
					Status:    currentStatus,
					Phase:     "next_stage_status",
					Error:     fmt.Sprintf("failed to refresh status for %s before the next stage: %v", key, err),
					RunID:     opts.RunID,
				})
				return result, nil
			}
			nextInfo = refreshed
		}
	}

}

// isQuestionResponderPauseCheckpoint identifies Question states where the
// Question service deliberately suppresses responder dispatch with
// NextStatusInfo.IsTerminal. The draft case preserves F01 compatibility;
// open/answering cover migrated or otherwise unconfigured Questions; and
// ready_for_resolution is the resolution-owner checkpoint. Durable Question
// terminal states intentionally do not appear here and remain already_terminal.
func isQuestionResponderPauseCheckpoint(entityType, status string) bool {
	if entityType != string(models.EntityTypeQuestion) {
		return false
	}
	switch models.QuestionStatus(status) {
	case models.QuestionStatusDraft, models.QuestionStatusOpen, models.QuestionStatusAnswering, models.QuestionStatusReadyForResolution:
		return true
	default:
		return false
	}
}
