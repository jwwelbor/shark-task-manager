package commands

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// claimCmd leases an entity for an agent/session (E35-F03).
var claimCmd = &cobra.Command{
	Use:   "claim <key>",
	Short: "Claim an entity (acquire its in-flight lease)",
	Long: `Claim an entity so an agent can work it. Status is a pure phase; the claim
is the lease that prevents two agents from grabbing the same entity.

Expired leases (no heartbeat within the TTL) are reclaimed automatically before
the claim. Use --force to steal a live claim.

The printed session id must be passed to 'shark heartbeat' and 'shark unclaim'
to renew or release the lease safely.

Examples:
  shark claim E07-F01-001                       Claim a task
  shark claim E07-F01-001 --by=dev-agent        Claim as a named actor
  shark claim E07-F01-001 --session=$SID         Claim with an explicit session id
  shark claim E07-F01-001 --force                Steal an existing claim`,
	Args: cobra.ExactArgs(1),
	RunE: runClaim,
}

var unclaimCmd = &cobra.Command{
	Use:   "release <key>",
	Short: "Release an entity's claim (lease)",
	Long: `Release the lease on an entity. With --session the release is session-scoped
(a safe sync-release that will not steal a lease re-issued to another agent);
without --session it is an unconditional administrative release and requires
--force.

Examples:
  shark release E07-F01-001 --force              Administrative release
  shark release E07-F01-001 --session=$SID        Safe session-scoped release
  shark release E07-F01-001 --session=$SID --outcome=pass   Stamp the work session's outcome

Hidden aliases (functional, omitted from help): unclaim, release-claim.`,
	Args: cobra.ExactArgs(1),
	RunE: runUnclaim,
}

// newReleaseAlias builds a hidden alias command for `release`. Hidden commands
// stay fully functional but are omitted from help listings, so `unclaim` and
// `release-claim` keep working without cluttering the CLI help (E35-F03).
func newReleaseAlias(name string) *cobra.Command {
	c := &cobra.Command{
		Use:    name + " <key>",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE:   runUnclaim,
	}
	c.Flags().Bool("force", false, "Administrative release without a session id")
	c.Flags().String("session", "", "Session id for a safe session-scoped release")
	c.Flags().String("outcome", "", "Outcome stamped on the closed work session (default: released)")
	return c
}

var heartbeatCmd = &cobra.Command{
	Use:   "heartbeat <key>",
	Short: "Renew an entity's lease and report progress",
	Long: `Renew the lease on a claimed entity (and optionally record progress/note).
A heartbeat does triple duty: lease renewal, progress reporting, and telemetry.
Requires the session id returned by 'shark claim'.

Examples:
  shark heartbeat E07-F01-001 --session=$SID
  shark heartbeat E07-F01-001 --session=$SID --progress=0.5 --note="tests passing"`,
	Args: cobra.ExactArgs(1),
	RunE: runHeartbeat,
}

var claimsCmd = &cobra.Command{
	Use:   "claims",
	Short: "List active entity claims",
	Long:  "List all current entity claims (expired leases are swept first).",
	Args:  cobra.NoArgs,
	RunE:  runClaims,
}

// claimSvcOverride is non-nil only during tests. It lets tests exercise the
// real *services.ClaimService (validation, defaults, precedence) against a
// mocked ClaimRepository, per the E34-F01 test-plan's Caller-Path Contract:
// mocking ClaimService itself is forbidden.
var claimSvcOverride *services.ClaimService

type claimRouteDeps struct {
	routeService *services.RouteService
	stepLookup   func(ctx context.Context, entityType, key string) (string, *config.OrchestratorAction, error)
}

var claimRouteDepsOverride *claimRouteDeps

// getClaimService returns the service to use, preferring the test override.
func getClaimService() *services.ClaimService {
	if claimSvcOverride != nil {
		return claimSvcOverride
	}
	return cli.GetClaimService()
}

