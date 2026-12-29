package commands

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// AdminRouteEntry is one row in `shark admin routes --json` output (spec §2.4.3).
type AdminRouteEntry struct {
	Step          string   `json:"step"`
	Class         string   `json:"class"`
	Route         string   `json:"route"`
	RouteSource   string   `json:"route_source"`
	Candidates    []string `json:"candidates"`
	MissingCLI    []string `json:"missing_cli"`
	IndependentOf []string `json:"independent_of"`
	Error         string   `json:"error,omitempty"`
}

var (
	adminRoutesLoadConfig    = cli.GetConfig
	adminRoutesLoadWorkflows = defaultAdminRoutesLoadWorkflows
	adminRoutesDispatchers   = defaultDispatchers
	routeStepRunRepo         = cli.GetStepRunRepository
	adminRoutesCmd           = newAdminRoutesCommand()
)

func loadConfigForRouting(loadFn func() (*config.Config, error), parseRouting bool) (*config.Config, *routing.Config, error) {
	cfg, err := loadFn()
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	if !parseRouting {
		return cfg, nil, nil
	}
	routingCfg, err := cfg.Routing()
	if err != nil {
		return nil, nil, fmt.Errorf("parse routing config: %w", err)
	}
	return cfg, routingCfg, nil
}

func init() {
	adminCmd.AddCommand(adminRoutesCmd)
}

func newAdminRoutesCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "routes",
		Short: "Show resolved model routes for all workflow dispatch steps",
		Long: `Inspect resolved model/class routes across every loaded workflow dispatch step.

Reads .sharkconfig.json and loaded workflow YAMLs, resolves each step through
the shared RouteService, and reports any missing launcher CLIs or unknown
routing.steps keys. Read-only: spawns no models, opens no claims, and makes
no database writes.`,
		Args: cobra.NoArgs,
		RunE: runAdminRoutes,
	}
}

func defaultAdminRoutesLoadWorkflows() (*configworkflow.MultiLevelWorkflow, error) {
	configPath, err := cli.GetConfigPath()
	if err != nil {
		return nil, fmt.Errorf("failed to get config path: %w", err)
	}
	return config.LoadMultiLevelWorkflowOrDefault(configPath), nil
}

func runAdminRoutes(cmd *cobra.Command, _ []string) error {
	cfg, routingCfg, err := loadConfigForRouting(adminRoutesLoadConfig, true)
	if err != nil {
		return err
	}
	multiWF, err := adminRoutesLoadWorkflows()
	if err != nil {
		return fmt.Errorf("load workflows: %w", err)
	}

	routeSvc := services.NewRouteService(cfg, nil, dispatcherUsabilityFunc(adminRoutesDispatchers()))
	entries, hasErr := buildAdminRouteEntries(cmd.Context(), multiWF, routingCfg, routeSvc)

	if err := renderAdminRouteEntries(entries); err != nil {
		return err
	}
	if hasErr {
		return cli.NewSilentExitError(1, fmt.Errorf("routing configuration contains unknown or invalid steps"))
	}
	return nil
}

func buildAdminRouteEntries(
	ctx context.Context,
	multiWF *configworkflow.MultiLevelWorkflow,
	routingCfg *routing.Config,
	routeSvc *services.RouteService,
) ([]AdminRouteEntry, bool) {
	knownSteps := make(map[string]bool)
	entries := make([]AdminRouteEntry, 0)
	hasErr := false

	for _, level := range configworkflow.KnownLevels {
		wf := multiWF.GetWorkflowForLevel(level)
		if wf == nil {
			continue
		}
		recordKnownWorkflowSteps(knownSteps, level, wf)
		levelEntries, levelErr := resolveWorkflowLevelRoutes(ctx, level, wf, routeSvc)
		entries = append(entries, levelEntries...)
		hasErr = hasErr || levelErr
	}

	unknownEntries := collectUnknownRoutingStepEntries(routingCfg, knownSteps)
	if len(unknownEntries) > 0 {
		entries = append(entries, unknownEntries...)
		hasErr = true
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Step < entries[j].Step })
	return entries, hasErr
}

