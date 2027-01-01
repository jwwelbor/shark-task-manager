// Stage failure, transcript and dispatcher support.

package runner

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// stageRun identifies the stage being run and the clocks that time it.
type stageRun struct {
	key, status           string
	opts                  RunOptions
	result                *RunResult
	stageStart, startTime time.Time
}

// fail records a stage failure in phase and ends the run.
func (s stageRun) fail(ctx context.Context, phase, message string) stageOutcome {
	recordStageFailure(ctx, s.opts, s.result, s.startTime, stageErrorParams{
		EntityKey: s.key,
		Status:    s.status,
		Phase:     phase,
		Error:     message,
		RunID:     s.opts.RunID,
	})
	return stageOutcome{done: true, failurePhase: phase}
}

// finishRun records the run's final status and outcome.
func finishRun(result *RunResult, status, outcome string, startTime time.Time) stageOutcome {
	result.FinalStatus = status
	result.Outcome = outcome
	result.TotalDuration = time.Since(startTime)
	return stageOutcome{done: true}
}

// completeTransitionedStage emits the transition, logs the stage and ends the
// run when the entity landed on a terminal status.
func (c *RunController) completeTransitionedStage(ctx context.Context, s stageRun, entry StageLog, toStatus string) stageOutcome {
	// Emit run.stage.transition after a successful transition.
	emitStageTransition(ctx, s.opts.Observability, stageTransitionParams{
		EntityKey:  s.key,
		FromStatus: s.status,
		ToStatus:   toStatus,
		RunID:      s.opts.RunID,
	})
	entry.Duration = time.Since(s.stageStart)
	s.result.Stages = append(s.result.Stages, entry)
	s.result.StagesCompleted++
	return c.continueFrom(s, toStatus, false)
}

// continueFrom ends the run on a terminal status and otherwise continues the
// loop from it. A hold that landed on the dispatched step pauses the run.
func (c *RunController) continueFrom(s stageRun, toStatus string, hold bool) stageOutcome {
	if c.workflowSvc.ForLevel(s.opts.EntityType).IsTerminalStatus(toStatus) {
		return finishRun(s.result, toStatus, "completed", s.startTime)
	}
	if hold && c.sameStatus(s.opts.EntityType, s.status, toStatus) {
		return finishRun(s.result, toStatus, "paused", s.startTime)
	}
	return stageOutcome{nextStatus: toStatus}
}

// recordStageFailure marks the run as failed and emits one run.stage.error
// event. Callers choose the appropriate termination signal, such as
// stageOutcome{done: true} or false from runStage; this helper only mutates
// result and emits the event.
//
// params must be fully populated by the caller (EntityKey, Status, Phase,
// Error, RunID at minimum; ExitCode/Stderr/Stdout/Command/TranscriptPath for
// dispatch-path failures).
func recordStageFailure(
	ctx context.Context, opts RunOptions,
	result *RunResult, startTime time.Time,
	params stageErrorParams,
) {
	result.FinalStatus = params.Status
	result.Outcome = "failed"
	result.Error = params.Error
	result.TotalDuration = time.Since(startTime)
	emitStageError(ctx, opts.Observability, params)
}

// recordDispatchFailure writes a transcript for a failed dispatch and records
// the stage failure. Phase is always "dispatch". The transcript path rides on
// the same run.stage.error event when the write succeeds.
//
// Callers provide the command/exit/duration/stdout/stderr from whichever
// source carries them (AgentFailedError fields, DispatchResult fields, or the
// pre-built dispatchCmd with zero-valued outputs when neither is available).
func (c *RunController) recordDispatchFailure(
	ctx context.Context, opts RunOptions,
	result *RunResult, startTime time.Time,
	transcriptDisabled *bool, stageN int,
	currentStatus, provider, errMsg, command string,
	exitCode int, durationMS int64,
	stdout, stderr string,
) {
	relPath := c.maybeWriteTranscript(
		ctx, opts, transcriptDisabled,
		result.EntityKey, stageN, currentStatus, provider,
		command, exitCode, durationMS, stdout, stderr,
	)
	recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
		EntityKey:      result.EntityKey,
		Status:         currentStatus,
		Phase:          "dispatch",
		Error:          errMsg,
		ExitCode:       exitCode,
		Stderr:         stderr,
		Stdout:         stdout,
		Command:        command,
		RunID:          opts.RunID,
		TranscriptPath: relPath,
	})
}

