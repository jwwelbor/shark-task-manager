package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/entitytype"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

// StepRunRepository is the consumer-side persistence interface RouteService
// uses to record, close, and query step_runs rows (TD-02, REQ-F-017, REQ-F-018, REQ-F-023).
type StepRunRepository interface {
	Insert(ctx context.Context, run *models.StepRun) (int64, error)
	Finish(ctx context.Context, id int64, result models.StepRunResult, failureClass string, outputTokens *int, reportedModel string) (bool, error)
	FinishBySession(ctx context.Context, entityType models.EntityType, entityKey, sessionID, outcome string) (int64, error)
	ListAuthorsForHierarchy(ctx context.Context, entityType models.EntityType, entityKey string, independentOf []string) ([]routing.Author, error)
}

// RouteUsabilityFunc reports whether a candidate route is locally runnable for
// the requested effort (nil means usable; non-nil is recorded as skipped).
type RouteUsabilityFunc func(route routing.Route, effort string) error

// RouteRequest carries the per-step inputs for RouteService.Resolve.
type RouteRequest struct {
	EntityType        string
	EntityKey         string
	Step              string
	Action            *config.OrchestratorAction
	Override          string
	AllowSameModel    string
	AllowSameModelSet bool
}

// HostRunInput carries the inputs for recording a host-dispatched worker run
// from `shark claim --route` (REQ-F-018, REQ-F-026).
type HostRunInput struct {
	EntityType        string
	EntityKey         string
	Step              string
	SessionID         string
	Route             string
	Action            *config.OrchestratorAction
	AllowSameModel    string
	AllowSameModelSet bool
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

// Resolve parses project routing config on demand (TD-03), fetches hierarchy
// authors in one query when the step declares independent_of (REQ-F-023), and
// resolves the route decision through the single pure resolver.
func (s *RouteService) Resolve(ctx context.Context, req RouteRequest) (routing.Decision, error) {
	if err := validateAllowSameModelInput(req.Override, req.AllowSameModel, req.AllowSameModelSet); err != nil {
		return routing.Decision{}, err
	}
	routingCfg, err := s.cfg.Routing()
	if err != nil {
		return routing.Decision{}, fmt.Errorf("parse routing config: %w", err)
	}
	in := buildRoutingInput(req, routingCfg, s.usable)
	canonicalKey := canonicalRouteEntityKey(req.EntityKey)
	if len(in.IndependentOf) > 0 && s.repo != nil && canonicalKey != "" {
		et := models.EntityType(entitytype.WorkflowLevelOrSelf(req.EntityType))
		authors, err := s.repo.ListAuthorsForHierarchy(ctx, et, canonicalKey, in.IndependentOf)
		if err != nil {
			return routing.Decision{}, fmt.Errorf("lookup step_runs authors for %s (%s): %w", canonicalKey, req.Step, err)
		}
		in.Authors = authors
	}
	return routing.Resolve(in)
}

func canonicalRouteEntityKey(entityKey string) string {
	trimmed := strings.ToUpper(strings.TrimSpace(entityKey))
	if trimmed == "" {
		return ""
	}
	parsed := keys.NewKeyService().Parse(trimmed)
	switch parsed.EntityType {
	case keys.EntityTypeTask, keys.EntityTypeFeature, keys.EntityTypeEpic:
		if parsed.Normalized != "" {
			return parsed.Normalized
		}
	case keys.EntityTypeChange:
		// Preserve literal legacy CC-<digits> keys; normalize aliases like C001/CC001.
		if !strings.HasPrefix(trimmed, "CC-") && parsed.Normalized != "" {
			return parsed.Normalized
		}
	}
	return trimmed
}

func validateAllowSameModelInput(override, reason string, reasonSet bool) error {
	if reason == "" && !reasonSet {
		return nil
	}
	if strings.TrimSpace(override) == "" {
		return fmt.Errorf("--allow-same-model requires --route")
	}
	return routing.ValidateOverrideReason(reason)
}

func buildRoutingInput(req RouteRequest, cfg *routing.Config, usable RouteUsabilityFunc) routing.Input {
	in := routing.Input{
		EntityType:        req.EntityType,
		Step:              req.Step,
		Config:            cfg,
		Override:          strings.TrimSpace(req.Override),
		AllowSameModel:    req.AllowSameModel,
		AllowSameModelSet: req.AllowSameModelSet,
		Usable:            usable,
	}
	if req.Action != nil {
		in.StepClass = req.Action.Class
		in.StepProvider = req.Action.Provider
		in.StepModel = req.Action.Model
		in.Effort = req.Action.Effort
		in.IndependentOf = req.Action.IndependentOf
	}
	return in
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
	run.EntityKey = canonicalRouteEntityKey(run.EntityKey)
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

type hostRouteDecision struct {
	chosen         routing.Route
	modelClass     string
	routeSource    string
	independence   models.StepRunIndependence
	overrideReason string
}

// PreflightHostRun validates host-claim routing flags and independence policy
// before acquiring a claim lease, sharing the exact validation and resolution
// path with StartHostRun without writing to step_runs (REQ-F-018, REQ-F-026).
func (s *RouteService) PreflightHostRun(ctx context.Context, in HostRunInput) error {
	_, err := s.prepareHostRun(ctx, in)
	return err
}

// StartHostRun records a host-dispatched worker run from `shark claim --route`
// (REQ-F-018, REQ-F-026). When the supplied route matches the step's resolved
// chosen or fallback route, it inherits that decision's class, source, and
// independence; otherwise it is resolved as an explicit flag override.
func (s *RouteService) StartHostRun(ctx context.Context, in HostRunInput) (int64, error) {
	if s.repo == nil {
		return 0, fmt.Errorf("start host step_run: repository is not configured")
	}
	hd, err := s.prepareHostRun(ctx, in)
	if err != nil {
		return 0, err
	}
	run := &models.StepRun{
		EntityType:     models.EntityType(entitytype.WorkflowLevelOrSelf(in.EntityType)),
		EntityKey:      canonicalRouteEntityKey(in.EntityKey),
		Step:           in.Step,
		Attempt:        1,
		Launcher:       hd.chosen.Launcher,
		RequestedModel: hd.chosen.Model,
		ModelClass:     hd.modelClass,
		RouteSource:    hd.routeSource,
		RecordedBy:     models.StepRunRecordedByClaim,
		SessionID:      in.SessionID,
		Result:         models.StepRunResultRunning,
		Independence:   hd.independence,
		OverrideReason: hd.overrideReason,
	}
	id, err := s.repo.Insert(ctx, run)
	if err != nil {
		return 0, fmt.Errorf("start host step_run for %s %s: %w", run.EntityKey, run.Step, err)
	}
	return id, nil
}

func (s *RouteService) prepareHostRun(ctx context.Context, in HostRunInput) (hostRouteDecision, error) {
	if err := validateAllowSameModelInput(in.Route, in.AllowSameModel, in.AllowSameModelSet); err != nil {
		return hostRouteDecision{}, err
	}
	target, err := routing.ParseTarget(strings.TrimSpace(in.Route))
	if err != nil {
		return hostRouteDecision{}, err
	}
	in.EntityKey = canonicalRouteEntityKey(in.EntityKey)
	return s.resolveHostRoute(ctx, in, target)
}

func (s *RouteService) resolveHostRoute(ctx context.Context, in HostRunInput, target routing.Target) (hostRouteDecision, error) {
	if target.IsClass() {
		return s.resolveHostOverride(ctx, in, target.Class)
	}
	stepDec, err := s.Resolve(ctx, RouteRequest{
		EntityType: in.EntityType,
		EntityKey:  in.EntityKey,
		Step:       in.Step,
		Action:     in.Action,
	})
	if err != nil {
		return hostRouteDecision{}, err
	}
	allowExplicit := in.AllowSameModel != "" || in.AllowSameModelSet
	if stepDec.Block == nil && !allowExplicit && routeMatchesDecision(target.Route, stepDec) {
		return hostRouteDecision{
			chosen:       target.Route,
			modelClass:   stepDec.Class,
			routeSource:  string(stepDec.Source),
			independence: hostIndependenceOrDefault(stepDec.Independence),
		}, nil
	}
	return s.resolveHostOverride(ctx, in, target.Route.String())
}

func (s *RouteService) resolveHostOverride(ctx context.Context, in HostRunInput, override string) (hostRouteDecision, error) {
	dec, err := s.Resolve(ctx, RouteRequest{
		EntityType:        in.EntityType,
		EntityKey:         in.EntityKey,
		Step:              in.Step,
		Action:            in.Action,
		Override:          override,
		AllowSameModel:    in.AllowSameModel,
		AllowSameModelSet: in.AllowSameModelSet,
	})
	if err != nil {
		return hostRouteDecision{}, err
	}
	if dec.Block != nil {
		return hostRouteDecision{}, fmt.Errorf("%s: %s", dec.Block.Reason, dec.Block.Detail)
	}
	return hostRouteDecision{
		chosen:         dec.Chosen,
		modelClass:     dec.Class,
		routeSource:    string(routing.SourceFlag),
		independence:   hostIndependenceOrDefault(dec.Independence),
		overrideReason: dec.OverrideReason,
	}, nil
}

func hostIndependenceOrDefault(ind string) models.StepRunIndependence {
	if ind == "" {
		return models.StepRunIndependenceNotRequired
	}
	return models.StepRunIndependence(ind)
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

// FinishSession closes all open claim-recorded step_runs rows for the given
// entity and sessionID (REQ-F-018). Satisfies ClaimService's StepRunSessionCloser hook.
func (s *RouteService) FinishSession(ctx context.Context, entityType, entityKey, sessionID, outcome string) (int64, error) {
	if s.repo == nil {
		return 0, nil
	}
	et := models.EntityType(entitytype.WorkflowLevelOrSelf(entityType))
	key := canonicalRouteEntityKey(entityKey)
	return s.repo.FinishBySession(ctx, et, key, sessionID, outcome)
}
