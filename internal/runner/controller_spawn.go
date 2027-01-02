// The spawn_agent stage.

package runner

import (
	"context"
	"errors"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// spawnStage is a stage that dispatches an agent.
type spawnStage struct {
	stageRun
	action             *config.PopulatedAction
	decision           *routing.Decision
	stageN             int
	transcriptDisabled *bool
}

// handleSpawnAgent handles the spawn_agent action type: dispatches an agent,
// gates status advancement on exit code 0.
//
// stageN is the 1-based iteration counter from the run loop; it becomes the
// numeric prefix on transcript filenames (e.g. "1-in_development-anthropic.log").
//
// transcriptDisabled is a pointer to a run-scoped latch owned by Run(). Once a
// transcript write fails, maybeWriteTranscript emits run.transcript.warning
// exactly once and sets *transcriptDisabled = true to suppress attempts for the
// rest of the run.
func (c *RunController) handleSpawnAgent(
	ctx context.Context, key, currentStatus string,
	nextInfo *services.NextStatusInfo,
	action *config.PopulatedAction, decision *routing.Decision, vars map[string]string, opts RunOptions,
	result *RunResult, stageStart, startTime time.Time,
	stageN int, transcriptDisabled *bool,
) stageOutcome {
	stepInfo := nextInfo
	stage := spawnStage{
		stageRun: stageRun{key: key, status: currentStatus, opts: opts, result: result, stageStart: stageStart, startTime: startTime},
		action:   action, decision: decision, stageN: stageN, transcriptDisabled: transcriptDisabled,
	}

	if opts.dispatchBudget.exhausted() {
		return finishRun(result, currentStatus, "completed", startTime)
	}

	run, rowID, earlyOut, ok := c.executeSpawnDispatch(ctx, &stage, stepInfo, nextInfo, vars)
	if !ok {
		return earlyOut
	}
	if !c.admitDispatchResult(ctx, stage, run.result) {
		return stageOutcome{done: true}
	}
	run.result.Started = run.started

	out := c.completeSpawnStage(ctx, stage, stepInfo, vars, run)
	c.finishAdmittedStepRun(ctx, stage, rowID, run.result, out)
	return out
}

func (c *RunController) executeSpawnDispatch(
	ctx context.Context,
	stage *spawnStage,
	stepInfo, nextInfo *services.NextStatusInfo,
	vars map[string]string,
) (dispatched, int64, stageOutcome, bool) {
	if c.router != nil && stage.decision != nil && !stage.opts.DryRun {
		run, rowID, ok := c.dispatchRoutedStage(ctx, stage, stepInfo, vars)
		return run, rowID, stageOutcome{done: true}, ok
	}
	dispatcher, input, ok := c.prepareDispatch(ctx, *stage, stepInfo, vars)
	if !ok {
		return dispatched{}, 0, stageOutcome{done: true}, false
	}
	if stage.opts.DryRun {
		stage.opts.dispatchBudget.record()
		return dispatched{}, 0, c.dryRunAction(ctx, stage.stageRun, nextInfo, stage.action, "post_dispatch"), false
	}
	run, ok := c.dispatchAgent(ctx, *stage, dispatcher, input)
	return run, 0, stageOutcome{done: true}, ok
}

func (c *RunController) completeSpawnStage(
	ctx context.Context,
	stage spawnStage,
	stepInfo *services.NextStatusInfo,
	vars map[string]string,
	run dispatched,
) stageOutcome {
	if stage.opts.EntityType == string(models.EntityTypeQuestion) {
		return c.handleQuestionResponseHandoff(ctx, stage.key, stage.status, stage.action, vars, stage.opts, stage.result, stage.startTime, run.result)
	}
	stage.result.StagesCompleted++
	postInfo, err := c.transitioner.GetNextStatus(ctx, stage.key)
	if err != nil {
		keepRefusedReply(stage, run.result.Reply())
		return stage.fail(ctx, "post_dispatch", err.Error())
	}
	if len(postInfo.AvailableTransitions) == 0 {
		return c.handleTransitionlessDispatch(ctx, stage, stepInfo, run.result, postInfo)
	}
	return c.applyDispatchResult(ctx, stage, stepInfo, postInfo, run)
}

func (c *RunController) handleTransitionlessDispatch(ctx context.Context, stage spawnStage, stepInfo *services.NextStatusInfo, dispatchResult *DispatchResult, postInfo *services.NextStatusInfo) stageOutcome {
	contract, err := resultContractFor(stepInfo)
	if err != nil {
		stage.result.StagesCompleted--
		return stage.fail(ctx, "result_contract", err.Error())
	}
	if contract == resultContractGateResultV1 {
		keepRefusedReply(stage, dispatchResult.Reply())
		stage.result.StagesCompleted--
		if len(stage.result.Stages) > 0 {
			stage.result.Stages[len(stage.result.Stages)-1].OutputSummary = ""
		}
		message := "structured gate status changed to a terminal or transitionless state before result admission"
		transcriptPath := c.maybeWriteTranscript(ctx, stage.opts, stage.transcriptDisabled,
			stage.key, stage.stageN, stage.status, stage.action.Provider,
			dispatchResult.Command, dispatchResult.ExitCode, dispatchResult.Duration.Milliseconds(),
			dispatchResult.Stdout, dispatchResult.Stderr)
		recordStageFailure(ctx, stage.opts, stage.result, stage.startTime, stageErrorParams{
			EntityKey: stage.key, Status: stage.status, Phase: "gate_ingest", Error: message,
			ExitCode: dispatchResult.ExitCode, Command: dispatchResult.Command,
			RunID: stage.opts.RunID, TranscriptPath: transcriptPath,
		})
		return stageOutcome{done: true, failurePhase: "gate_ingest", failureClass: routing.FailureUnrecognized}
	}
	return c.completeWithoutTransition(ctx, stage, dispatchResult, postInfo)
}

// prepareDispatch selects the dispatcher and builds its input.
func (c *RunController) prepareDispatch(ctx context.Context, stage spawnStage, stepInfo *services.NextStatusInfo, vars map[string]string) (AgentDispatcher, DispatchInput, bool) {
	selector := stage.action.Provider
	if stage.decision != nil && !stage.decision.Chosen.IsZero() {
		selector = stage.decision.Chosen.Launcher
	}
	dispatcher, err := c.selectDispatcher(selector)
	if err != nil {
		stage.fail(ctx, "dispatcher_selection", err.Error())
		return nil, DispatchInput{}, false
	}
	prompt, ok := c.dispatchPrompt(ctx, stage, vars)
	if !ok {
		return nil, DispatchInput{}, false
	}
	return dispatcher, DispatchInput{
		Instruction:    prompt,
		ResultContract: dispatchResultContract(stepInfo),
		WorkingDir:     stage.opts.WorkingDir,
		EntityKey:      stage.key,
		EntityType:     stage.opts.EntityType,
		Status:         stage.status,
		AgentType:      stage.action.AgentType,
		Model:          stage.action.Model,
		Effort:         stage.action.Effort,
	}, true
}

// dispatchPrompt assembles the worker prompt, appending the approved repair
// plan for the bug steps that need it.
func (c *RunController) dispatchPrompt(ctx context.Context, stage spawnStage, vars map[string]string) (string, bool) {
	prompt, err := c.assembler.AssemblePrompt(ctx, PromptAssemblyInput{
		Instruction: stage.action.Instruction,
		AgentType:   stage.action.AgentType,
		Vars:        vars,
		WorkingDir:  stage.opts.WorkingDir,
	})
	if err != nil {
		stage.fail(ctx, "prompt_assembly", err.Error())
		return "", false
	}
	return prompt, true
}

// dispatched is the result of a dispatch that returned without an error.
type dispatched struct {
	result  *DispatchResult
	started time.Time
}

// dispatchAgent builds the command, announces the dispatch and invokes the
// agent. It reports false after recording a failure.
func (c *RunController) dispatchAgent(ctx context.Context, stage spawnStage, dispatcher AgentDispatcher, input DispatchInput) (dispatched, bool) {
	// Emit run.stage.dispatch just before invoking the agent. The command string
	// is pre-built from the dispatcher's BuildCommand(input) so the event carries
	// the EXACT CLI invocation (e.g. "claude -p ...") that will be executed. The
	// command is truncated inside emitStageDispatch.
	//
	// Check before building or logging the command. Dispatch repeats this check,
	// but by then a raw invalid effort would already appear in the event log.
	if preflighter, ok := dispatcher.(DispatchPreflighter); ok {
		if err := preflighter.Preflight(input); err != nil {
			phase := "dispatch"
			if errors.Is(err, errShellQuoteNUL) {
				phase = "shell_quote"
			}
			stage.fail(ctx, phase, err.Error())
			return dispatched{}, false
		}
	}

	// BuildCommand can fail when an argument cannot be represented as a POSIX
	// shell word (currently: NUL-byte in any argv element — see
	// errShellQuoteNUL in shell_quote.go). os/exec would reject such argv
	// with EINVAL anyway, so we surface the condition as a run.stage.error
	// with phase="shell_quote" and skip Dispatch entirely.
	dispatchCmd, buildErr := dispatcher.BuildCommand(input)
	if buildErr != nil {
		stage.fail(ctx, "shell_quote", buildErr.Error())
		return dispatched{}, false
	}
	emitStageDispatch(ctx, stage.opts.Observability, stageDispatchParams{
		EntityKey: stage.key,
		Status:    stage.status,
		AgentType: stage.action.AgentType,
		Provider:  stage.action.Provider,
		Command:   dispatchCmd,
		RunID:     stage.opts.RunID,
	})

	run := dispatched{}
	run.started = time.Now()
	stage.opts.dispatchBudget.record()
	result, err := dispatcher.Dispatch(ctx, input)
	if err != nil {
		c.recordDispatchError(ctx, stage, err, result, dispatchCmd)
		return dispatched{}, false
	}
	run.result = result
	return run, true
}
