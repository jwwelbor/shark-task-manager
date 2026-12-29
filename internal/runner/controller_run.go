// The orchestration loop of RunController.

package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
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
	// failurePhase records the stage failure phase (e.g., "post_dispatch",
	// "transition", "outcome", "gate_ingest") when a stage fails.
	failurePhase string
	// failureClass carries the explicit routing.FailureClass when known.
	failureClass routing.FailureClass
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

	if opts.dispatchBudget == nil && opts.MaxDispatches > 0 {
		opts.dispatchBudget = newDispatchBudget(opts.MaxDispatches)
	}

	nextInfo, done, err := c.openRun(ctx, key, opts, result, startTime)
	if err != nil {
		return nil, err
	}
	if done {
		return result, nil
	}

	loop := &runLoop{
		key: key, opts: opts, result: result, startTime: startTime,
		status: nextInfo.CurrentStatus, nextInfo: nextInfo,
	}
	loop.opts.rework = newReworkGuard(opts)
	defer loop.opts.rework.pin.close()
	for c.runStage(ctx, loop) {
	}
	if loop.iteration == 1 && loop.bindingErr != nil {
		return nil, loop.bindingErr
	}
	return result, nil
}

// openRun reads the initial status and reports whether the run ends before the
// main loop starts.
func (c *RunController) openRun(ctx context.Context, key string, opts RunOptions, result *RunResult, startTime time.Time) (*services.NextStatusInfo, bool, error) {
	// Step 1: Get initial entity status.
	nextInfo, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get status for %s: %w", key, err)
	}

	currentStatus := nextInfo.CurrentStatus

	// Step 2: Already terminal? Return immediately.
	if nextInfo.IsTerminal {
		// Question uses NextStatusInfo.IsTerminal as a non-dispatching signal
		// for responder-less checkpoints as well as durable terminal states.
		// Those checkpoints must preserve keyed-next's pause semantics in every
		// runner entry point; only resolved/withdrawn/superseded are completed
		// Question terminals.
		outcome := "already_terminal"
		if isQuestionResponderPauseCheckpoint(opts.EntityType, currentStatus) {
			outcome = "paused"
		}
		finishRun(result, currentStatus, outcome, startTime)
		return nextInfo, true, nil
	}

	// Gate a direct runner invocation after identity/status are known but before
	// any placeholder, action, worker, or transition work. CLI preflight uses
	// this same checker before lease acquisition; retaining it here protects
	// direct controller consumers and cascade child controllers as well.
	if c.questionBlocker != nil && opts.EntityType != "" {
		block, err := c.questionBlocker.Check(ctx, models.EntityType(opts.EntityType), key)
		if err != nil {
			return nil, false, fmt.Errorf("check Question block for %s: %w", key, err)
		}
		if block != nil {
			result.QuestionBlock = block
			finishRun(result, currentStatus, "paused", startTime)
			return nextInfo, true, nil
		}
	}
	return nextInfo, false, nil
}

// runLoop is the state the main loop carries from one stage to the next.
type runLoop struct {
	key        string
	opts       RunOptions
	result     *RunResult
	startTime  time.Time
	status     string
	nextInfo   *services.NextStatusInfo
	iteration  int
	bindingErr error
	// transcriptDisabled is a RUN-SCOPED latch: once any transcript write fails,
	// maybeWriteTranscript emits run.transcript.warning exactly once and sets
	// this flag to true to suppress all further write attempts for the remainder
	// of the run — at most one warning per run, without caching prior errors.
	transcriptDisabled    bool
	routeOverrideConsumed bool
}

