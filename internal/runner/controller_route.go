// Route resolution, pre-work fallback loop, and step_runs lifecycle wiring for
// RunController (Phase 1: REQ-F-009..011, REQ-F-015, REQ-F-017, REQ-NF-004).

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	configaction "github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// StepRouter is the consumer-side routing and step_runs provenance interface
// used by RunController (TD-02, spec §2.4.4). Satisfied by *services.RouteService.
type StepRouter interface {
	Resolve(ctx context.Context, req services.RouteRequest) (routing.Decision, error)
	Apply(action *config.PopulatedAction, decision routing.Decision)
	StartAttempt(ctx context.Context, run models.StepRun) (int64, error)
	FinishAttempt(ctx context.Context, id int64, result models.StepRunResult, failureClass routing.FailureClass, outputTokens *int, reportedModel string) error
}

type attemptedRouteFailure struct {
	route  routing.Route
	result models.StepRunResult
	class  routing.FailureClass
}

func isDispatchActionType(actionType string) bool {
	return configaction.DispatchesWorker(actionType)
}

// resolveStageRoute runs route resolution BEFORE template rendering so
// vars["model_class"] is visible to templates (REQ-F-011). When c.router is
// nil, it is a no-op and vars["model_class"] stays "".
func (c *RunController) resolveStageRoute(
	ctx context.Context,
	stage stageRun,
	loop *runLoop,
	vars map[string]string,
) (*routing.Decision, bool) {
	if c.router == nil {
		return nil, true
	}
	rawAction, err := c.actionSvc.GetStatusAction(ctx, stage.status)
	if err != nil {
		stage.fail(ctx, "action_lookup", fmt.Sprintf("failed to get action for status %s: %v", stage.status, err))
		return nil, false
	}
	if rawAction == nil || !isDispatchActionType(rawAction.Action) {
		return nil, true
	}
	override, allowReason, allowSet := consumeStageRouteOverride(loop, stage.opts)
	routeKey := canonicalStageKey(stage.key, loop.nextInfo)
	dec, err := c.router.Resolve(ctx, services.RouteRequest{
		EntityType:        stage.opts.EntityType,
		EntityKey:         routeKey,
		Step:              stage.status,
		Action:            rawAction,
		Override:          override,
		AllowSameModel:    allowReason,
		AllowSameModelSet: allowSet,
	})
	if err != nil {
		stage.fail(ctx, "route_resolution", fmt.Sprintf("failed to resolve route for %s (%s): %v", stage.key, stage.status, err))
		return nil, false
	}
	if dec.Block != nil {
		stage.result.Error = formatRouteBlockError(dec.Block)
		finishRun(stage.result, stage.status, "paused", stage.startTime)
		return nil, false
	}
	if !stage.opts.DryRun && dec.AllUnavailable {
		stage.fail(ctx, "route_resolution", formatUnavailableRoutesError(dec))
		return nil, false
	}
	vars["model_class"] = dec.Class
	return &dec, true
}

func consumeStageRouteOverride(loop *runLoop, opts RunOptions) (string, string, bool) {
	if loop.routeOverrideConsumed {
		return "", "", false
	}
	loop.routeOverrideConsumed = true
	return opts.RouteOverride, opts.AllowSameModel, opts.AllowSameModelSet
}

func formatUnavailableRoutesError(dec routing.Decision) string {
	parts := make([]string, 0, len(dec.Skipped))
	for _, s := range dec.Skipped {
		if s.Detail != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", s.Route.String(), s.Detail))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s)", s.Route.String(), s.Reason))
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("no usable route available (first candidate %s)", dec.Chosen.String())
	}
	return fmt.Sprintf("no usable route available: %s", strings.Join(parts, "; "))
}

