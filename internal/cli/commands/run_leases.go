package commands

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	configaction "github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type activeRunLease struct {
	svc             runClaimServicer
	entityType      string
	entityKey       string
	sessionID       string
	ctx             context.Context
	stopHeartbeat   context.CancelFunc
	heartbeatDoneCh <-chan struct{}
}

var runHeartbeatMinimumInterval = time.Second

// resolveHarnessForClaim computes the harness identity to persist onto the
// lease this run acquires: the explicit --harness/--harness-version/
// --harness-model override wins per field (matching the flag tier of
// REQ-F-002's precedence), else the SHARK_HARNESS/_VERSION/_MODEL env vars —
// there is no pre-existing claim to consult yet, since this call is what
// creates the claim. Values are normalized (type trimmed+lowercased;
// version/model trimmed only) per REQ-F-001, mirroring `shark claim`'s own
// --harness normalization in claim.go's runClaim, before being handed to
// ClaimInput.
//
// Without this, a claim `shark run` itself creates never carries harness
// identity, so HarnessResolver.Resolve's claim tier is unreachable for any
// entity actually driven through `shark run` (as opposed to a claim seeded
// directly by a test's mocked ClaimReader) — the T-E34-F01-005 rework's
// defect. Seeding from override-else-env (not override-only) matters: it is
// what lets the claim tier decide a render on its own, distinct from the
// flag tier, when this run's own claim outlives the env value that seeded it
// (see TestRunClaimTierReachableThroughRealAcquisition).
func resolveHarnessForClaim(override services.HarnessIdentity) services.HarnessIdentity {
	pick := func(overrideValue, envKey string) string {
		if overrideValue != "" {
			return overrideValue
		}
		return os.Getenv(envKey)
	}
	return services.HarnessIdentity{
		Type:    pick(override.Type, "SHARK_HARNESS"),
		Version: pick(override.Version, "SHARK_HARNESS_VERSION"),
		Model:   pick(override.Model, "SHARK_HARNESS_MODEL"),
	}.Normalized()
}

func acquireRunLease(ctx context.Context, entityType, entityKey, claimedBy string, dryRun bool, harnessOverride services.HarnessIdentity) (*activeRunLease, error) {
	if dryRun {
		return nil, nil
	}

	svc := getRunClaimService()
	harness := resolveHarnessForClaim(harnessOverride)
	claim, err := svc.Claim(ctx, services.ClaimInput{
		EntityType:     entityType,
		EntityKey:      entityKey,
		ClaimedBy:      claimedBy,
		Harness:        harness.Type,
		HarnessVersion: harness.Version,
		HarnessModel:   harness.Model,
	})
	if err != nil {
		return nil, err
	}

	claimedKey := entityKey
	if claim != nil && strings.TrimSpace(claim.EntityKey) != "" {
		claimedKey = claim.EntityKey
	}
	hbCtx, stopHeartbeat := context.WithCancel(ctx)
	doneCh := startRunHeartbeat(hbCtx, svc, entityType, claimedKey, claim.SessionID, stopHeartbeat)
	return &activeRunLease{
		svc:             svc,
		entityType:      entityType,
		entityKey:       claimedKey,
		sessionID:       claim.SessionID,
		ctx:             hbCtx,
		stopHeartbeat:   stopHeartbeat,
		heartbeatDoneCh: doneCh,
	}, nil
}

// acquireRunLeaseForRunnableAction owns the action-ordering boundary shared by
// top-level and cascade runs. It intentionally reads the unpopulated action:
// deciding whether a lease is needed must not render Question responder
// placeholders (or derive a responder) for a non-dispatch checkpoint.
func acquireRunLeaseForRunnableAction(ctx context.Context, transitioner runner.EntityTransitioner, actionSvc config.ActionService, blocker questionBlockChecker, entityType, entityKey string, dryRun bool, harnessOverride services.HarnessIdentity, dispatcherMaps ...map[string]runner.AgentDispatcher) (*activeRunLease, *services.QuestionBlock, string, error) {
	return acquireRunLeaseForRunnableActionWithRouter(ctx, transitioner, actionSvc, blocker, entityType, entityKey, dryRun, harnessOverride, nil, "", dispatcherMaps...)
}

