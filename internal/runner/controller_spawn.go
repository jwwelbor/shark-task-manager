// The spawn_agent stage.

package runner

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// spawnStage is a stage that dispatches an agent.
type spawnStage struct {
	stageRun
	action             *config.PopulatedAction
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
	action *config.PopulatedAction, vars map[string]string, opts RunOptions,
	result *RunResult, stageStart, startTime time.Time,
	stageN int, transcriptDisabled *bool,
) stageOutcome {
	// stepInfo pins the dispatched step's own NextStatusInfo (currentStatus's
	// result_contract/outcome_roles/outcomes) before the POST-dispatch read.
	// The gate_result_v1 branch resolves its contract and role map from this
	// pinned snapshot, not the later read, so a step can never be validated
	// against a different step's configuration even if the entity's status
	// already moved by the time the post-dispatch read runs (e.g. an
	// out-of-band transition mid-dispatch).
	stepInfo := nextInfo
	stage := spawnStage{
		stageRun: stageRun{key: key, status: currentStatus, opts: opts, result: result, stageStart: stageStart, startTime: startTime},
		action:   action, stageN: stageN, transcriptDisabled: transcriptDisabled,
	}

	if opts.DryRun {
		return c.dryRunSpawn(ctx, stage, nextInfo, action, vars)
	}
	dispatcher, input, ok := c.prepareDispatch(ctx, stage, stepInfo, vars)
	if !ok {
		return stageOutcome{done: true}
	}
	var captureErr error
	stage, input, captureErr = c.prepareCaptureDispatch(ctx, stage, input)
	if captureErr != nil {
		return stage.fail(ctx, "review_capture", captureErr.Error())
	}
	previewCleanupAttempted := false
	defer cleanupDispatchPreview(input.ReviewPreviewPath, &previewCleanupAttempted)

	run, ok := c.dispatchAgent(ctx, stage, dispatcher, input)
	cleanupDispatchPreview(input.ReviewPreviewPath, &previewCleanupAttempted)
	if !ok {
		return stageOutcome{done: true}
	}
	if !c.admitDispatchResult(ctx, stage, run.result) {
		return stageOutcome{done: true}
	}
	run.result.Started = run.started

	// A Question responder has one additional parent-owned success step, kept
	// out of this function: see handleQuestionResponseHandoff.
	if opts.EntityType == string(models.EntityTypeQuestion) {
		return c.handleQuestionResponseHandoff(ctx, key, currentStatus, action, vars, opts, result, startTime, run.result)
	}

	result.StagesCompleted++
	postInfo, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return stage.fail(ctx, "post_dispatch", err.Error())
	}
	if len(postInfo.AvailableTransitions) == 0 {
		return c.handleTransitionlessDispatch(ctx, stage, stepInfo, run.result, postInfo)
	}
	return c.applyDispatchResult(ctx, stage, stepInfo, postInfo, run)
}

func cleanupDispatchPreview(path string, attempted *bool) {
	if *attempted {
		return
	}
	*attempted = true
	removeDispatchPreview(path)
}

func removeDispatchPreview(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("run.review_preview.cleanup_failed", "path", path, "error", err)
	}
}

func (c *RunController) handleTransitionlessDispatch(ctx context.Context, stage spawnStage, stepInfo *services.NextStatusInfo, dispatchResult *DispatchResult, postInfo *services.NextStatusInfo) stageOutcome {
	contract, err := resultContractFor(stepInfo)
	if err != nil {
		stage.result.StagesCompleted--
		return stage.fail(ctx, "result_contract", err.Error())
	}
	if contract == resultContractGateResultV1 {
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
		return stageOutcome{done: true}
	}
	return c.completeWithoutTransition(ctx, stage, dispatchResult, postInfo)
}

