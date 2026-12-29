package commands

import (
	"context"
	"errors"
	"fmt"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// runWiring is the shared collaborator set the top-level and child
// controllers are built from.
type runWiring struct {
	transitioner  runner.EntityTransitioner
	placeholders  runner.PlaceholderGenerator
	actionSvc     config.ActionService
	actionSvcRoot config.ActionService
	blocker       questionBlockChecker
	childrenSvc   runner.CascadeChildrenService
	gateIngest    *runner.GateIngestDeps
	workflowSvc   *workflow.Service
	dispatchers   map[string]runner.AgentDispatcher
	router        *services.RouteService
}

// prepare builds adapters and the gate coordinator, preflights Question
// blocks and acquires the run lease. paused reports a handled early return.
func (s *runInvocation) prepare(ctx context.Context) (paused bool, err error) {
	w := &s.wiring
	if w.transitioner, err = buildTransitioner(ctx, s.entityType); err != nil {
		return true, fmt.Errorf("failed to build transitioner for %s: %w", s.entityType, err)
	}
	w.placeholders = buildPlaceholderGenerator(ctx, s.entityType)
	// The gate coordinator is built once before any lease so a wiring failure
	// aborts before touching claim state; child controllers share it.
	if w.gateIngest, err = buildRunControllerGateIngestDeps(ctx); err != nil {
		return true, fmt.Errorf("build gate result ingestion dependencies: %w", err)
	}
	if w.actionSvcRoot, err = cli.GetActionService(ctx); err != nil {
		return true, fmt.Errorf("failed to initialize action service: %w", err)
	}
	w.actionSvc = narrowActionServiceForEntity(w.actionSvcRoot, s.entityType)
	w.blocker = cli.GetQuestionBlocker()
	w.childrenSvc = cli.GetPlanHierarchyService()
	w.workflowSvc = cli.GetWorkflowService()
	w.dispatchers = defaultDispatchers()
	if w.router, err = buildRunRouteService(ctx, w.dispatchers); err != nil {
		return true, err
	}
	return s.preflightAndClaim(ctx)
}

func buildRunRouteService(ctx context.Context, dispatchers map[string]runner.AgentDispatcher) (*services.RouteService, error) {
	cfg, _ := cli.GetConfig()
	if cfg != nil {
		if _, err := cfg.Routing(); err != nil {
			return nil, fmt.Errorf("parse routing config: %w", err)
		}
	}
	repo, err := cli.GetStepRunRepository(ctx)
	if err != nil {
		return nil, fmt.Errorf("initialize step_runs repository: %w", err)
	}
	return services.NewRouteService(cfg, repo, dispatcherUsabilityFunc(dispatchers)), nil
}

func (s *runInvocation) preflightAndClaim(ctx context.Context) (bool, error) {
	observeRunPreflightEntry(s)
	w := &s.wiring
	block, status, err := preflightCascadeQuestionBlock(ctx, w.transitioner, w.actionSvcRoot, w.childrenSvc, w.blocker, buildTransitioner, s.entityType, s.key)
	if err != nil {
		return true, fmt.Errorf("preflight cascade Question block for %s: %w", s.key, err)
	}
	if block != nil {
		return true, s.pause(status, block)
	}
	if paused, err := s.preflightReworkStop(ctx); paused || err != nil {
		return true, err
	}
	lease, qblock, status, err := acquireRunLeaseForRunnableActionWithRouteOptions(
		ctx, w.transitioner, w.actionSvc, w.blocker, s.entityType, s.key, runDryRun, s.harness, w.router,
		runRouteOptions{override: s.routeOverride, allowSameModel: s.allowSameModel, allowSameModelSet: s.allowSameModelSet},
		w.dispatchers,
	)
	if err != nil {
		var routeBlock *routeBlockError
		if errors.As(err, &routeBlock) {
			return true, s.pauseWithRouteBlock(status, routeBlock.block)
		}
		return true, fmt.Errorf("claim %s before run: %w", s.key, err)
	}
	s.lease = lease
	if qblock != nil {
		return true, s.pause(status, qblock)
	}
	return false, nil
}

func defaultDispatchers() map[string]runner.AgentDispatcher {
	claude, codex, agy := runner.NewClaudeDispatcher(), runner.NewCodexDispatcher(), runner.NewAgyDispatcher()
	return map[string]runner.AgentDispatcher{
		"":          claude,
		"anthropic": claude,
		"claude":    claude,
		"codex":     codex,
		"openai":    codex,
		"agy":       agy,
	}
}

// controllerDeps builds the dependency set for one controller. The top-level
// and every cascade-child controller go through here, so gate ingestion and
// the harness resolver cannot be wired into one and forgotten in the other.
func (s *runInvocation) controllerDeps(entityType string, t runner.EntityTransitioner, p runner.PlaceholderGenerator, a config.ActionService) runner.RunControllerDeps {
	w := &s.wiring
	var router runner.StepRouter
	if w.router != nil {
		router = w.router
	}
	return runner.RunControllerDeps{
		Transitioner:      t,
		Placeholders:      p,
		ActionSvc:         a,
		WorkflowSvc:       w.workflowSvc,
		Dispatchers:       w.dispatchers,
		PromptAssembler:   dispatchPromptAssembler(entityType),
		ChildrenSvc:       w.childrenSvc,
		RunChild:          s.runChild,
		QuestionResponses: buildQuestionResponsePersister(entityType),
		QuestionBlocker:   w.blocker,
		HarnessResolver:   cli.GetHarnessResolver(),
		GateIngest:        w.gateIngest,
		Router:            router,
	}
}

// runChild runs one cascade child with the same preflight and lease handling
// as the top-level run.
func (s *runInvocation) runChild(ctx context.Context, childType, key string, childOpts runner.RunOptions) (*runner.RunResult, error) {
	w := &s.wiring
	t, err := buildTransitioner(ctx, childType)
	if err != nil {
		return nil, fmt.Errorf("failed to build transitioner for %s %s: %w", childType, key, err)
	}
	childActionSvc := narrowActionServiceForEntity(w.actionSvcRoot, childType)
	controller, err := runner.NewRunController(s.controllerDeps(childType, t, buildPlaceholderGenerator(ctx, childType), childActionSvc))
	if err != nil {
		return nil, fmt.Errorf("failed to create cascade child controller for %s %s: %w", childType, key, err)
	}
	block, status, err := preflightCascadeQuestionBlock(ctx, t, w.actionSvcRoot, w.childrenSvc, w.blocker, buildTransitioner, childType, key)
	if err != nil {
		return nil, fmt.Errorf("preflight cascade Question block for %s %s: %w", childType, key, err)
	}
	if block != nil {
		return &runner.RunResult{EntityKey: key, FinalStatus: status, Outcome: "paused", QuestionBlock: block}, nil
	}
	if paused, err := reworkPause(ctx, t, childType, key); paused != nil || err != nil {
		return paused, err
	}
	lease, qblock, status, err := acquireCascadeChildLeaseWithRouter(ctx, t, childActionSvc, w.blocker, childType, key, childOpts, w.router, w.dispatchers)
	if err != nil {
		return handleCascadeChildLeaseErr(err, childType, key, status)
	}
	if qblock != nil {
		return &runner.RunResult{EntityKey: key, FinalStatus: status, Outcome: "paused", QuestionBlock: qblock}, nil
	}
	return runChildController(ctx, controller, lease, childType, key, childOpts)
}

func handleCascadeChildLeaseErr(err error, childType, key, status string) (*runner.RunResult, error) {
	var routeBlock *routeBlockError
	if errors.As(err, &routeBlock) {
		return &runner.RunResult{
			EntityKey:   key,
			FinalStatus: status,
			Stages:      make([]runner.StageLog, 0),
			Outcome:     "paused",
			Error:       formatRouteBlockMessage(routeBlock.block),
		}, nil
	}
	if errors.Is(err, claimrepo.ErrAlreadyClaimed) {
		return &runner.RunResult{EntityKey: key, Outcome: "paused", Error: fmt.Sprintf("cascade child %s %s is already claimed", childType, key)}, nil
	}
	return nil, fmt.Errorf("claim cascade child %s %s: %w", childType, key, err)
}

type cascadeChildController interface {
	Run(context.Context, string, runner.RunOptions) (*runner.RunResult, error)
}

func runChildController(ctx context.Context, c cascadeChildController, lease *activeRunLease, childType, key string, opts runner.RunOptions) (*runner.RunResult, error) {
	opts.EntityType = childType
	runCtx := ctx
	if lease != nil {
		opts.SessionID = lease.sessionID
		if lease.ctx != nil {
			runCtx = lease.ctx
		}
	}
	result, runErr := c.Run(runCtx, key, opts)
	outcome := "failed"
	if result != nil && result.Outcome != "" {
		outcome = result.Outcome
	}
	if releaseErr := lease.Release(outcome); releaseErr != nil {
		return result, fmt.Errorf("release cascade child claim for %s %s: %w", childType, key, releaseErr)
	}
	if runErr != nil {
		return nil, runErr
	}
	return result, nil
}