// dispatchRoutedStage renders the prompt once and executes the pre-work
// fallback and Phase 2 partway review/QA rerun loop over the resolved
// candidate routes (REQ-F-015, REQ-F-017, REQ-F-020, REQ-F-021).
func (c *RunController) dispatchRoutedStage(
	ctx context.Context,
	stage *spawnStage,
	stepInfo *services.NextStatusInfo,
	vars map[string]string,
) (dispatched, int64, bool) {
	prompt, ok := c.dispatchPrompt(ctx, *stage, vars)
	if !ok {
		return dispatched{}, 0, false
	}
	routes := uniqueCandidateRoutes(*stage.decision)
	rerunnable := isRerunnableStep(stage.action, c.workflowSvc, stage.opts.EntityType, stage.status)
	var preworkFailures []attemptedRouteFailure
	budgetRecorded := false

	for idx, route := range routes {
		attempt := idx + 1
		hasMore := idx+1 < len(routes)
		attemptStage := stageForRoute(*stage, route)
		run, rowID, fallback, done := c.runRouteAttempt(ctx, attemptStage, stepInfo, prompt, route, attempt, &budgetRecorded, rerunnable && hasMore)
		if done {
			stage.action.Provider = attemptStage.action.Provider
			stage.action.Model = attemptStage.action.Model
			return run, rowID, true
		}
		if fallback == nil {
			return dispatched{}, 0, false
		}
		preworkFailures = append(preworkFailures, attemptedRouteFailure{route: route, result: fallback.result, class: fallback.class})
		if hasMore {
			c.announceRouteFallback(ctx, attemptStage, route, routes[idx+1], attempt, fallback.class, fallback.tokens)
			continue
		}
		summary := formatAllPreworkFailed(preworkFailures)
		c.recordDispatchError(ctx, attemptStage, errors.New(summary), fallback.res, fallback.cmd)
		return dispatched{}, 0, false
	}
	return dispatched{}, 0, false
}

type preworkFallbackInfo struct {
	result models.StepRunResult
	class  routing.FailureClass
	tokens *int
	res    *DispatchResult
	cmd    string
}

func (c *RunController) runRouteAttempt(
	ctx context.Context,
	stage spawnStage,
	stepInfo *services.NextStatusInfo,
	prompt string,
	route routing.Route,
	attempt int,
	budgetRecorded *bool,
	allowPartwayRerun bool,
) (dispatched, int64, *preworkFallbackInfo, bool) {
	dispatcher, err := c.selectDispatcher(route.Launcher)
	if err != nil {
		stage.fail(ctx, "dispatcher_selection", err.Error())
		return dispatched{}, 0, nil, false
	}
	rowID, err := c.router.StartAttempt(ctx, buildStepRunRecord(stage, stepInfo, route, attempt))
	if err != nil {
		stage.fail(ctx, "step_run_start", fmt.Sprintf("failed to record step_run for %s (%s): %v", stage.key, stage.status, err))
		return dispatched{}, 0, nil, false
	}

	input := buildRoutedDispatchInput(stage, stepInfo, prompt, route)
	dispatchCmd, prefErr, ok := c.preflightAndBuildRouted(ctx, stage, dispatcher, input, rowID, route)
	if !ok {
		if prefErr != nil {
			return dispatched{}, 0, prefErr, false
		}
		return dispatched{}, 0, nil, false
	}

	var beforeSnap *rerunTreeSnapshot
	if allowPartwayRerun {
		beforeSnap, _ = captureRerunTreeSnapshot(ctx, stage.opts) // nil fails closed if git state is unavailable
	}

	c.recordRoutedDispatchStart(ctx, stage, route, attempt, dispatchCmd, budgetRecorded)

	started := time.Now()
	res, dispErr := dispatcher.Dispatch(ctx, input)
	if dispErr == nil && res != nil && res.ExitCode == 0 {
		return dispatched{result: res, started: started}, rowID, nil, true
	}
	fb := c.handleFailedAttempt(ctx, stage, stepInfo, route, rowID, res, dispErr, dispatchCmd, allowPartwayRerun, beforeSnap)
	return dispatched{}, 0, fb, false
}

func (c *RunController) recordRoutedDispatchStart(
	ctx context.Context,
	stage spawnStage,
	route routing.Route,
	attempt int,
	dispatchCmd string,
	budgetRecorded *bool,
) {
	emitStageDispatch(ctx, stage.opts.Observability, stageDispatchParams{
		EntityKey:   stage.key,
		Status:      stage.status,
		AgentType:   stage.action.AgentType,
		Provider:    stage.action.Provider,
		Command:     dispatchCmd,
		RunID:       stage.opts.RunID,
		Route:       route.String(),
		ModelClass:  stage.decision.Class,
		RouteSource: string(stage.decision.Source),
		Attempt:     attempt,
	})
	if !*budgetRecorded {
		*budgetRecorded = true
		stage.opts.dispatchBudget.record()
	}
}

