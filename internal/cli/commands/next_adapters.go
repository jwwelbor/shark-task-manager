package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// nextAdapters bundles the three per-entity-type adapters resolveNext needs
// (transitioner, placeholder generator, narrowed action service). Constructing
// these is cheap individually — the underlying DB / workflow / root action
// service are singletons — but in a cascade chain (epic → feature → task)
// resolveNext is called several times and was rebuilding the same adapters on
// each hop. We cache per-invocation so each entity type gets built at most
// once per top-level `shark next` call (TD-020).
type nextAdapters struct {
	transitioner runner.EntityTransitioner
	generator    runner.PlaceholderGenerator
	actionSvc    action.ActionService
}

// questionBlockChecker is the narrow read-only I-03 seam used at keyed-next
// dispatch boundaries. The service owns qualification; commands only decide
// whether a qualifying compact handoff means dispatch must pause.
type questionBlockChecker interface {
	Check(ctx context.Context, candidateType models.EntityType, candidateKey string) (*services.QuestionBlock, error)
}

// nextAdapterCache is the per-invocation cache hoisted into runNext and passed
// through resolveNext recursion. Lookup is keyed by entity type; entries are
// populated lazily on first use and reused for the remainder of the call.
// Reset between top-level `shark next` calls (no cross-invocation caching).
type nextAdapterCache struct {
	entries          map[string]*nextAdapters
	planOverlay      *planOverlay
	previewValidator previewTransitionValidator
	actionSvcRoot    action.ActionService
	surfaceForks     bool
	questionBlocker  questionBlockChecker
	reworkStop       reworkStopChecker
	bugWorkflow      *configworkflow.WorkflowConfig
	bugWorkingDir    string

	// harnessResolver resolves harness identity per spec.md REQ-F-002's
	// flag > claim > env > zero precedence (T-E34-F01-003/004). nil is a
	// valid, supported state — resolveEntity treats it as "no resolution
	// available" and merges the zero identity's three empty keys, never an
	// absent key (D-F01-07).
	harnessResolver *services.HarnessResolver

	// harnessOverride carries the explicit --harness/--harness-version/
	// --harness-model flag values read once in runNext (spec.md §3.3); it is
	// the top precedence tier for every entity resolveEntity visits during
	// this invocation, including cascade recursion.
	harnessOverride services.HarnessIdentity

	// benchmarkCatalogEffort carries --benchmark-catalog-effort for this
	// invocation only, preserving exact catalog effort casing on Codex/OpenAI
	// worker dispatches while leaving native callers normalized.
	benchmarkCatalogEffort bool

	// routeService resolves model/class routes before template rendering (REQ-F-011).
	routeService *services.RouteService

	// routeOverride carries the optional --route flag for this invocation.
	routeOverride string

	// allowSameModel carries the optional --allow-same-model "<reason>" flag
	// (REQ-F-026). Preserved byte-exact (never trimmed).
	allowSameModel    string
	allowSameModelSet bool
}

// newNextAdapterCache constructs an empty cache with the root action service
// resolved once. The root is shared across all entity types — only the
// ForEntity-narrowed view differs per type.
func newNextAdapterCache(ctx context.Context) (*nextAdapterCache, error) {
	root, err := cli.GetActionService(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize action service: %w", err)
	}
	routeSvc, err := buildNextRouteService(ctx)
	if err != nil {
		return nil, err
	}
	return &nextAdapterCache{
		entries:          make(map[string]*nextAdapters),
		previewValidator: validatePlanTransition,
		actionSvcRoot:    root,
		questionBlocker:  cli.GetQuestionBlocker(),
		reworkStop:       reworkStops,
		bugWorkflow:      cli.GetWorkflowService().ForLevel("bug").GetWorkflow(),
		harnessResolver:  cli.GetHarnessResolver(),
		routeService:     routeSvc,
	}, nil
}

