package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

// StepRunRepository is the consumer-side persistence interface RouteService
// uses to record and close step_runs rows (TD-02, REQ-F-017, REQ-F-018).
type StepRunRepository interface {
	Insert(ctx context.Context, run *models.StepRun) (int64, error)
	Finish(ctx context.Context, id int64, result models.StepRunResult, failureClass string, outputTokens *int, reportedModel string) (bool, error)
	FinishBySession(ctx context.Context, sessionID, outcome string) (int64, error)
}

// RouteUsabilityFunc reports whether a candidate route is locally runnable for
// the requested effort (nil means usable; non-nil is recorded as skipped).
type RouteUsabilityFunc func(route routing.Route, effort string) error

// RouteRequest carries the per-step inputs for RouteService.Resolve.
type RouteRequest struct {
	EntityType string
	EntityKey  string
	Step       string
	Action     *config.OrchestratorAction
	Override   string
}

// HostRunInput carries the inputs for recording a host-dispatched worker run
// from `shark claim --route` (REQ-F-018).
type HostRunInput struct {
	EntityType string
	EntityKey  string
	Step       string
	SessionID  string
	Route      string
	Action     *config.OrchestratorAction
}

// RouteService orchestrates model/class route resolution and step_runs
// provenance writes without coupling services to internal/runner (TD-02).
type RouteService struct {
	cfg    *config.Config
	repo   StepRunRepository
	usable RouteUsabilityFunc
}

// NewRouteService constructs a RouteService. cfg, repo, and usable are each
// optional: nil cfg uses shipped defaults, nil repo skips provenance writes on
// read-only callers, and nil usable treats all candidates as locally runnable.
func NewRouteService(cfg *config.Config, repo StepRunRepository, usable RouteUsabilityFunc) *RouteService {
	return &RouteService{
		cfg:    cfg,
		repo:   repo,
		usable: usable,
	}
}

// Resolve parses project routing config on demand (TD-03) and resolves the
// route decision through the single pure resolver (REQ-F-009, REQ-F-010).
func (s *RouteService) Resolve(_ context.Context, req RouteRequest) (routing.Decision, error) {
	routingCfg, err := s.cfg.Routing()
	if err != nil {
		return routing.Decision{}, fmt.Errorf("parse routing config: %w", err)
	}
	in := routing.Input{
		EntityType: req.EntityType,
		Step:       req.Step,
		Config:     routingCfg,
		Override:   strings.TrimSpace(req.Override),
		Usable:     s.usable,
	}
	if req.Action != nil {
		in.StepClass = req.Action.Class
		in.StepProvider = req.Action.Provider
		in.StepModel = req.Action.Model
		in.Effort = req.Action.Effort
	}
	return routing.Resolve(in)
}

// Apply writes the chosen route's provider (TD-04 vocabulary) and model onto
// action. A legacy-pinned action (empty Class) whose decision came from
// workflow_step is left untouched (spec §2.4.4, TC-03).
func (s *RouteService) Apply(action *config.PopulatedAction, decision routing.Decision) {
	if action == nil || decision.Chosen.IsZero() {
		return
	}
	if action.Class == "" && decision.Source == routing.SourceWorkflowStep {
		return
	}
	action.Provider = routing.ProviderForLauncher(decision.Chosen.Launcher)
	action.Model = decision.Chosen.Model
}

// StartAttempt inserts a running step_runs row before a dispatch attempt
// begins (REQ-F-017). Returns (0, nil) when no repository is configured.
func (s *RouteService) StartAttempt(ctx context.Context, run models.StepRun) (int64, error) {
	if s.repo == nil {
		return 0, nil
	}
	if run.Result == "" {
		run.Result = models.StepRunResultRunning
	}
	if run.RecordedBy == "" {
		run.RecordedBy = models.StepRunRecordedByRun
	}
	if run.Independence == "" {
		run.Independence = models.StepRunIndependenceNotRequired
	}
	id, err := s.repo.Insert(ctx, &run)
	if err != nil {
		return 0, fmt.Errorf("start step_run for %s %s: %w", run.EntityKey, run.Step, err)
	}
	return id, nil
}