type runRouteOptions struct {
	override          string
	allowSameModel    string
	allowSameModelSet bool
}

type routeBlockError struct {
	block *routing.RouteBlock
}

func (e *routeBlockError) Error() string {
	return formatRouteBlockMessage(e.block)
}

func formatRouteBlockMessage(block *routing.RouteBlock) string {
	if block == nil {
		return ""
	}
	if block.Detail == "" {
		return block.Reason
	}
	return fmt.Sprintf("%s: %s", block.Reason, block.Detail)
}

func acquireRunLeaseForRunnableActionWithRouter(ctx context.Context, transitioner runner.EntityTransitioner, actionSvc config.ActionService, blocker questionBlockChecker, entityType, entityKey string, dryRun bool, harnessOverride services.HarnessIdentity, router *services.RouteService, routeOverride string, dispatcherMaps ...map[string]runner.AgentDispatcher) (*activeRunLease, *services.QuestionBlock, string, error) {
	return acquireRunLeaseForRunnableActionWithRouteOptions(ctx, transitioner, actionSvc, blocker, entityType, entityKey, dryRun, harnessOverride, router, runRouteOptions{override: routeOverride}, dispatcherMaps...)
}

func acquireRunLeaseForRunnableActionWithRouteOptions(ctx context.Context, transitioner runner.EntityTransitioner, actionSvc config.ActionService, blocker questionBlockChecker, entityType, entityKey string, dryRun bool, harnessOverride services.HarnessIdentity, router *services.RouteService, routeOpts runRouteOptions, dispatcherMaps ...map[string]runner.AgentDispatcher) (*activeRunLease, *services.QuestionBlock, string, error) {
	nextInfo, err := transitioner.GetNextStatus(ctx, entityKey)
	if err != nil {
		return nil, nil, "", fmt.Errorf("get status for %s before run claim: %w", entityKey, err)
	}
	if nextInfo.IsTerminal {
		return nil, nil, nextInfo.CurrentStatus, nil
	}
	if blocker != nil {
		block, err := blocker.Check(ctx, models.EntityType(entityType), entityKey)
		if err != nil {
			return nil, nil, nextInfo.CurrentStatus, fmt.Errorf("check Question block for %s before run claim: %w", entityKey, err)
		}
		if block != nil {
			return nil, block, nextInfo.CurrentStatus, nil
		}
	}

	workflowAction, err := actionSvc.GetStatusAction(ctx, nextInfo.CurrentStatus)
	if err != nil {
		return nil, nil, nextInfo.CurrentStatus, fmt.Errorf("get action for %s before run claim: %w", entityKey, err)
	}
	if !workflowActionDispatches(workflowAction) {
		return nil, nil, nextInfo.CurrentStatus, nil
	}
	routeKey := canonicalNextInfoKey(entityKey, nextInfo)
	if err := preflightActionRouteBeforeClaim(ctx, workflowAction, router, routeOpts, dispatcherMaps, entityType, routeKey, nextInfo.CurrentStatus, dryRun); err != nil {
		return nil, nil, nextInfo.CurrentStatus, err
	}

	claimedBy, err := runClaimedBy(ctx, entityType, entityKey)
	if err != nil {
		return nil, nil, nextInfo.CurrentStatus, err
	}
	lease, err := acquireRunLease(ctx, entityType, entityKey, claimedBy, dryRun, harnessOverride)
	return lease, nil, nextInfo.CurrentStatus, err
}