func init() {
	claimCmd.Flags().String("by", "", "Actor identity holding the claim (default: $SHARK_ACTOR or 'cli')")
	claimCmd.Flags().String("session", "", "Explicit session id (default: generated)")
	claimCmd.Flags().Bool("force", false, "Steal an existing (even live) claim")
	claimCmd.Flags().String("harness", "", "Harness type (e.g. claude, codex); trimmed and lowercased before persisting")
	claimCmd.Flags().String("harness-version", "", "Harness version string; trimmed only, not normalized")
	claimCmd.Flags().String("harness-model", "", "Harness model string; trimmed only, not normalized")
	claimCmd.Flags().String("route", "", "Worker route (<launcher>:<model> or model class) to record in step_runs")
	claimCmd.Flags().String("allow-same-model", "", "Allow a colliding --route on an independent_of review step with an audit reason (1..500 UTF-8 bytes; requires --route)")

	unclaimCmd.Flags().Bool("force", false, "Administrative release without a session id")
	unclaimCmd.Flags().String("session", "", "Session id for a safe session-scoped release")
	unclaimCmd.Flags().String("outcome", "", "Outcome stamped on the closed work session (default: released)")

	heartbeatCmd.Flags().String("session", "", "Session id that holds the claim (required)")
	heartbeatCmd.Flags().Float64("progress", 0, "Progress fraction 0.0-1.0 to record")
	heartbeatCmd.Flags().String("note", "", "Progress note to record")

	cli.RootCmd.AddCommand(claimCmd)
	cli.RootCmd.AddCommand(unclaimCmd)
	cli.RootCmd.AddCommand(heartbeatCmd)
	cli.RootCmd.AddCommand(claimsCmd)
	// Hidden aliases for `release` — functional, omitted from help.
	cli.RootCmd.AddCommand(newReleaseAlias("unclaim"))
	cli.RootCmd.AddCommand(newReleaseAlias("release-claim"))
}

func runClaim(cmd *cobra.Command, args []string) error {
	if claimSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	key := strings.ToUpper(strings.TrimSpace(args[0]))
	entityType := DetectEntityType(key)
	if entityType == "" {
		cli.Error(fmt.Sprintf("Could not detect entity type from key %q", key))
		return cli.NewSilentExitError(1, fmt.Errorf("unknown key format: %s", key))
	}

	input, routeFlags := claimInputFromFlags(cmd, entityType, key)
	preparedRoute, err := prepareClaimRoute(ctx, entityType, key, routeFlags)
	if err != nil {
		cli.Error(err.Error())
		return cli.NewSilentExitError(1, err)
	}

	svc := getClaimService()
	claimed, err := svc.Claim(ctx, input)
	if err != nil {
		cli.Error(err.Error())
		return cli.NewSilentExitError(1, err)
	}

	if err := recordClaimRoute(ctx, svc, preparedRoute, entityType, key, claimed.SessionID); err != nil {
		cli.Error(err.Error())
		return cli.NewSilentExitError(1, err)
	}

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(claimed)
	}
	cli.Success(fmt.Sprintf("Claimed %s %s (session %s, by %s)", entityType, claimed.EntityKey, claimed.SessionID, claimed.ClaimedBy))
	cli.Info(fmt.Sprintf("Heartbeat with: shark heartbeat %s --session=%s", key, claimed.SessionID))
	return nil
}

type claimRouteFlags struct {
	route             string
	allowSameModel    string
	allowSameModelSet bool
}

func claimInputFromFlags(cmd *cobra.Command, entityType, key string) (services.ClaimInput, claimRouteFlags) {
	by, _ := cmd.Flags().GetString("by")
	session, _ := cmd.Flags().GetString("session")
	force, _ := cmd.Flags().GetBool("force")
	rawHarnessType, _ := cmd.Flags().GetString("harness")
	rawHarnessVersion, _ := cmd.Flags().GetString("harness-version")
	rawHarnessModel, _ := cmd.Flags().GetString("harness-model")
	rawRoute, _ := cmd.Flags().GetString("route")
	allowSet := cmd.Flags().Lookup("allow-same-model") != nil && cmd.Flags().Changed("allow-same-model")
	var rawAllow string
	if allowSet {
		rawAllow, _ = cmd.Flags().GetString("allow-same-model")
	}
	harness := services.HarnessIdentity{Type: rawHarnessType, Version: rawHarnessVersion, Model: rawHarnessModel}.Normalized()
	return services.ClaimInput{
		EntityType:     entityType,
		EntityKey:      key,
		ClaimedBy:      by,
		SessionID:      session,
		Force:          force,
		Harness:        harness.Type,
		HarnessVersion: harness.Version,
		HarnessModel:   harness.Model,
	}, claimRouteFlags{route: strings.TrimSpace(rawRoute), allowSameModel: rawAllow, allowSameModelSet: allowSet}
}