func (c *RunController) preflightAndBuildRouted(
	ctx context.Context,
	stage spawnStage,
	dispatcher AgentDispatcher,
	input DispatchInput,
	rowID int64,
	route routing.Route,
) (string, *preworkFallbackInfo, bool) {
	if preflighter, ok := dispatcher.(DispatchPreflighter); ok {
		if err := preflighter.Preflight(input); err != nil {
			if errors.Is(err, errShellQuoteNUL) {
				c.finishStepRunBestEffort(ctx, stage.key, stage.status, rowID, models.StepRunResultPartwayFailed, routing.FailureUnrecognized, nil, "")
				stage.fail(ctx, "shell_quote", err.Error())
				return "", nil, false
			}
			fb := c.handleFailedAttempt(ctx, stage, nil, route, rowID, nil, err, "", false, nil)
			return "", fb, false
		}
	}
	dispatchCmd, buildErr := dispatcher.BuildCommand(input)
	if buildErr != nil {
		c.finishStepRunBestEffort(ctx, stage.key, stage.status, rowID, models.StepRunResultPartwayFailed, routing.FailureUnrecognized, nil, "")
		stage.fail(ctx, "shell_quote", buildErr.Error())
		return "", nil, false
	}
	return dispatchCmd, nil, true
}

func (c *RunController) handleFailedAttempt(
	ctx context.Context,
	stage spawnStage,
	stepInfo *services.NextStatusInfo,
	route routing.Route,
	rowID int64,
	res *DispatchResult,
	dispErr error,
	dispatchCmd string,
	allowPartwayRerun bool,
	beforeSnap *rerunTreeSnapshot,
) *preworkFallbackInfo {
	if dispErr == nil && res != nil && res.ExitCode != 0 {
		dispErr = &AgentFailedError{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr, Command: res.Command}
	}
	failClass, outTokens := classifyLauncherFailure(route.Launcher, res, dispErr)
	if IsPreWorkFailure(failClass, outTokens) {
		c.finishStepRunBestEffort(ctx, stage.key, stage.status, rowID, models.StepRunResultPreworkFailed, failClass, outTokens, "")
		return &preworkFallbackInfo{result: models.StepRunResultPreworkFailed, class: failClass, tokens: outTokens, res: res, cmd: dispatchCmd}
	}
	reported := ""
	if res != nil {
		reported = res.ReportedModel
	}
	c.finishStepRunBestEffort(ctx, stage.key, stage.status, rowID, models.StepRunResultPartwayFailed, failClass, outTokens, reported)
	if canRerunPartwayFailure(ctx, c, stage, stepInfo, beforeSnap, allowPartwayRerun) {
		return &preworkFallbackInfo{result: models.StepRunResultPartwayFailed, class: failClass, tokens: outTokens, res: res, cmd: dispatchCmd}
	}
	c.recordDispatchError(ctx, stage, dispErr, res, dispatchCmd)
	return nil
}

func (c *RunController) announceRouteFallback(
	ctx context.Context,
	stage spawnStage,
	failedRoute, nextRoute routing.Route,
	attempt int,
	failClass routing.FailureClass,
	outTokens *int,
) {
	emitStageRouteFallback(ctx, stage.opts.Observability, stageRouteFallbackParams{
		EntityKey:    stage.key,
		Status:       stage.status,
		RunID:        stage.opts.RunID,
		Route:        failedRoute.String(),
		NextRoute:    nextRoute.String(),
		FailureClass: string(failClass),
		Attempt:      attempt,
		OutputTokens: outTokens,
	})
	if stage.opts.Progress != nil {
		stage.opts.Progress(RunProgress{
			Iteration:    stage.stageN,
			EntityKey:    stage.key,
			Status:       stage.status,
			Phase:        "route_fallback",
			Action:       stage.action.Action,
			AgentType:    stage.action.AgentType,
			Provider:     stage.action.Provider,
			Route:        failedRoute.String(),
			NextRoute:    nextRoute.String(),
			ModelClass:   stage.decision.Class,
			RouteSource:  string(stage.decision.Source),
			FailureClass: string(failClass),
			Attempt:      attempt,
		})
	}
}

func (c *RunController) finishAdmittedStepRun(ctx context.Context, stage spawnStage, rowID int64, res *DispatchResult, out stageOutcome) {
	if c.router == nil || rowID == 0 {
		return
	}
	stepResult := models.StepRunResultSucceeded
	failClass := routing.FailureNone
	if stage.result.Outcome == "failed" {
		stepResult = models.StepRunResultPartwayFailed
		failClass = admittedStageFailureClass(out)
	}
	var tokens *int
	var reported string
	if res != nil {
		tokens = res.OutputTokens
		reported = res.ReportedModel
	}
	c.finishStepRunBestEffort(ctx, stage.key, stage.status, rowID, stepResult, failClass, tokens, reported)
}

func admittedStageFailureClass(out stageOutcome) routing.FailureClass {
	if out.failureClass != "" {
		return out.failureClass
	}
	switch out.failurePhase {
	case "outcome", "parking_auto_exit":
		return routing.FailureInvalidOutput
	default:
		return routing.FailureUnrecognized
	}
}