func dispatcherUsabilityFunc(dispatchers map[string]runner.AgentDispatcher) services.RouteUsabilityFunc {
	return func(route routing.Route, effort string) error {
		d := lookupDispatcherForLauncher(dispatchers, route.Launcher)
		if d == nil {
			return fmt.Errorf("no dispatcher configured for launcher %s", routeDiagnosticValue(route.Launcher))
		}
		preflighter, ok := d.(runner.DispatchPreflighter)
		if !ok {
			return fmt.Errorf("dispatcher %s does not support local preflight", routeDiagnosticValue(d.Name()))
		}
		if err := preflighter.Preflight(runner.DispatchInput{Model: route.Model, Effort: effort}); err != nil {
			return fmt.Errorf("%s", routeDiagnosticText(err.Error()))
		}
		return nil
	}
}

func lookupDispatcherForLauncher(dispatchers map[string]runner.AgentDispatcher, launcher string) runner.AgentDispatcher {
	if dispatchers == nil {
		return nil
	}
	if d := dispatchers[launcher]; d != nil {
		return d
	}
	return dispatchers[routing.ProviderForLauncher(launcher)]
}

func workflowActionDispatches(action *config.OrchestratorAction) bool {
	return action != nil && !runActionDoesNotDispatch(action.Action)
}

func preflightActionRouteBeforeClaim(ctx context.Context, action *config.OrchestratorAction, router *services.RouteService, routeOpts runRouteOptions, dispatcherMaps []map[string]runner.AgentDispatcher, entityType, entityKey, status string, dryRun bool) error {
	if router != nil {
		return preflightActionWithRouter(ctx, action, router, routeOpts, entityType, entityKey, status, dryRun)
	}
	if len(dispatcherMaps) == 0 {
		return nil
	}
	if err := preflightRunnableActionRoute(action, dispatcherMaps[0]); err != nil {
		return fmt.Errorf("preflight provider route for %s %s before claim: %w", entityType, entityKey, err)
	}
	return nil
}

func preflightActionWithRouter(ctx context.Context, action *config.OrchestratorAction, router *services.RouteService, routeOpts runRouteOptions, entityType, entityKey, status string, dryRun bool) error {
	dec, err := router.Resolve(ctx, services.RouteRequest{
		EntityType:        entityType,
		EntityKey:         entityKey,
		Step:              status,
		Action:            action,
		Override:          routeOpts.override,
		AllowSameModel:    routeOpts.allowSameModel,
		AllowSameModelSet: routeOpts.allowSameModelSet,
	})
	if err != nil {
		return fmt.Errorf("preflight route for %s %s before claim: %s", entityType, entityKey, formatPreClaimResolveError(action, err))
	}
	if dec.Block != nil {
		return &routeBlockError{block: dec.Block}
	}
	if !dryRun && dec.AllUnavailable {
		return fmt.Errorf("preflight route for %s %s before claim: %s", entityType, entityKey, formatUnavailablePreClaimRoutes(action, dec))
	}
	return nil
}

func formatPreClaimResolveError(action *config.OrchestratorAction, err error) string {
	redacted := routeDiagnosticText(err.Error())
	if action == nil {
		return redacted
	}
	if strings.Contains(redacted, "unknown provider") {
		return fmt.Sprintf("requested_provider=%s requested_model=%s requested_effort=%s effective_dispatcher=unresolved: no dispatcher configured (%s)",
			routeDiagnosticValue(action.Provider), routeDiagnosticValue(action.Model), routeDiagnosticEffort(action.Effort), redacted)
	}
	if strings.Contains(redacted, "invalid route") {
		return fmt.Sprintf("requested_provider=%s requested_model=%s requested_effort=%s effective_dispatcher=%s: invalid selector (%s)",
			routeDiagnosticValue(action.Provider), routeDiagnosticValue(action.Model), routeDiagnosticEffort(action.Effort), routeDiagnosticValue(action.Provider), redacted)
	}
	return redacted
}