// runStage runs one iteration of the main loop and reports whether another one
// follows.
func (c *RunController) runStage(ctx context.Context, loop *runLoop) bool {
	stage := stageRun{
		key: loop.key, status: loop.status, opts: loop.opts,
		result: loop.result, startTime: loop.startTime,
	}
	// Check context cancellation at the top of each iteration.
	if ctxErr := ctx.Err(); ctxErr != nil {
		stage.fail(ctx, "context", ctxErr.Error())
		return false
	}
	if loop.opts.dispatchBudget.exhausted() {
		return c.stopAtDispatchBudget(ctx, loop)
	}

	loop.iteration++
	announceStage(ctx, stage, loop.iteration)
	stage.stageStart = time.Now()

	vars, ok := c.stageVars(ctx, stage)
	if !ok {
		return false
	}
	action, decision, ok := c.stageAction(ctx, stage, loop, vars, loop.iteration)
	if !ok {
		return false
	}
	opts, err := c.resolveResearchRoot(ctx, loop.opts, stage.status, action.Action)
	if err != nil {
		loop.bindingErr = fmt.Errorf("bind working directory for %s: %w", stage.key, err)
		stage.fail(ctx, "research_evidence_root", loop.bindingErr.Error())
		return false
	}
	stage.opts, loop.opts = opts, opts
	outcome := c.handleAction(ctx, stage, loop, action, decision, vars)
	if outcome.done {
		return false
	}
	// A bug worker that routes to its own status has not advanced.
	// Stop this invocation rather than repeatedly dispatching without progress.
	if c.bugStalled(stage, action.Action, outcome.nextStatus) {
		finishRun(stage.result, stage.status, "paused", stage.startTime)
		return false
	}
	if reworkHalted(ctx, stage, outcome.nextStatus) {
		return false
	}
	return c.advanceLoop(ctx, loop, outcome)
}

// announceStage emits run.stage.start for this iteration.
func announceStage(ctx context.Context, stage stageRun, iteration int) {
	if stage.opts.Progress != nil {
		stage.opts.Progress(RunProgress{
			Iteration: iteration,
			EntityKey: stage.key,
			Status:    stage.status,
			Phase:     "iteration",
		})
	}
	emitStageStart(ctx, stage.opts.Observability, stageStartParams{
		EntityKey: stage.key,
		Status:    stage.status,
		Iteration: iteration,
		RunID:     stage.opts.RunID,
	})
}