type preparedClaimRoute struct {
	routeService      *services.RouteService
	routeTarget       string
	allowSameModel    string
	allowSameModelSet bool
	step              string
	action            *config.OrchestratorAction
}

func prepareClaimRoute(ctx context.Context, entityType, key string, rf claimRouteFlags) (*preparedClaimRoute, error) {
	if rf.allowSameModelSet || rf.allowSameModel != "" {
		if rf.route == "" {
			return nil, fmt.Errorf("--allow-same-model requires --route")
		}
		if err := routing.ValidateOverrideReason(rf.allowSameModel); err != nil {
			return nil, err
		}
	}
	if rf.route == "" {
		return nil, nil
	}
	target, err := routing.ParseTarget(rf.route)
	if err != nil {
		return nil, err
	}
	deps, err := resolveClaimRouteDeps(ctx)
	if err != nil {
		return nil, err
	}
	step, rawAction, err := deps.stepLookup(ctx, entityType, key)
	if err != nil {
		return nil, err
	}
	if err := preflightClaimRouteDecision(ctx, deps.routeService, entityType, key, step, rawAction, target, rf); err != nil {
		return nil, err
	}
	return &preparedClaimRoute{
		routeService:      deps.routeService,
		routeTarget:       rf.route,
		allowSameModel:    rf.allowSameModel,
		allowSameModelSet: rf.allowSameModelSet,
		step:              step,
		action:            rawAction,
	}, nil
}

func preflightClaimRouteDecision(
	ctx context.Context,
	routeSvc *services.RouteService,
	entityType, key, step string,
	rawAction *config.OrchestratorAction,
	target routing.Target,
	rf claimRouteFlags,
) error {
	if !target.IsClass() && !rf.allowSameModelSet {
		stepDec, err := routeSvc.Resolve(ctx, services.RouteRequest{
			EntityType: entityType, EntityKey: key, Step: step, Action: rawAction,
		})
		if err != nil {
			return err
		}
		if stepDec.Block == nil && routeMatchesClaimStepDecision(target.Route, stepDec) {
			return nil
		}
	}
	dec, err := routeSvc.Resolve(ctx, services.RouteRequest{
		EntityType: entityType, EntityKey: key, Step: step, Action: rawAction,
		Override: rf.route, AllowSameModel: rf.allowSameModel, AllowSameModelSet: rf.allowSameModelSet,
	})
	if err != nil {
		return err
	}
	if dec.Block != nil {
		return fmt.Errorf("%s: %s", dec.Block.Reason, dec.Block.Detail)
	}
	return nil
}

func routeMatchesClaimStepDecision(r routing.Route, dec routing.Decision) bool {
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

func resolveClaimRouteDeps(ctx context.Context) (*claimRouteDeps, error) {
	if claimRouteDepsOverride != nil {
		return claimRouteDepsOverride, nil
	}
	cfg, _ := cli.GetConfig()
	if cfg != nil {
		if _, err := cfg.Routing(); err != nil {
			return nil, fmt.Errorf("parse routing config: %w", err)
		}
	}
	stepRunRepo, err := cli.GetStepRunRepository(ctx)
	if err != nil {
		return nil, err
	}
	return &claimRouteDeps{
		routeService: services.NewRouteService(cfg, stepRunRepo, nil),
		stepLookup:   defaultClaimStepLookup,
	}, nil
}

func defaultClaimStepLookup(ctx context.Context, entityType, key string) (string, *config.OrchestratorAction, error) {
	transitioner, err := buildTransitioner(ctx, entityType)
	if err != nil {
		return "", nil, fmt.Errorf("resolve status for %s %s: %w", entityType, key, err)
	}
	nextInfo, err := transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return "", nil, fmt.Errorf("get current status for %s %s: %w", entityType, key, err)
	}
	actionSvcRoot, err := cli.GetActionService(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("initialize action service for %s %s: %w", entityType, key, err)
	}
	rawAction, err := narrowActionServiceForEntity(actionSvcRoot, entityType).GetStatusAction(ctx, nextInfo.CurrentStatus)
	if err != nil {
		return nextInfo.CurrentStatus, nil, nil
	}
	return nextInfo.CurrentStatus, rawAction, nil
}