func formatUnavailablePreClaimRoutes(action *config.OrchestratorAction, dec routing.Decision) string {
	parts := make([]string, 0, len(dec.Skipped))
	for _, s := range dec.Skipped {
		detail := routeDiagnosticText(s.Detail)
		if detail != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", s.Route.String(), detail))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s)", s.Route.String(), s.Reason))
		}
	}
	summary := fmt.Sprintf("no usable route available (first candidate %s)", dec.Chosen.String())
	if len(parts) > 0 {
		summary = fmt.Sprintf("no usable route available: %s", strings.Join(parts, "; "))
	}
	if action == nil {
		return summary
	}
	return fmt.Sprintf("requested_provider=%s requested_model=%s requested_effort=%s effective_dispatcher=%s: %s",
		routeDiagnosticValue(action.Provider), routeDiagnosticValue(action.Model), routeDiagnosticEffort(action.Effort), routeDiagnosticValue(dec.Chosen.Launcher), summary)
}

// acquireCascadeChildLease forwards the child run options used by the real
// cascade closure into the shared runnable-action lease preflight. Keeping the
// forwarding at this boundary makes the child harness identity testable without
// introducing a duplicate, test-only cascade implementation.
func acquireCascadeChildLease(ctx context.Context, transitioner runner.EntityTransitioner, actionSvc config.ActionService, blocker questionBlockChecker, entityType, entityKey string, opts runner.RunOptions, dispatcherMaps ...map[string]runner.AgentDispatcher) (*activeRunLease, *services.QuestionBlock, string, error) {
	return acquireRunLeaseForRunnableAction(ctx, transitioner, actionSvc, blocker, entityType, entityKey, opts.DryRun, opts.HarnessOverride, dispatcherMaps...)
}

func acquireCascadeChildLeaseWithRouter(ctx context.Context, transitioner runner.EntityTransitioner, actionSvc config.ActionService, blocker questionBlockChecker, entityType, entityKey string, opts runner.RunOptions, router *services.RouteService, dispatcherMaps ...map[string]runner.AgentDispatcher) (*activeRunLease, *services.QuestionBlock, string, error) {
	return acquireRunLeaseForRunnableActionWithRouteOptions(ctx, transitioner, actionSvc, blocker, entityType, entityKey, opts.DryRun, opts.HarnessOverride, router, runRouteOptions{
		override:          opts.RouteOverride,
		allowSameModel:    opts.AllowSameModel,
		allowSameModelSet: opts.AllowSameModelSet,
	}, dispatcherMaps...)
}

func preflightRunnableActionRoute(action *config.OrchestratorAction, dispatchers map[string]runner.AgentDispatcher) error {
	dispatcher, ok := dispatchers[action.Provider]
	if !ok || dispatcher == nil {
		return fmt.Errorf("requested_provider=%s requested_model=%s effective_dispatcher=unresolved: no dispatcher configured", routeDiagnosticValue(action.Provider), routeDiagnosticValue(action.Model))
	}
	preflighter, ok := dispatcher.(runner.DispatchPreflighter)
	if !ok {
		return fmt.Errorf("requested_provider=%s requested_model=%s effective_dispatcher=%s: dispatcher does not support local preflight", routeDiagnosticValue(action.Provider), routeDiagnosticValue(action.Model), routeDiagnosticValue(dispatcher.Name()))
	}
	if err := preflighter.Preflight(runner.DispatchInput{Model: action.Model, Effort: action.Effort}); err != nil {
		return fmt.Errorf("requested_provider=%s requested_model=%s requested_effort=%s effective_dispatcher=%s effective_model=%s: %s", routeDiagnosticValue(action.Provider), routeDiagnosticValue(action.Model), routeDiagnosticEffort(action.Effort), routeDiagnosticValue(dispatcher.Name()), routeDiagnosticValue(action.Model), routeDiagnosticText(err.Error()))
	}
	return nil
}

var routeCredentialTextPatterns = []*regexp.Regexp{
	// Authorization values may span folded or malformed lines; discard the
	// untrusted error remainder while preserving route fields formatted outside it.
	regexp.MustCompile(`(?is)\bauthorization\b\s*[:=].*`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password)\b\s*[:=]\s*[^\s,;]+`),
	regexp.MustCompile(`(?i)\bbearer\s+[^\s,;]+`),
	regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9_]{8,}|xox[baprs]-[A-Za-z0-9-]{8,}|AKIA[0-9A-Z]{16})\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`),
}