func recordKnownWorkflowSteps(known map[string]bool, level string, wf *configworkflow.WorkflowConfig) {
	for status := range wf.StatusMetadata {
		known[level+"."+status] = true
	}
	for status := range wf.StatusFlow {
		known[level+"."+status] = true
	}
}

func resolveWorkflowLevelRoutes(
	ctx context.Context,
	level string,
	wf *configworkflow.WorkflowConfig,
	routeSvc *services.RouteService,
) ([]AdminRouteEntry, bool) {
	entries := make([]AdminRouteEntry, 0)
	hasErr := false
	for status, meta := range wf.StatusMetadata {
		if !nextActionDispatches(meta.OrchestratorAction) {
			continue
		}
		entry := resolveSingleAdminRoute(ctx, level, status, meta.OrchestratorAction, routeSvc)
		if entry.Error != "" {
			hasErr = true
		}
		entries = append(entries, entry)
	}
	return entries, hasErr
}

func resolveSingleAdminRoute(
	ctx context.Context,
	level, status string,
	act *config.OrchestratorAction,
	routeSvc *services.RouteService,
) AdminRouteEntry {
	indep := copyNonNilStrings(act.IndependentOf)
	dec, err := routeSvc.Resolve(ctx, services.RouteRequest{
		EntityType: level,
		Step:       status,
		Action:     act,
	})
	if err != nil {
		return AdminRouteEntry{
			Step:          level + "." + status,
			Class:         act.Class,
			Candidates:    []string{},
			MissingCLI:    []string{},
			IndependentOf: indep,
			Error:         err.Error(),
		}
	}

	return AdminRouteEntry{
		Step:          level + "." + status,
		Class:         dec.Class,
		Route:         dec.Chosen.String(),
		RouteSource:   string(dec.Source),
		Candidates:    nonNilRouteStrings(dec.Candidates),
		MissingCLI:    missingCLIRouteStrings(dec.Skipped),
		IndependentOf: indep,
	}
}

func copyNonNilStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func collectUnknownRoutingStepEntries(routingCfg *routing.Config, knownSteps map[string]bool) []AdminRouteEntry {
	if routingCfg == nil || len(routingCfg.Steps) == 0 {
		return nil
	}
	keys := make([]string, 0, len(routingCfg.Steps))
	for stepKey := range routingCfg.Steps {
		if !knownSteps[stepKey] {
			keys = append(keys, stepKey)
		}
	}
	sort.Strings(keys)
	out := make([]AdminRouteEntry, 0, len(keys))
	for _, stepKey := range keys {
		out = append(out, AdminRouteEntry{
			Step:          stepKey,
			Candidates:    []string{},
			MissingCLI:    []string{},
			IndependentOf: []string{},
			Error:         fmt.Sprintf("unknown workflow step %q in routing.steps", stepKey),
		})
	}
	return out
}

func nonNilRouteStrings(routes []routing.Route) []string {
	out := make([]string, len(routes))
	for i, r := range routes {
		out[i] = r.String()
	}
	return out
}

func missingCLIRouteStrings(skipped []routing.SkippedRoute) []string {
	out := make([]string, 0, len(skipped))
	for _, s := range skipped {
		if s.Reason == routing.SkipReasonMissingCLI {
			out = append(out, s.Route.String())
		}
	}
	return out
}

func renderAdminRouteEntries(entries []AdminRouteEntry) error {
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(entries)
	}
	headers := []string{"STEP", "CLASS", "ROUTE", "SOURCE", "CANDIDATES", "MISSING CLI", "INDEPENDENT OF", "ERROR"}
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, []string{
			e.Step,
			e.Class,
			e.Route,
			e.RouteSource,
			strings.Join(e.Candidates, ", "),
			strings.Join(e.MissingCLI, ", "),
			strings.Join(e.IndependentOf, ", "),
			e.Error,
		})
	}
	cli.OutputTable(headers, rows)
	return nil
}