// prepareDispatch selects the dispatcher and builds its input.
func (c *RunController) prepareDispatch(ctx context.Context, stage spawnStage, stepInfo *services.NextStatusInfo, vars map[string]string) (AgentDispatcher, DispatchInput, bool) {
	dispatcher, err := c.selectDispatcher(stage.action.Provider)
	if err != nil {
		stage.fail(ctx, "dispatcher_selection", err.Error())
		return nil, DispatchInput{}, false
	}
	prompt, plan, ok := c.dispatchPrompt(ctx, stage, vars)
	if !ok {
		return nil, DispatchInput{}, false
	}
	return dispatcher, DispatchInput{
		Instruction:        prompt,
		ResultContract:     dispatchResultContract(stepInfo),
		WorkingDir:         stage.opts.WorkingDir,
		CandidatePathsFile: stage.opts.CandidatePathsFile,
		ReviewUnitsFile:    stage.opts.ReviewUnitsFile,
		approvedPlan:       plan,
		EntityKey:          stage.key,
		EntityType:         stage.opts.EntityType,
		Status:             stage.status,
		AgentType:          stage.action.AgentType,
		Model:              stage.action.Model,
	}, true
}

// dispatchPrompt assembles the worker prompt, appending the approved repair
// plan for the bug steps that need it.
func (c *RunController) dispatchPrompt(ctx context.Context, stage spawnStage, vars map[string]string) (string, *ApprovedPlan, bool) {
	prompt, err := c.assembler.AssemblePrompt(ctx, PromptAssemblyInput{
		Instruction: stage.action.Instruction,
		AgentType:   stage.action.AgentType,
		Vars:        vars,
		WorkingDir:  stage.opts.WorkingDir,
	})
	if err != nil {
		stage.fail(ctx, "prompt_assembly", err.Error())
		return "", nil, false
	}
	if !c.needsApprovedPlan(stage.opts.EntityType, stage.status) {
		return prompt, nil, true
	}
	plan, err := c.approvedBugPlan(ctx, stage.key, stage.opts.WorkingDir)
	if err != nil {
		stage.fail(ctx, "approved_plan", err.Error())
		return "", nil, false
	}
	return AppendApprovedBugPlan(prompt, plan), &plan, true
}

func (c *RunController) needsApprovedPlan(entityType, status string) bool {
	if entityType != "bug" || c.approvedBugPlan == nil {
		return false
	}
	bug := c.workflowSvc.ForLevel("bug")
	return bug.GetWorkflow().GetResultContract("plan_review") == config.ResultContractGateResultV1 &&
		BugNeedsApprovedPlan(bug.NormalizeStatus(status))
}

// dispatched is the result of a dispatch that returned without an error.
type dispatched struct {
	result            *DispatchResult
	started           time.Time
	triageNotesBefore int
}

// dispatchAgent builds the command, announces the dispatch and invokes the
// agent. It reports false after recording a failure.
func (c *RunController) dispatchAgent(ctx context.Context, stage spawnStage, dispatcher AgentDispatcher, input DispatchInput) (dispatched, bool) {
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

	run := dispatched{triageNotesBefore: c.countTriageNotes(ctx, stage.opts, stage.key, stage.status)}
	if run.triageNotesBefore >= 0 {
		env, envErr := trackerAttemptEnv(stage.opts.ProjectRoot, gateStageRunID(stage.opts.RunID, stage.key, stage.stageN))
		if envErr != nil {
			stage.fail(ctx, "tracker_attempt_ledger", envErr.Error())
			return dispatched{}, false
		}
		input.Env = append(input.Env, env...)
	}
	run.started = time.Now()
	result, err := dispatcher.Dispatch(ctx, input)
	if err != nil {
		c.recordDispatchError(ctx, stage, err, result, dispatchCmd)
		return dispatched{}, false
	}
	run.result = result
	return run, true
}

// dryRunSpawn renders the dispatch prompt without dispatching, then reports
// the dry-run action.
func (c *RunController) dryRunSpawn(
	ctx context.Context, stage spawnStage, nextInfo *services.NextStatusInfo,
	action *config.PopulatedAction, vars map[string]string,
) stageOutcome {
	if _, _, ok := c.dispatchPrompt(ctx, stage, vars); !ok {
		return stageOutcome{done: true}
	}
	return c.dryRunAction(ctx, stage.stageRun, nextInfo, action, "post_dispatch")
}
