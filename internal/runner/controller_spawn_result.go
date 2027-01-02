// The handling of a spawn_agent stage's dispatch result.

package runner

import (
	"context"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// recordDispatchError records a dispatcher error with the best output source
// available.
func (c *RunController) recordDispatchError(ctx context.Context, stage spawnStage, err error, dispatchResult *DispatchResult, dispatchCmd string) {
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
	var envelopeErr *InvalidProviderEnvelopeError
	if errors.As(err, &envelopeErr) {
		errMsg = envelopeErr.Error()
	}
	switch {
	case errors.As(err, &envelopeErr) && dispatchResult != nil:
		c.recordInvalidEnvelope(ctx, stage, errMsg, dispatchResult)
	case errors.As(err, &agentErr):
		c.recordDispatchFailure(
			ctx, stage.opts, stage.result, stage.startTime,
			stage.transcriptDisabled, stage.stageN,
			stage.status, stage.action.Provider, errMsg,
			agentErr.Command, agentErr.ExitCode,
			0, // *AgentFailedError has no Duration — use 0
			agentErr.Stdout, agentErr.Stderr,
		)
	case dispatchResult != nil:
		c.recordFailedResult(ctx, stage, errMsg, dispatchResult)
	default:
		// No DispatchResult available — fall back to the pre-built command.
		// A transcript is still attempted (it will record exit=0/duration=0/
		// empty stdout/stderr, which is operator-visible evidence that the
		// dispatcher returned an error with no captured output).
		c.recordDispatchFailure(
			ctx, stage.opts, stage.result, stage.startTime,
			stage.transcriptDisabled, stage.stageN,
			stage.status, stage.action.Provider, errMsg,
			dispatchCmd, 0, 0, "", "",
		)
	}
}

// recordFailedResult records a dispatch failure from the dispatch result.
func (c *RunController) recordFailedResult(ctx context.Context, stage spawnStage, errMsg string, dispatchResult *DispatchResult) {
	c.recordDispatchFailure(
		ctx, stage.opts, stage.result, stage.startTime,
		stage.transcriptDisabled, stage.stageN,
		stage.status, stage.action.Provider, errMsg,
		dispatchResult.Command, dispatchResult.ExitCode,
		dispatchResult.Duration.Milliseconds(),
		dispatchResult.Stdout, dispatchResult.Stderr,
	)
}

// admitDispatchResult logs the stage and gates advancement on exit code 0.
func (c *RunController) admitDispatchResult(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult) bool {
	entry := StageLog{
		EntityKey: stage.key,
		Status:    stage.status,
		Action:    stage.action.Action,
		AgentType: stage.action.AgentType,
		Provider:  stage.action.Provider,
		Duration:  dispatchResult.Duration,
		ExitCode:  dispatchResult.ExitCode,
	}
	if dispatchResult.ExitCode == 0 && stage.opts.EntityType != string(models.EntityTypeQuestion) {
		entry.OutputSummary = dispatchResult.Stdout
	}
	stage.result.Stages = append(stage.result.Stages, entry)

	// Gate advancement on exit code 0.
	if dispatchResult.ExitCode != 0 {
		// Mock-style path where Dispatch returns (result, nil) with a non-zero
		// ExitCode. The transcript captures the failing stdout/stderr so
		// operators can debug offline.
		errMsg := fmt.Sprintf("agent exited with code %d", dispatchResult.ExitCode)
		c.recordFailedResult(ctx, stage, errMsg, dispatchResult)
		// The failing stage is already appended to result.Stages above; adjust
		// StagesCompleted so it reflects only SUCCESSFUL stages.
		stage.result.StagesCompleted = len(stage.result.Stages) - 1
		return false
	}
	return true
}

// completeDispatchStage writes the per-dispatch transcript, then emits
// run.stage.complete. Stdout is DELIBERATELY excluded from the event because
// transcripts are captured on this separate channel; the complete event is on a
// hot path. The transcript path is "" when capture is disabled, the run-scoped
// latch has tripped, or the write failed — matching the contract that the
// `transcript_path` attribute is emitted ONLY on success.
func (c *RunController) completeDispatchStage(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult, nextStatus string) {
	relPath := c.maybeWriteTranscript(
		ctx, stage.opts, stage.transcriptDisabled,
		stage.key, stage.stageN, stage.status, stage.action.Provider,
		dispatchResult.Command, dispatchResult.ExitCode,
		dispatchResult.Duration.Milliseconds(),
		dispatchResult.Stdout, dispatchResult.Stderr,
	)
	emitStageComplete(ctx, stage.opts.Observability, stageCompleteParams{
		EntityKey:      stage.key,
		Status:         stage.status,
		AgentType:      stage.action.AgentType,
		Provider:       stage.action.Provider,
		ExitCode:       dispatchResult.ExitCode,
		DurationMS:     dispatchResult.Duration.Milliseconds(),
		NextStatus:     nextStatus,
		RunID:          stage.opts.RunID,
		TranscriptPath: relPath,
	})
}

// completeWithoutTransition ends the run when no transition is available.
func (c *RunController) completeWithoutTransition(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult, postInfo *services.NextStatusInfo) stageOutcome {
	// No transitions available. If the post-dispatch CurrentStatus differs
	// from the pre-dispatch status, the agent itself advanced the status
	// (or a transition happened through a side channel) — treat that as an
	// implicit transition so observers still see complete + transition
	// events with the actual landing status. Otherwise report the stage
	// completed with an empty next_status.
	nextStatus := ""
	if postInfo.CurrentStatus != "" && postInfo.CurrentStatus != stage.status {
		nextStatus = postInfo.CurrentStatus
	}

	c.completeDispatchStage(ctx, stage, dispatchResult, nextStatus)

	if nextStatus == "" {
		return finishRun(stage.result, stage.status, "completed", stage.startTime)
	}
	emitStageTransition(ctx, stage.opts.Observability, stageTransitionParams{
		EntityKey:  stage.key,
		FromStatus: stage.status,
		ToStatus:   nextStatus,
		RunID:      stage.opts.RunID,
	})
	return finishRun(stage.result, nextStatus, "completed", stage.startTime)
}

// applyDispatchResult applies the worker result under the dispatched step's
// result contract and ends the run on a terminal status.
func (c *RunController) applyDispatchResult(ctx context.Context, stage spawnStage, stepInfo, postInfo *services.NextStatusInfo, run dispatched) stageOutcome {
	// T-E34-F05-004/REQ-F-006: resolve this step's result contract before
	// touching either transition path. A gate_result_v1 step never falls
	// through to the legacy parser below on any ingestion failure — it fails
	// closed instead (see ingestGateResultForDispatch/IngestGateResult).
	// Resolved from stepInfo (the dispatched step's own pinned snapshot),
	// never from the post-dispatch read.
	contract, err := resultContractFor(stepInfo)
	if err != nil {
		return stage.fail(ctx, "result_contract", err.Error())
	}
	if contract != resultContractGateResultV1 {
		return c.applyLegacyResult(ctx, stage, stepInfo, postInfo, run.result)
	}

	ingested, err := c.ingestGateStage(ctx, stage.key, stage.status, stepInfo, stage.action, stage.opts, run.result, stage.transcriptDisabled, stage.stageN)
	if err != nil {
		stage.result.StagesCompleted--
		if len(stage.result.Stages) > 0 {
			stage.result.Stages[len(stage.result.Stages)-1].OutputSummary = ""
		}
		keepRefusedReply(stage, run.result.Reply())
		out := stage.fail(ctx, "gate_ingest", safeGateDispatchError(err))
		out.failureClass = classifyGateIngestFailure(err)
		return out
	}
	if ingested.Status != nil && len(stage.result.Stages) > 0 {
		stage.result.Stages[len(stage.result.Stages)-1].GateStatus = ingested.Status
	}
	return c.continueFrom(stage.stageRun, ingested.ToStatus, isHoldRole(ingested.Role))
}

func safeGateDispatchError(err error) string {
	var researchErr *services.ResearchTransitionError
	if errors.As(err, &researchErr) {
		return "research transition failed; inspect the research source and retry"
	}
	if errors.Is(err, services.ErrParkingExitNotAllowed) {
		return "parking exit not allowed; resume the parked status or use --force with --reason"
	}
	if errors.Is(err, services.ErrParkingResumeUnresolved) {
		return "parking resume is unresolved; inspect status history or use --force with --reason"
	}
	var envelopeErr *workercontrol.ValidationError
	if errors.As(err, &envelopeErr) {
		return fmt.Sprintf("invalid worker-control envelope (%s)", envelopeErr.Class)
	}
	var resultErr *gateresult.ValidationError
	if errors.As(err, &resultErr) {
		return fmt.Sprintf("invalid GateResult v1 payload (%s)", resultErr.Class)
	}
	if errors.Is(err, errInvalidGateRecommendedOutcome) {
		return "invalid GateResult v1 recommended outcome"
	}
	// Coordinator preflight errors can contain worker supplied kickback
	// entity keys and target statuses. Keep those details available to the
	// direct ingestion callers, but do not expose them through the runner's
	// stage event, RunResult, CLI, or cascade error surfaces.
	if errors.Is(err, gatepersist.ErrInvalidKickbackDirective) {
		return "invalid GateResult v1 kickback directive"
	}
	return "GateResult v1 ingestion failed"
}

func classifyGateIngestFailure(err error) routing.FailureClass {
	var envelopeErr *workercontrol.ValidationError
	var resultErr *gateresult.ValidationError
	if errors.As(err, &envelopeErr) ||
		errors.As(err, &resultErr) ||
		errors.Is(err, errInvalidGateEnvelopeShape) ||
		errors.Is(err, errInvalidGateRecommendedOutcome) ||
		errors.Is(err, gatepersist.ErrInvalidKickbackDirective) {
		return routing.FailureInvalidOutput
	}
	return routing.FailureUnrecognized
}

// applyLegacyResult routes a legacy text reply and transitions the entity.
func (c *RunController) applyLegacyResult(ctx context.Context, stage spawnStage, stepInfo, postInfo *services.NextStatusInfo, dispatchResult *DispatchResult) stageOutcome {
	targetStatus, outcomeKey, held, err := targetStatusForDispatch(stepInfo, postInfo, dispatchResult.Reply())
	if err != nil {
		if dispatchResult.WorkerReply != nil {
			return c.failDecodedOutcome(ctx, stage, stepInfo, dispatchResult, err)
		}
		return c.failOutcomeWithTranscript(ctx, stage, dispatchResult, err)
	}
	// B100: the no-outcome, empty-outcomes fallback is pass-first, which on a
	// parking step is the first sorted exit rather than the parked-from step.
	if outcomeKey == "" && !held && c.anyParking(stage.opts.EntityType, stage.status, stepInfo, postInfo) {
		return c.failParkingOutcomeWithTranscript(ctx, stage, dispatchResult)
	}
	if held {
		emitOutcomeHeld(ctx, outcomeHeldParams{
			EntityKey:    stepInfo.EntityKey,
			Status:       stepInfo.CurrentStatus,
			TargetStatus: targetStatus,
			RunID:        stage.opts.RunID,
		})
	}

	// A source-bound fallback is not complete until its conditional transition
	// succeeds. Preserve the existing event order for explicit outcomes.
	autoFallback := legacyAutoFallback(outcomeKey, held)
	if !autoFallback {
		c.completeDispatchStage(ctx, stage, dispatchResult, targetStatus)
	}

	transitionOpts := legacyTransitionOptions(stage, targetStatus, outcomeKey, held, postInfo)
	transResult, failure := c.transitionLegacyResult(ctx, stage, dispatchResult, targetStatus, transitionOpts, autoFallback)
	if failure != nil {
		return *failure
	}
	if autoFallback {
		c.completeDispatchStage(ctx, stage, dispatchResult, transResult.ToStatus)
	}

	// Emit run.stage.transition after a successful transition.
	emitStageTransition(ctx, stage.opts.Observability, stageTransitionParams{
		EntityKey:  stage.key,
		FromStatus: stage.status,
		ToStatus:   transResult.ToStatus,
		RunID:      stage.opts.RunID,
	})
	hold := outcomeKey == blockedOutcome
	c.observeLegacyRework(ctx, stage, stepInfo, dispatchResult, targetStatus, transResult.ToStatus, outcomeKey, held, hold)
	return c.continueFrom(stage.stageRun, transResult.ToStatus, hold)
}

func legacyAutoFallback(outcomeKey string, held bool) bool { return outcomeKey == "" && !held }

func (c *RunController) transitionLegacyResult(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult, target string, opts services.TransitionOptions, autoFallback bool) (*services.TransitionResult, *stageOutcome) {
	fail := func(phase, message string) (*services.TransitionResult, *stageOutcome) {
		var result stageOutcome
		if autoFallback {
			result = c.failLegacyWithTranscript(ctx, stage, dispatchResult, phase, message)
		} else {
			keepRefusedReply(stage, dispatchResult.Reply())
			result = stage.fail(ctx, phase, message)
		}
		return nil, &result
	}
	if c.needsResearchRoot(stage.opts, stage.status) {
		var err error
		opts.ResearchArtifactRoot, err = BugWorktreeProjectRoot(ctx, stage.opts.ProjectRoot, stage.opts.WorkingDir)
		if err != nil {
			return fail("research_evidence_root", err.Error())
		}
	}
	result, err := c.transitioner.TransitionStatus(ctx, stage.key, target, opts)
	if err != nil {
		return fail("transition", fmt.Sprintf("transition to %s failed: %v", target, err))
	}
	return result, nil
}

// legacyTransitionOptions preserves the resolved outcome key and its backward reason.
func legacyTransitionOptions(stage spawnStage, targetStatus, outcomeKey string, held bool, postInfo *services.NextStatusInfo) services.TransitionOptions {
	opts := guardedTransitionOptions(stage.opts, stage.status, targetStatus, postInfo)
	if outcomeKey == "" && !held {
		opts.ExpectedSource = stage.status
	}
	if outcomeKey != "" {
		opts.Outcome = outcomeKey
		if !held {
			opts.SynthesizeBackwardReason = outcomeKey
		}
	}
	return opts
}

func (c *RunController) observeLegacyRework(ctx context.Context, stage spawnStage, step *services.NextStatusInfo, result *DispatchResult, target, applied, outcome string, held, hold bool) {
	role, eligible := c.legacyReworkRole(stage.opts.EntityType, step, outcome, held, target)
	if !eligible || c.stopsRun(stage.opts.EntityType, stage.status, applied, hold) {
		return
	}
	c.observeReplyRework(ctx, reworkRoute{
		stage: stage.stageRun, action: stage.action.Action, outcome: outcome, role: role,
		configured: target, applied: applied,
	}, result.Reply())
}

// observeReplyRework observes a rework route taken from a legacy reply. The
// loop reads the verdict from the guard.
func (c *RunController) observeReplyRework(ctx context.Context, route reworkRoute, reply string) {
	route.evidence = func() (string, error) { return replyEvidenceDigest(reply, route) }
	c.observeRework(ctx, route)
}

func (c *RunController) failDecodedOutcome(ctx context.Context, stage spawnStage, stepInfo *services.NextStatusInfo, dispatchResult *DispatchResult, cause error) stageOutcome {
	keepRefusedReply(stage, dispatchResult.Reply())
	stage.result.StagesCompleted--
	if len(stage.result.Stages) > 0 {
		stage.result.Stages[len(stage.result.Stages)-1].OutputSummary = ""
	}
	message := safeDecodedOutcomeError(stepInfo, cause)
	path := c.maybeWriteTranscript(ctx, stage.opts, stage.transcriptDisabled,
		stage.key, stage.stageN, stage.status, stage.action.Provider,
		dispatchResult.Command, dispatchResult.ExitCode, dispatchResult.Duration.Milliseconds(),
		dispatchResult.Stdout, dispatchResult.Stderr)
	recordStageFailure(ctx, stage.opts, stage.result, stage.startTime, stageErrorParams{
		EntityKey: stage.key, Status: stage.status, Phase: "outcome", Error: message,
		ExitCode: dispatchResult.ExitCode, RunID: stage.opts.RunID, TranscriptPath: path,
	})
	return stageOutcome{done: true, failurePhase: "outcome", failureClass: routing.FailureInvalidOutput}
}

func (c *RunController) needsResearchRoot(opts RunOptions, status string) bool {
	return opts.EntityType == "bug" && opts.WorkingDir != "" &&
		c.workflowSvc.ForLevel("bug").NormalizeStatus(status) == "research"
}

// failParkingOutcomeWithTranscript preserves the admitted dispatch before refusing
// the unsafe fallback, while keeping the parking-specific failure phase.
func (c *RunController) failParkingOutcomeWithTranscript(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult) stageOutcome {
	return c.failLegacyWithTranscript(ctx, stage, dispatchResult, "parking_auto_exit", parkingExitMessage(stage.status))
}

func (c *RunController) failLegacyWithTranscript(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult, phase, message string) stageOutcome {
	keepRefusedReply(stage, dispatchResult.Reply())
	relPath := c.maybeWriteTranscript(ctx, stage.opts, stage.transcriptDisabled,
		stage.key, stage.stageN, stage.status, stage.action.Provider,
		dispatchResult.Command, dispatchResult.ExitCode, dispatchResult.Duration.Milliseconds(),
		dispatchResult.Stdout, dispatchResult.Stderr)
	recordStageFailure(ctx, stage.opts, stage.result, stage.startTime, stageErrorParams{
		EntityKey: stage.key, Status: stage.status, Phase: phase, Error: message,
		RunID: stage.opts.RunID, TranscriptPath: relPath,
	})
	return stageOutcome{done: true, failurePhase: phase}
}

// failOutcomeWithTranscript captures the admitted dispatch before reporting a routing error.
func (c *RunController) failOutcomeWithTranscript(ctx context.Context, stage spawnStage, dispatchResult *DispatchResult, err error) stageOutcome {
	keepRefusedReply(stage, dispatchResult.Reply())
	relPath := c.maybeWriteTranscript(ctx, stage.opts, stage.transcriptDisabled,
		stage.key, stage.stageN, stage.status, stage.action.Provider,
		dispatchResult.Command, dispatchResult.ExitCode, dispatchResult.Duration.Milliseconds(),
		dispatchResult.Stdout, dispatchResult.Stderr)
	recordStageFailure(ctx, stage.opts, stage.result, stage.startTime, stageErrorParams{
		EntityKey: stage.key, Status: stage.status, Phase: "outcome", Error: err.Error(),
		RunID: stage.opts.RunID, TranscriptPath: relPath,
	})
	return stageOutcome{done: true, failurePhase: "outcome", failureClass: routing.FailureInvalidOutput}
}
