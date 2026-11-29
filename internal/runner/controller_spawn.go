// The spawn_agent stage.

package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// handleSpawnAgent handles the spawn_agent action type: dispatches an agent,
// gates status advancement on exit code 0.
//
// stageN is the 1-based iteration counter from the run loop; it becomes the
// numeric prefix on transcript filenames (e.g. "1-in_development-anthropic.log").
//
// transcriptDisabled is a pointer to a run-scoped latch owned by Run(). Once a
// transcript write fails, the caller emits run.transcript.warning exactly once
// and sets *transcriptDisabled = true to suppress all further attempts for the
// rest of the run.
func (c *RunController) handleSpawnAgent(
	ctx context.Context, key, currentStatus string,
	nextInfo *services.NextStatusInfo,
	action *config.PopulatedAction, vars map[string]string, opts RunOptions,
	result *RunResult, stageStart, startTime time.Time,
	stageN int, transcriptDisabled *bool,
) stageOutcome {
	// stepInfo pins the dispatched step's own NextStatusInfo (currentStatus's
	// result_contract/outcome_roles/outcomes) before nextInfo is reassigned
	// below to the POST-dispatch read. The gate_result_v1 branch resolves its
	// contract and role map from this pinned snapshot, not the reassigned
	// variable, so a step can never be validated against a different step's
	// configuration even if the entity's status already moved by the time the
	// post-dispatch read runs (e.g. an out-of-band transition mid-dispatch).
	stepInfo := nextInfo

	dispatcher, err := c.selectDispatcher(action.Provider)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "dispatcher_selection",
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	assembledPrompt, err := c.assembler.AssemblePrompt(ctx, PromptAssemblyInput{
		Instruction: action.Instruction,
		AgentType:   action.AgentType,
		Vars:        vars,
		WorkingDir:  opts.WorkingDir,
	})
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "prompt_assembly",
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}
	if opts.EntityType == "bug" && c.workflowSvc.ForLevel("bug").GetWorkflow().GetResultContract("plan_review") == config.ResultContractGateResultV1 && BugNeedsApprovedPlan(c.workflowSvc.ForLevel("bug").NormalizeStatus(currentStatus)) && c.approvedBugPlan != nil {
		plan, planErr := c.approvedBugPlan(ctx, key, opts.WorkingDir)
		if planErr != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{EntityKey: key, Status: currentStatus, Phase: "approved_plan", Error: planErr.Error(), RunID: opts.RunID})
			return stageOutcome{done: true}
		}
		assembledPrompt = AppendApprovedBugPlan(assembledPrompt, plan)
	}

	input := DispatchInput{
		Instruction:    assembledPrompt,
		ResultContract: dispatchResultContract(stepInfo),
		WorkingDir:     opts.WorkingDir,
		EntityKey:      key,
		EntityType:     opts.EntityType,
		Status:         currentStatus,
		AgentType:      action.AgentType,
		Model:          action.Model,
	}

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

		postInfo, ok := c.dryRunPostActionStatus(ctx, key, currentStatus, nextInfo, "post_dispatch", opts, result, startTime)
		if !ok {
			return stageOutcome{done: true}
		}
		return c.dryRunNextOutcome(currentStatus, postInfo, result, startTime, opts.EntityType)
	}

	// Emit run.stage.dispatch just before invoking the agent. The command string
	// is pre-built from the dispatcher's BuildCommand(input) so the event carries
	// the EXACT CLI invocation (e.g. "claude -p ...") that will be executed. The
	// command is truncated inside emitStageDispatch.
	//
	// BuildCommand can fail when an argument cannot be represented as a POSIX
	// shell word (currently: NUL-byte in any argv element — see
	// errShellQuoteNUL in shell_quote.go). os/exec would reject such argv
	// with EINVAL anyway, so we surface the condition as a run.stage.error
	// with phase="shell_quote" and skip Dispatch entirely.
	dispatchCmd, buildErr := dispatcher.BuildCommand(input)
	if buildErr != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "shell_quote",
			Error:     buildErr.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}
	emitStageDispatch(ctx, opts.Observability, stageDispatchParams{
		EntityKey: key,
		Status:    currentStatus,
		AgentType: action.AgentType,
		Provider:  action.Provider,
		Command:   dispatchCmd,
		RunID:     opts.RunID,
	})

	triageNotesBefore := c.countTriageNotes(ctx, opts, key, currentStatus)
	if triageNotesBefore >= 0 {
		env, envErr := trackerAttemptEnv(opts.ProjectRoot, gateStageRunID(opts.RunID, key, stageN))
		if envErr != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{EntityKey: key, Status: currentStatus, Phase: "tracker_attempt_ledger", Error: envErr.Error(), RunID: opts.RunID})
			return stageOutcome{done: true}
		}
		input.Env = append(input.Env, env...)
	}
	triageStarted := time.Now()
	dispatchResult, err := dispatcher.Dispatch(ctx, input)
	if err != nil {
		// Prefer *AgentFailedError fields; fall back to the DispatchResult the
		// dispatcher returned alongside the error (real dispatchers return both;
		// tests sometimes return result only). Phase is always "dispatch" for
		// dispatch-path failures.
		//
		// A transcript is written on the error path so operators have a captured
		// record of the failing invocation's stdout/stderr. The transcript path
		// (when successfully written) rides on the same run.stage.error event
		// via TranscriptPath.
		errMsg := err.Error()
		var agentErr *AgentFailedError
		switch {
		case errors.As(err, &agentErr):
			c.recordDispatchFailure(
				ctx, opts, result, startTime,
				transcriptDisabled, stageN,
				currentStatus, action.Provider, errMsg,
				agentErr.Command, agentErr.ExitCode,
				0, // *AgentFailedError has no Duration — use 0
				agentErr.Stdout, agentErr.Stderr,
			)
		case dispatchResult != nil:
			c.recordDispatchFailure(
				ctx, opts, result, startTime,
				transcriptDisabled, stageN,
				currentStatus, action.Provider, errMsg,
				dispatchResult.Command, dispatchResult.ExitCode,
				dispatchResult.Duration.Milliseconds(),
				dispatchResult.Stdout, dispatchResult.Stderr,
			)
		default:
			// No DispatchResult available — fall back to the pre-built command.
			// A transcript is still attempted (it will record exit=0/duration=0/
			// empty stdout/stderr, which is operator-visible evidence that the
			// dispatcher returned an error with no captured output).
			c.recordDispatchFailure(
				ctx, opts, result, startTime,
				transcriptDisabled, stageN,
				currentStatus, action.Provider, errMsg,
				dispatchCmd, 0, 0, "", "",
			)
		}
		return stageOutcome{done: true}
	}

	stage := StageLog{
		EntityKey: key,
		Status:    currentStatus,
		Action:    action.Action,
		AgentType: action.AgentType,
		Provider:  action.Provider,
		Duration:  dispatchResult.Duration,
		ExitCode:  dispatchResult.ExitCode,
	}
	if dispatchResult.ExitCode == 0 && opts.EntityType != string(models.EntityTypeQuestion) {
		stage.OutputSummary = dispatchResult.Stdout
	}
	result.Stages = append(result.Stages, stage)

	// Gate advancement on exit code 0.
	if dispatchResult.ExitCode != 0 {
		// Mock-style path where Dispatch returns (result, nil) with a non-zero
		// ExitCode. The transcript captures the failing stdout/stderr so
		// operators can debug offline.
		errMsg := fmt.Sprintf("agent exited with code %d", dispatchResult.ExitCode)
		c.recordDispatchFailure(
			ctx, opts, result, startTime,
			transcriptDisabled, stageN,
			currentStatus, action.Provider, errMsg,
			dispatchResult.Command, dispatchResult.ExitCode,
			dispatchResult.Duration.Milliseconds(),
			dispatchResult.Stdout, dispatchResult.Stderr,
		)
		// The failing stage is already appended to result.Stages above; adjust
		// StagesCompleted so it reflects only SUCCESSFUL stages.
		result.StagesCompleted = len(result.Stages) - 1
		return stageOutcome{done: true}
	}

	dispatchResult.Started = triageStarted

	// A Question responder has one additional parent-owned success step, kept
	// out of this already-large function: see handleQuestionResponseHandoff.
	if opts.EntityType == string(models.EntityTypeQuestion) {
		return c.handleQuestionResponseHandoff(ctx, key, currentStatus, action, vars, opts, result, startTime, dispatchResult)
	}

	result.StagesCompleted++

	nextInfo, err = c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "post_dispatch",
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	if len(nextInfo.AvailableTransitions) == 0 {
		// No transitions available. If the post-dispatch CurrentStatus differs
		// from the pre-dispatch status, the agent itself advanced the status
		// (or a transition happened through a side channel) — treat that as an
		// implicit transition so observers still see complete + transition
		// events with the actual landing status. Otherwise report the stage
		// completed with an empty next_status.
		nextStatus := ""
		if nextInfo.CurrentStatus != "" && nextInfo.CurrentStatus != currentStatus {
			nextStatus = nextInfo.CurrentStatus
		}

		// Write the per-dispatch transcript when capture is enabled. relPath
		// is "" when capture is disabled, the run-scoped latch has tripped, or
		// the write failed — matching the contract that the `transcript_path`
		// attribute is emitted ONLY on success.
		relPath := c.maybeWriteTranscript(
			ctx, opts, transcriptDisabled,
			key, stageN, currentStatus, action.Provider,
			dispatchResult.Command, dispatchResult.ExitCode,
			dispatchResult.Duration.Milliseconds(),
			dispatchResult.Stdout, dispatchResult.Stderr,
		)
		emitStageComplete(ctx, opts.Observability, stageCompleteParams{
			EntityKey:      key,
			Status:         currentStatus,
			AgentType:      action.AgentType,
			Provider:       action.Provider,
			ExitCode:       dispatchResult.ExitCode,
			DurationMS:     dispatchResult.Duration.Milliseconds(),
			NextStatus:     nextStatus,
			RunID:          opts.RunID,
			TranscriptPath: relPath,
		})

		if nextStatus != "" {
			emitStageTransition(ctx, opts.Observability, stageTransitionParams{
				EntityKey:  key,
				FromStatus: currentStatus,
				ToStatus:   nextStatus,
				RunID:      opts.RunID,
			})
			result.FinalStatus = nextStatus
		} else {
			result.FinalStatus = currentStatus
		}
		result.Outcome = "completed"
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}

	// T-E34-F05-004/REQ-F-006: resolve this step's result contract before
	// touching either transition path. A gate_result_v1 step never falls
	// through to the legacy parser below on any ingestion failure — it fails
	// closed instead (see ingestGateResultForDispatch/IngestGateResult).
	// Resolved from stepInfo (the dispatched step's own pinned snapshot, see
	// above), never from the post-dispatch nextInfo reassigned above.
	contract, err := resultContractFor(stepInfo)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "result_contract",
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	var toStatus string
	if contract == resultContractGateResultV1 {
		var gateStatus *gaterun.StatusProjection
		toStatus, gateStatus, err = c.ingestGateResultForDispatch(ctx, key, currentStatus, stepInfo, action, opts, dispatchResult, transcriptDisabled, stageN, triageNotesBefore)
		if err != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "gate_ingest",
				Error:     err.Error(),
				RunID:     opts.RunID,
			})
			return stageOutcome{done: true}
		}
		if gateStatus != nil && len(result.Stages) > 0 {
			result.Stages[len(result.Stages)-1].GateStatus = gateStatus
		}
	} else {
		targetStatus, err := targetStatusForDispatch(nextInfo, dispatchResult.Stdout)
		if err != nil {
			recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
				EntityKey: key,
				Status:    currentStatus,
				Phase:     "outcome",
				Error:     err.Error(),
				RunID:     opts.RunID,
			})
			return stageOutcome{done: true}
		}

		// Write the per-dispatch transcript when capture is enabled. Stdout is
		// DELIBERATELY excluded from the run.stage.complete event because
		// transcripts are captured on this separate channel; the complete event
		// is on a hot path. relPath is "" when capture is disabled, the run-scoped
		// latch has tripped, or the write failed — matching the contract that
		// the `transcript_path` attribute is emitted ONLY on success.
		relPath := c.maybeWriteTranscript(
			ctx, opts, transcriptDisabled,
			key, stageN, currentStatus, action.Provider,
			dispatchResult.Command, dispatchResult.ExitCode,
			dispatchResult.Duration.Milliseconds(),
			dispatchResult.Stdout, dispatchResult.Stderr,
		)

		// Emit run.stage.complete now that we know the next status.
		emitStageComplete(ctx, opts.Observability, stageCompleteParams{
			EntityKey:      key,
			Status:         currentStatus,
			AgentType:      action.AgentType,
			Provider:       action.Provider,
			ExitCode:       dispatchResult.ExitCode,
			DurationMS:     dispatchResult.Duration.Milliseconds(),
			NextStatus:     targetStatus,
			RunID:          opts.RunID,
			TranscriptPath: relPath,
		})

		transitionOpts := guardedTransitionOptions(opts, currentStatus, targetStatus, nextInfo)
		if opts.EntityType == "bug" && c.workflowSvc.ForLevel("bug").NormalizeStatus(currentStatus) == "research" && opts.WorkingDir != "" {
			transitionOpts.ResearchArtifactRoot, err = BugWorktreeProjectRoot(ctx, opts.ProjectRoot, opts.WorkingDir)
			if err != nil {
				recordStageFailure(ctx, opts, result, startTime, stageErrorParams{EntityKey: key, Status: currentStatus, Phase: "research_evidence_root", Error: err.Error(), RunID: opts.RunID})
				return stageOutcome{done: true}
			}
		}
		transResult, err := c.transitioner.TransitionStatus(ctx, key, targetStatus, transitionOpts)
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
		toStatus = transResult.ToStatus
	}

	if c.workflowSvc.ForLevel(opts.EntityType).IsTerminalStatus(toStatus) {
		result.FinalStatus = toStatus
		result.Outcome = "completed"
		result.TotalDuration = time.Since(startTime)
		return stageOutcome{done: true}
	}
	return stageOutcome{nextStatus: toStatus}
}