func (c *RunController) recordInvalidEnvelope(ctx context.Context, stage spawnStage, errMsg string, result *DispatchResult) {
	keepRefusedReply(stage, result.Stdout)
	path := c.maybeWriteTranscript(ctx, stage.opts, stage.transcriptDisabled, stage.key, stage.stageN,
		stage.status, stage.action.Provider, result.Command, result.ExitCode, result.Duration.Milliseconds(), result.Stdout, result.Stderr)
	recordStageFailure(ctx, stage.opts, stage.result, stage.startTime, stageErrorParams{
		EntityKey: stage.key, Status: stage.status, Phase: "dispatch", Error: errMsg,
		ExitCode: result.ExitCode, Command: result.Command, RunID: stage.opts.RunID, TranscriptPath: path,
	})
}

// maybeWriteTranscript writes a per-dispatch transcript file if and only if
// observability is configured to capture transcripts, a project root was
// supplied, and the run-scoped disable latch has not tripped. It returns the
// project-relative transcript path on success (empty string in every other
// case). On write failure it emits exactly one run.transcript.warning per run
// and sets *transcriptDisabled = true to suppress all further attempts in
// this run.
//
// Parameters mirror writeTranscript: command/exitCode/durationMS/stdout/stderr
// are the raw dispatch outputs; stageN/status/provider determine the filename.
// The caller is expected to pass the LATEST command (preferring
// dispatchResult.Command, then agentErr.Command, then dispatchCmd) so that
// the transcript's COMMAND line exactly matches what was actually executed.
func (c *RunController) maybeWriteTranscript(
	ctx context.Context, opts RunOptions, transcriptDisabled *bool,
	entityKey string, stageN int, status, provider, command string,
	exitCode int, durationMS int64, stdout, stderr string,
) string {
	if !opts.Observability.CaptureAgentTranscripts {
		return ""
	}
	if opts.ProjectRoot == "" {
		return ""
	}
	if transcriptDisabled == nil || *transcriptDisabled {
		return ""
	}

	rel, err := writeTranscript(
		opts.ProjectRoot, opts.RunID, entityKey, stageN,
		status, provider, command,
		exitCode, durationMS, stdout, stderr,
	)
	if err != nil {
		// Warning carries the intended project-relative path so operators can
		// still locate the missing transcript in their mental model even when
		// the file itself could not be created.
		emitTranscriptWarning(ctx, opts.Observability, opts.RunID,
			relTranscriptPath(opts.RunID, entityKey, stageN, status, provider), err)
		*transcriptDisabled = true
		return ""
	}
	return rel
}

// selectDispatcher returns the AgentDispatcher for the given provider or
// launcher name. An empty key selects the "" key (default dispatcher).
// Canonical launcher/provider aliases (claude <-> anthropic, codex <-> openai)
// are accepted when the exact key is absent. Error text is unchanged.
func (c *RunController) selectDispatcher(provider string) (AgentDispatcher, error) {
	if d, ok := c.dispatchers[provider]; ok {
		return d, nil
	}
	if alias := dispatcherKeyAlias(provider); alias != "" {
		if d, ok := c.dispatchers[alias]; ok {
			return d, nil
		}
	}

	// Build list of available keys for the error message.
	keys := make([]string, 0, len(c.dispatchers))
	for k := range c.dispatchers {
		if k == "" {
			keys = append(keys, `""`)
		} else {
			keys = append(keys, k)
		}
	}
	return nil, fmt.Errorf(
		"no dispatcher configured for provider %q (available: %s)",
		provider,
		strings.Join(keys, ", "),
	)
}

func dispatcherKeyAlias(key string) string {
	switch key {
	case "claude":
		return "anthropic"
	case "anthropic":
		return "claude"
	case "codex":
		return "openai"
	case "openai":
		return "codex"
	default:
		return ""
	}
}