func recordClaimRoute(ctx context.Context, svc *services.ClaimService, prep *preparedClaimRoute, entityType, key, sessionID string) error {
	if prep == nil {
		return nil
	}
	_, err := prep.routeService.StartHostRun(ctx, services.HostRunInput{
		EntityType:        entityType,
		EntityKey:         key,
		Step:              prep.step,
		SessionID:         sessionID,
		Route:             prep.routeTarget,
		Action:            prep.action,
		AllowSameModel:    prep.allowSameModel,
		AllowSameModelSet: prep.allowSameModelSet,
	})
	if err != nil {
		// Best-effort release so a step_runs write error does not leak an acquired claim.
		_, _ = svc.Release(ctx, entityType, key, sessionID, "failed", false)
		return err
	}
	return nil
}

func runUnclaim(cmd *cobra.Command, args []string) error {
	if claimSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	key := strings.ToUpper(strings.TrimSpace(args[0]))
	entityType := DetectEntityType(key)
	if entityType == "" {
		return fmt.Errorf("unknown key format: %s", key)
	}
	session, _ := cmd.Flags().GetString("session")
	outcome, _ := cmd.Flags().GetString("outcome")
	force, _ := cmd.Flags().GetBool("force")

	svc := getClaimService()
	released, err := svc.Release(ctx, entityType, key, session, outcome, force)
	if err != nil {
		cli.Error(err.Error())
		return cli.NewSilentExitError(1, err)
	}

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]interface{}{
			"entity_type": entityType,
			"entity_key":  key,
			"released":    released,
		})
	}
	if !released {
		cli.Warning(fmt.Sprintf("No matching claim to release on %s %s", entityType, key))
		return nil
	}
	cli.Success(fmt.Sprintf("Released claim on %s %s", entityType, key))
	return nil
}

func runHeartbeat(cmd *cobra.Command, args []string) error {
	if claimSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	key := strings.ToUpper(strings.TrimSpace(args[0]))
	entityType := DetectEntityType(key)
	if entityType == "" {
		return fmt.Errorf("unknown key format: %s", key)
	}
	session, _ := cmd.Flags().GetString("session")
	if strings.TrimSpace(session) == "" {
		cli.Error("--session is required for heartbeat")
		return cli.NewSilentExitError(1, fmt.Errorf("missing --session"))
	}
	note, _ := cmd.Flags().GetString("note")
	var progress *float64
	if cmd.Flags().Changed("progress") {
		p, _ := cmd.Flags().GetFloat64("progress")
		if p < 0.0 || p > 1.0 {
			cli.Error("--progress must be between 0.0 and 1.0")
			return cli.NewSilentExitError(1, fmt.Errorf("progress out of range: %v", p))
		}
		progress = &p
	}

	svc := getClaimService()
	if err := svc.Heartbeat(ctx, entityType, key, session, progress, note); err != nil {
		cli.Error(err.Error())
		return cli.NewSilentExitError(1, err)
	}
	cli.Success(fmt.Sprintf("Renewed lease on %s %s", entityType, key))
	return nil
}

func runClaims(cmd *cobra.Command, args []string) error {
	if claimSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	svc := getClaimService()
	claims, err := svc.List(ctx)
	if err != nil {
		return err
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(claims)
	}
	if len(claims) == 0 {
		cli.Info("No active claims")
		return nil
	}
	headers := []string{"Entity", "Key", "Claimed By", "Session", "Claimed At", "Progress"}
	rows := make([][]string, 0, len(claims))
	for _, c := range claims {
		prog := "-"
		if c.Progress != nil {
			prog = fmt.Sprintf("%.0f%%", *c.Progress*100)
		}
		rows = append(rows, []string{
			c.EntityType, c.EntityKey, c.ClaimedBy, c.SessionID,
			c.ClaimedAt.Format(time.RFC3339), prog,
		})
	}
	cli.OutputTable(headers, rows)
	return nil
}