func buildNextRouteService(ctx context.Context) (*services.RouteService, error) {
	cfg, _, err := loadConfigForRouting(cli.GetConfig, true)
	if err != nil {
		return nil, err
	}
	stepRunRepo, err := routeStepRunRepo(ctx)
	if err != nil {
		return nil, fmt.Errorf("initialize step_runs repository: %w", err)
	}
	return services.NewRouteService(cfg, stepRunRepo, dispatcherUsabilityFunc(defaultDispatchers())), nil
}

func configureNextDispatch(ctx context.Context, cmd *cobra.Command, span trace.Span, workdir string) (*nextAdapterCache, error) {
	adapters, err := nextNewAdapterCache(ctx)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	adapters.surfaceForks = !resolveSequentialDispatch(cmd)
	adapters.bugWorkingDir = workdir

	benchmarkCatalogEffort, err := cmd.Flags().GetBool("benchmark-catalog-effort")
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	adapters.benchmarkCatalogEffort = benchmarkCatalogEffort

	harnessOverride, err := harnessOverrideFromFlags(cmd)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	adapters.harnessOverride = harnessOverride

	routeOverride, err := cmd.Flags().GetString("route")
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	adapters.routeOverride = strings.TrimSpace(routeOverride)
	if err := configureNextAllowSameModel(cmd, adapters); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	return adapters, nil
}

func configureNextAllowSameModel(cmd *cobra.Command, adapters *nextAdapterCache) error {
	if cmd.Flags().Lookup("allow-same-model") == nil || !cmd.Flags().Changed("allow-same-model") {
		return nil
	}
	reason, err := cmd.Flags().GetString("allow-same-model")
	if err != nil {
		return fmt.Errorf("read --allow-same-model flag: %w", err)
	}
	if adapters.routeOverride == "" {
		return fmt.Errorf("--allow-same-model requires --route")
	}
	if err := routing.ValidateOverrideReason(reason); err != nil {
		return err
	}
	adapters.allowSameModel = reason
	adapters.allowSameModelSet = true
	return nil
}

// get returns the cached adapter triple for entityType, constructing it on
// first lookup. Errors propagate from buildTransitioner (the only fallible
// builder); ForEntity and buildPlaceholderGenerator never error.
func (c *nextAdapterCache) get(ctx context.Context, entityType string) (*nextAdapters, error) {
	if a, ok := c.entries[entityType]; ok {
		return c.withOverlay(entityType, a), nil
	}
	transitioner, err := nextBuildTransitioner(ctx, entityType)
	if err != nil {
		return nil, fmt.Errorf("failed to build transitioner for %s: %w", entityType, err)
	}
	a := &nextAdapters{
		transitioner: transitioner,
		generator:    nextBuildPlaceholderGenerator(ctx, entityType),
		actionSvc:    narrowActionServiceForEntity(c.actionSvcRoot, entityType),
	}
	c.entries[entityType] = a
	return c.withOverlay(entityType, a), nil
}

func (c *nextAdapterCache) withOverlay(entityType string, a *nextAdapters) *nextAdapters {
	if c.planOverlay == nil {
		return a
	}
	return c.planOverlay.adapters(entityType, a)
}

// nextBuildTransitioner and nextBuildPlaceholderGenerator are indirection
// hooks for testing — production code points them at the run.go builders.
// Tests can swap in counting wrappers to assert the cache eliminates
// redundant construction. Not for general use; this package owns both ends.
var (
	nextBuildTransitioner         = buildTransitioner
	nextBuildPlaceholderGenerator = buildPlaceholderGenerator
	nextNewAdapterCache           = newNextAdapterCache
	// nextGetSequentialDispatch is an indirection hook for testing —
	// production code points it at the real cli.GetConfig() accessor.
	// Returns true when sequential_dispatch is configured, collapsing a
	// surviving keyed-next fork to its first eligible candidate.
	nextGetSequentialDispatch = func() bool {
		cfg, err := cli.GetConfig()
		if err != nil {
			return false
		}
		return cfg.GetSequentialDispatch()
	}
)