func routeDiagnosticText(value string) string {
	for _, pattern := range routeCredentialTextPatterns {
		value = pattern.ReplaceAllStringFunc(value, func(secret string) string {
			if keyValue := strings.IndexAny(secret, "=:"); keyValue >= 0 {
				return strings.TrimSpace(secret[:keyValue]) + "=<redacted>"
			}
			if strings.HasPrefix(strings.ToLower(secret), "bearer") {
				return "Bearer <redacted>"
			}
			return "<redacted>"
		})
	}
	return value
}

func routeDiagnosticValue(value string) string {
	value = routeDiagnosticText(strings.TrimSpace(value))
	if len(value) > 128 {
		value = value[:128]
		for !utf8.ValidString(value) && len(value) > 0 {
			value = value[:len(value)-1]
		}
		value += "..."
	}
	return strconv.Quote(value)
}

func routeDiagnosticEffort(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" || slices.Contains(configaction.ValidEffortLevels, normalized) {
		return strconv.Quote(normalized)
	}
	return strconv.Quote("<redacted>")
}

func runActionDoesNotDispatch(action string) bool {
	switch action {
	case config.ActionPause, config.ActionWaitForTriage, config.ActionCheckOrResume, config.ActionArchive:
		return true
	default:
		return false
	}
}

// runClaimedBy binds a Question lease to the derived current responder before
// dispatch. Other entity types retain ClaimService's normal actor identity.
// This is parent-loop work: a worker never selects an identity or writes a
// response directly.
func runClaimedBy(ctx context.Context, entityType, entityKey string) (string, error) {
	if entityType != "question" {
		return "", nil
	}
	question, err := getQuestionService().GetQuestion(ctx, entityKey)
	if err != nil {
		return "", fmt.Errorf("load Question %s before run claim: %w", entityKey, err)
	}
	state, err := models.DecodeQuestionState(question.ContextData)
	if err != nil {
		return "", fmt.Errorf("decode Question %s before run claim: %w", entityKey, err)
	}
	if state == nil || state.CurrentResponder() == "" {
		return "", fmt.Errorf("Question %s has no current responder to claim", entityKey)
	}
	return state.CurrentResponder(), nil
}

func buildQuestionResponsePersister(entityType string) runner.QuestionResponsePersister {
	if entityType != "question" {
		return nil
	}
	return runner.QuestionResponsePersisterFunc(func(ctx context.Context, handoff runner.QuestionResponseHandoff) error {
		_, err := getQuestionService().RecordResponse(ctx, services.RecordQuestionResponseInput{
			Key:             handoff.Key,
			SessionID:       handoff.SessionID,
			Responder:       handoff.Responder,
			Summary:         handoff.Summary,
			EvidencePointer: handoff.EvidencePointer,
		})
		return err
	})
}

func (l *activeRunLease) Release(outcome string) error {
	if l == nil {
		return nil
	}
	if l.stopHeartbeat != nil {
		l.stopHeartbeat()
	}
	if l.heartbeatDoneCh != nil {
		<-l.heartbeatDoneCh
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := l.svc.Release(ctx, l.entityType, l.entityKey, l.sessionID, outcome, false)
	return err
}

func startRunHeartbeat(ctx context.Context, svc runClaimServicer, entityType, entityKey, sessionID string, cancel context.CancelFunc) <-chan struct{} {
	done := make(chan struct{})
	interval := svc.TTL() / 3
	if interval < runHeartbeatMinimumInterval {
		interval = runHeartbeatMinimumInterval
	}

	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := svc.Heartbeat(ctx, entityType, entityKey, sessionID, nil, "shark run active"); err != nil {
					fmt.Fprintf(os.Stderr, "error: lost run claim for %s: %v\n", entityKey, err)
					cancel()
					return
				}
			}
		}
	}()

	return done
}