func (c *RunController) finishStepRunBestEffort(
	ctx context.Context,
	entityKey, status string,
	rowID int64,
	result models.StepRunResult,
	failClass routing.FailureClass,
	outputTokens *int,
	reportedModel string,
) {
	if c.router == nil || rowID == 0 {
		return
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := c.router.FinishAttempt(finishCtx, rowID, result, failClass, outputTokens, reportedModel); err != nil {
		// Advisory stderr diagnostic: write error cannot change the primary stage outcome.
		_, _ = fmt.Fprintf(c.errWriter(), "warning: failed to close step_run for %s (%s): %v\n", entityKey, status, err)
	}
}

func (c *RunController) errWriter() io.Writer {
	if c.stderr != nil {
		return c.stderr
	}
	return os.Stderr
}

func classifyLauncherFailure(launcher string, res *DispatchResult, err error) (routing.FailureClass, *int) {
	switch launcher {
	case routing.LauncherClaude:
		return ClassifyClaude(res, err)
	case routing.LauncherCodex:
		return ClassifyCodex(res, err)
	case routing.LauncherAgy:
		return ClassifyAgy(res, err)
	default:
		return ClassifyClaude(res, err)
	}
}

func uniqueCandidateRoutes(dec routing.Decision) []routing.Route {
	raw := make([]routing.Route, 0, 1+len(dec.Fallbacks))
	if !dec.Chosen.IsZero() {
		raw = append(raw, dec.Chosen)
	}
	raw = append(raw, dec.Fallbacks...)
	seen := make(map[string]struct{}, len(raw))
	out := make([]routing.Route, 0, len(raw))
	for _, r := range raw {
		key := r.String()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
	}
	return out
}

func stageForRoute(stage spawnStage, route routing.Route) spawnStage {
	act := *stage.action
	preserveLegacyProvider := stage.action.Class == "" &&
		stage.decision != nil &&
		stage.decision.Source == routing.SourceWorkflowStep &&
		route == stage.decision.Chosen &&
		act.Provider != ""
	if !preserveLegacyProvider {
		act.Provider = routing.ProviderForLauncher(route.Launcher)
	}
	act.Model = route.Model
	stage.action = &act
	return stage
}

func canonicalStageKey(fallback string, info *services.NextStatusInfo) string {
	if info != nil && strings.TrimSpace(info.EntityKey) != "" {
		return info.EntityKey
	}
	return fallback
}

func buildStepRunRecord(stage spawnStage, stepInfo *services.NextStatusInfo, route routing.Route, attempt int) models.StepRun {
	ind := models.StepRunIndependenceNotRequired
	if stage.decision.Independence != "" {
		ind = models.StepRunIndependence(stage.decision.Independence)
	}
	return models.StepRun{
		EntityType:     models.EntityType(stage.opts.EntityType),
		EntityKey:      canonicalStageKey(stage.key, stepInfo),
		Step:           stage.status,
		Attempt:        attempt,
		Launcher:       route.Launcher,
		RequestedModel: route.Model,
		ModelClass:     stage.decision.Class,
		RouteSource:    string(stage.decision.Source),
		RecordedBy:     models.StepRunRecordedByRun,
		SessionID:      stage.opts.SessionID,
		RunID:          stage.opts.RunID,
		Result:         models.StepRunResultRunning,
		Independence:   ind,
		OverrideReason: stage.decision.OverrideReason,
	}
}

func buildRoutedDispatchInput(stage spawnStage, stepInfo *services.NextStatusInfo, prompt string, route routing.Route) DispatchInput {
	return DispatchInput{
		Instruction:    prompt,
		ResultContract: dispatchResultContract(stepInfo),
		WorkingDir:     stage.opts.WorkingDir,
		EntityKey:      stage.key,
		EntityType:     stage.opts.EntityType,
		Status:         stage.status,
		AgentType:      stage.action.AgentType,
		Model:          route.Model,
		Effort:         stage.action.Effort,
	}
}

func formatAllPreworkFailed(failures []attemptedRouteFailure) string {
	allPrework := true
	for _, f := range failures {
		if f.result != models.StepRunResultPreworkFailed {
			allPrework = false
			break
		}
	}
	parts := make([]string, 0, len(failures))
	for _, f := range failures {
		if allPrework {
			parts = append(parts, fmt.Sprintf("%s (%s)", f.route.String(), f.class))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s: %s)", f.route.String(), f.result, f.class))
		}
	}
	if allPrework {
		return fmt.Sprintf("all %d routes pre-work failed: %s", len(failures), strings.Join(parts, ", "))
	}
	return fmt.Sprintf("all %d routes failed: %s", len(failures), strings.Join(parts, ", "))
}