// stageVars builds the template variables for instruction rendering.
func (c *RunController) stageVars(ctx context.Context, stage stageRun) (map[string]string, bool) {
	// Step 3: Get template variables for instruction rendering.
	var vars map[string]string
	if c.placeholders != nil {
		var err error
		vars, err = c.placeholders.GeneratePlaceholders(ctx, stage.key)
		if err != nil {
			stage.fail(ctx, "placeholders", fmt.Sprintf("failed to generate placeholders for %s: %v", stage.key, err))
			return nil, false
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
	if _, hErr := services.MergeResolvedHarness(ctx, c.harnessResolver, stage.opts.EntityType, stage.key, stage.opts.HarnessOverride, vars); hErr != nil {
		// HarnessResolver.Resolve is documented to always return a
		// nil error (claim-read failures degrade internally per
		// D-F01-05); this branch exists only to fail loudly if that
		// contract is ever violated, rather than silently dropping
		// the error.
		stage.fail(ctx, "harness_resolution", fmt.Sprintf("failed to resolve harness identity for %s: %v", stage.key, hErr))
		return nil, false
	}
	// Always present (D-F01-07 / REQ-F-011): populated by resolveStageRoute
	// before template rendering for dispatch actions, empty otherwise.
	vars["model_class"] = ""
	return vars, true
}

// stageAction resolves routing before rendering (REQ-F-011) and loads the
// populated orchestrator action for the stage's status.
func (c *RunController) stageAction(ctx context.Context, stage stageRun, loop *runLoop, vars map[string]string, iteration int) (*config.PopulatedAction, *routing.Decision, bool) {
	decision, ok := c.resolveStageRoute(ctx, stage, loop, vars)
	if !ok {
		return nil, nil, false
	}
	// Step 4: Get populated orchestrator action for current status.
	action, err := c.actionSvc.GetStatusActionPopulated(ctx, stage.status, vars)
	if err != nil {
		stage.fail(ctx, "action_lookup", fmt.Sprintf("failed to get action for status %s: %v", stage.status, err))
		return nil, nil, false
	}
	// Step 5: No action configured for this status — stop with no_action.
	if action == nil {
		finishRun(stage.result, stage.status, "no_action", stage.startTime)
		return nil, nil, false
	}
	if decision != nil && c.router != nil {
		c.router.Apply(action, *decision)
	}
	if stage.opts.Progress != nil {
		p := RunProgress{
			Iteration: iteration,
			EntityKey: stage.key,
			Status:    stage.status,
			Phase:     "action",
			Action:    action.Action,
			AgentType: action.AgentType,
			Provider:  action.Provider,
		}
		if decision != nil {
			p.Route = decision.Chosen.String()
			p.ModelClass = decision.Class
			p.RouteSource = string(decision.Source)
		}
		stage.opts.Progress(p)
	}
	return action, decision, true
}

// handleAction is step 6: it routes by action type.
func (c *RunController) handleAction(ctx context.Context, stage stageRun, loop *runLoop, action *config.PopulatedAction, decision *routing.Decision, vars map[string]string) stageOutcome {
	key, status, opts, result := stage.key, stage.status, stage.opts, stage.result
	switch action.Action {
	case config.ActionPause, config.ActionWaitForTriage:
		return finishRun(result, status, "paused", stage.startTime)

	case config.ActionArchive:
		result.Stages = append(result.Stages, StageLog{
			EntityKey: key,
			Status:    status,
			Action:    action.Action,
			Duration:  time.Since(stage.stageStart),
		})
		result.StagesCompleted++
		return finishRun(result, status, "completed", stage.startTime)

	case config.ActionAdvanceStatus:
		return c.handleAdvanceStatus(ctx, key, status, loop.nextInfo, action, opts, result, stage.stageStart, stage.startTime)

	case config.ActionSpawnAgent, config.ActionCheckOrResume:
		return c.handleSpawnAgent(ctx, key, status, loop.nextInfo, action, decision, vars, opts, result, stage.stageStart, stage.startTime, loop.iteration, &loop.transcriptDisabled)

	case config.ActionCascade:
		return c.handleCascade(ctx, key, status, loop.nextInfo, action, opts, result, stage.stageStart, stage.startTime)

	default:
		return stage.fail(ctx, "unknown_action", fmt.Sprintf("unknown action type %q for status %s", action.Action, status))
	}
}

// bugStalled reports whether a bug worker routed to its own status.
func (c *RunController) bugStalled(stage stageRun, action, nextStatus string) bool {
	if stage.opts.EntityType != "bug" || (action != config.ActionSpawnAgent && action != config.ActionCheckOrResume) {
		return false
	}
	bug := c.workflowSvc.ForLevel("bug")
	return strings.EqualFold(bug.NormalizeStatus(nextStatus), bug.NormalizeStatus(stage.status))
}

// advanceLoop moves the loop to the stage's next status.
func (c *RunController) advanceLoop(ctx context.Context, loop *runLoop, outcome stageOutcome) bool {
	loop.status = outcome.nextStatus
	if outcome.nextInfo != nil {
		loop.nextInfo = outcome.nextInfo
		return true
	}
	if loop.opts.DryRun {
		return true
	}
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
	refreshed, err := c.transitioner.GetNextStatus(ctx, loop.key)
	if err != nil {
		stage := stageRun{key: loop.key, status: loop.status, opts: loop.opts, result: loop.result, startTime: loop.startTime}
		stage.fail(ctx, "next_stage_status", fmt.Sprintf("failed to refresh status for %s before the next stage: %v", loop.key, err))
		return false
	}
	loop.nextInfo = refreshed
	return true
}

// stopAtDispatchBudget ends the loop cleanly once MaxDispatches is reached,
// preserving paused outcome semantics when the landing status is a pause/wait
// stage.
func (c *RunController) stopAtDispatchBudget(ctx context.Context, loop *runLoop) bool {
	outcome := "completed"
	if action, err := c.actionSvc.GetStatusAction(ctx, loop.status); err == nil && action != nil {
		if action.Action == config.ActionPause || action.Action == config.ActionWaitForTriage {
			outcome = "paused"
		}
	}
	finishRun(loop.result, loop.status, outcome, loop.startTime)
	return false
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

func (c *RunController) resolveResearchRoot(ctx context.Context, opts RunOptions, status, action string) (RunOptions, error) {
	if opts.DryRun || opts.EntityType == "bug" || opts.WorkingDir == "" || opts.ResearchRoot != "" {
		return opts, nil
	}
	switch action {
	case config.ActionSpawnAgent, config.ActionCheckOrResume, config.ActionAdvanceStatus, config.ActionCascade:
	default:
		return opts, nil
	}
	if !services.CanReadResearchAt(c.workflowSvc.ForLevel(opts.EntityType), status) {
		return opts, nil
	}
	if err := ValidateBugWorkingDir(ctx, opts.ProjectRoot, opts.WorkingDir); err != nil {
		return opts, fmt.Errorf("research working directory: %w", err)
	}
	project, err := BugWorktreeProjectRoot(ctx, opts.ProjectRoot, opts.WorkingDir)
	if err != nil {
		return opts, fmt.Errorf("research working directory: %w", err)
	}
	opts.WorkingDir = project
	opts.ResearchRoot = project
	return opts, nil
}