// FinishAttempt performs a guarded terminal update on a step_runs row (REQ-F-017).
func (s *RouteService) FinishAttempt(
	ctx context.Context,
	id int64,
	result models.StepRunResult,
	failureClass routing.FailureClass,
	outputTokens *int,
	reportedModel string,
) error {
	if s.repo == nil || id == 0 {
		return nil
	}
	if _, err := s.repo.Finish(ctx, id, result, string(failureClass), outputTokens, reportedModel); err != nil {
		return fmt.Errorf("finish step_run %d: %w", id, err)
	}
	return nil
}

// StartHostRun records a host-dispatched worker run from `shark claim --route`
// (REQ-F-018). When the supplied route matches the step's resolved chosen or
// fallback route, it inherits that decision's class and source; otherwise it
// is recorded as an explicit flag override.
func (s *RouteService) StartHostRun(ctx context.Context, in HostRunInput) (int64, error) {
	if s.repo == nil {
		return 0, fmt.Errorf("start host step_run: repository is not configured")
	}
	target, err := routing.ParseTarget(strings.TrimSpace(in.Route))
	if err != nil {
		return 0, err
	}
	chosen, modelClass, routeSource, err := s.resolveHostRoute(ctx, in, target)
	if err != nil {
		return 0, err
	}
	run := &models.StepRun{
		EntityType:     models.EntityType(in.EntityType),
		EntityKey:      strings.ToUpper(strings.TrimSpace(in.EntityKey)),
		Step:           in.Step,
		Attempt:        1,
		Launcher:       chosen.Launcher,
		RequestedModel: chosen.Model,
		ModelClass:     modelClass,
		RouteSource:    routeSource,
		RecordedBy:     models.StepRunRecordedByClaim,
		SessionID:      in.SessionID,
		Result:         models.StepRunResultRunning,
		Independence:   models.StepRunIndependenceNotRequired,
	}
	id, err := s.repo.Insert(ctx, run)
	if err != nil {
		return 0, fmt.Errorf("start host step_run for %s %s: %w", run.EntityKey, run.Step, err)
	}
	return id, nil
}

func (s *RouteService) resolveHostRoute(ctx context.Context, in HostRunInput, target routing.Target) (routing.Route, string, string, error) {
	if target.IsClass() {
		dec, err := s.Resolve(ctx, RouteRequest{
			EntityType: in.EntityType,
			EntityKey:  in.EntityKey,
			Step:       in.Step,
			Action:     in.Action,
			Override:   target.Class,
		})
		if err != nil {
			return routing.Route{}, "", "", err
		}
		return dec.Chosen, dec.Class, string(routing.SourceFlag), nil
	}

	stepDec, err := s.Resolve(ctx, RouteRequest{
		EntityType: in.EntityType,
		EntityKey:  in.EntityKey,
		Step:       in.Step,
		Action:     in.Action,
	})
	if err != nil {
		return routing.Route{}, "", "", err
	}
	if routeMatchesDecision(target.Route, stepDec) {
		return target.Route, stepDec.Class, string(stepDec.Source), nil
	}
	return target.Route, "", string(routing.SourceFlag), nil
}

func routeMatchesDecision(r routing.Route, dec routing.Decision) bool {
	if dec.Chosen == r {
		return true
	}
	for _, fb := range dec.Fallbacks {
		if fb == r {
			return true
		}
	}
	return false
}

// FinishSession closes all open claim-recorded step_runs rows for sessionID
// (REQ-F-018). Satisfies ClaimService's StepRunSessionCloser hook.
func (s *RouteService) FinishSession(ctx context.Context, sessionID, outcome string) (int64, error) {
	if s.repo == nil {
		return 0, nil
	}
	return s.repo.FinishBySession(ctx, sessionID, outcome)
}
