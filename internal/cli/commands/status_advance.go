package commands

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// guardQuestionBlockedStatusAdvance preserves the single direct Question gate
// at the supported linked-work command boundary. It is intentionally after
// next-status/target resolution and immediately before the transition write;
// direct service and Question lifecycle callers remain outside this scope.
//
// This is a v1 scope decision (E39-F03 spec REQ-F-005 names only
// "shark status advance"; architecture.md's risk register lists "alternate
// gate bypass" as an accepted risk), not an oversight: runStatusSet (`shark
// status set`) and the web viewer's TransitionEpic/Feature/Task intentionally
// do not call this guard. If the gate is ever pushed to those surfaces,
// prefer moving the check into the shared transition path both CLI commands
// and the generic EntityService.TransitionStatus use, rather than a third
// duplicated call site.
func guardQuestionBlockedStatusAdvance(ctx context.Context, checker questionBlockChecker, entityType, key string) error {
	if checker == nil {
		return nil
	}
	var candidateType models.EntityType
	switch entityType {
	case "epic":
		candidateType = models.EntityTypeEpic
	case "feature":
		candidateType = models.EntityTypeFeature
	case "task":
		candidateType = models.EntityTypeTask
	case "bug":
		candidateType = models.EntityTypeBug
	case "change", "change_card":
		candidateType = models.EntityTypeChange
	case "tech_debt":
		candidateType = models.EntityTypeTechDebt
	default:
		return nil
	}
	block, err := checker.Check(ctx, candidateType, key)
	if err != nil {
		return err
	}
	if block == nil {
		return nil
	}
	return services.NewQuestionBlockedError(candidateType, key, block)
}

// advanceFlags holds the `status advance` flag values.
type advanceFlags struct {
	outcome     string
	reason      string
	agent       string
	sessionID   string
	fromStatus  string
	workdir     string
	forceRepeat bool
}

// readAdvanceFlags reads the flags. cmd may be nil in unit tests that call
// runStatusAdvance directly.
func readAdvanceFlags(cmd *cobra.Command) advanceFlags {
	var flags advanceFlags
	if cmd != nil {
		flags.outcome, _ = cmd.Flags().GetString("outcome")
		flags.reason, _ = cmd.Flags().GetString("reason")
		flags.agent, _ = cmd.Flags().GetString("agent")
		flags.sessionID, _ = cmd.Flags().GetString("session")
		flags.fromStatus, _ = cmd.Flags().GetString("from-status")
		flags.workdir, _ = cmd.Flags().GetString("workdir")
		flags.forceRepeat, _ = cmd.Flags().GetBool("force-repeat")
	}
	if flags.agent == "" {
		flags.agent = advanceActor()
	}
	return flags
}

// runStatusAdvance implements the `shark status advance <key>` command.
func runStatusAdvance(cmd *cobra.Command, args []string) error {
	// Start OTel span for this advance operation. The tracer returns a no-op
	// span when OTel is disabled, so no guard is needed.
	tracer := cli.GetTracer("shark.cli")
	spanCtx, span := tracer.Start(context.Background(), "shark.advance")
	defer span.End()

	// Step 1: Parse arguments
	entityType, key, err := ParseGetArgs(args)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("invalid key format: %w", err)
	}

	if advanceNextStatus == nil && !hasStatusServiceOverride(entityType) {
		if err := initCommandDB(); err != nil {
			span.SetStatus(codes.Error, err.Error())
			return err
		}
	}
	ctx, cancel := context.WithTimeout(spanCtx, 30*time.Second)
	defer cancel()

	// Step 2: Get current status info
	nextFn := advanceNextStatus
	if nextFn == nil {
		nextFn = dispatchNextStatus
	}
	info, err := nextFn(ctx, entityType, key)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return handleStatusTransitionError("get", entityType, key, err)
	}

	// Build result for JSON output
	result := buildNextStatusResult(entityType, info)

	// Terminal status or no transitions: nothing happens; still record span.
	if message := noTransitionMessage(displayEntityTypeName(entityType), info); message != "" {
		setAdvanceSpanAttributes(span, entityType, info, info.CurrentStatus, false)
		result.Message = message
		return reportNoTransition(message, result)
	}

	// Step 3: Build options, choose the target, transition.
	flags := readAdvanceFlags(cmd)
	opts, err := buildAdvanceOptions(ctx, entityType, info.CurrentStatus, flags)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	target, outcome, err := chooseAdvanceTarget(ctx, span, entityType, info, flags.outcome, &opts)
	if err != nil {
		return err
	}
	return performAdvance(ctx, span, entityType, info, advanceRoute{target: target, outcome: outcome, opts: opts}, result)
}

// buildAdvanceOptions validates --workdir and applies the advance-guard config.
func buildAdvanceOptions(ctx context.Context, entityType, fromStatus string, flags advanceFlags) (services.TransitionOptions, error) {
	opts := services.TransitionOptions{
		Reason:      flags.reason,
		Agent:       flags.agent,
		SessionID:   strings.TrimSpace(flags.sessionID),
		FromStatus:  strings.TrimSpace(flags.fromStatus),
		ForceRepeat: flags.forceRepeat,
	}
	if flags.workdir != "" {
		root, err := bindResearchWorkdir(ctx, entityType, fromStatus, flags.workdir)
		if err != nil {
			return opts, err
		}
		opts.ResearchArtifactRoot = root
	}
	if cfg, err := advanceConfig(); err == nil && cfg != nil && cfg.IsAdvanceGuardEnabled() {
		opts.GuardAdvance = true
	}
	return opts, nil
}

// bindResearchWorkdir validates a bug research worker directory and returns
// the research artifact root inside it.
func bindResearchWorkdir(ctx context.Context, entityType, fromStatus, workdir string) (string, error) {
	if entityType != "bug" || cli.GetWorkflowService().ForLevel("bug").NormalizeStatus(fromStatus) != "research" {
		return "", fmt.Errorf("--workdir is only supported when advancing bug research")
	}
	root, err := cli.FindProjectRoot()
	if err != nil {
		return "", fmt.Errorf("locate parent project: %w", err)
	}
	if err := runner.ValidateBugWorkingDir(ctx, root, workdir); err != nil {
		return "", err
	}
	return runner.BugWorktreeProjectRoot(ctx, root, workdir)
}

// chooseAdvanceTarget determines the target. With --outcome it resolves the
// route-based outcomes map (release semantics, D4). Without it, it selects the
// default target, which from a parking step is the parked-from step. It also
// returns the outcome value recorded on the span.
func chooseAdvanceTarget(ctx context.Context, span trace.Span, entityType string, info *services.NextStatusInfo, outcome string, opts *services.TransitionOptions) (string, string, error) {
	if strings.TrimSpace(outcome) == "" {
		target, err := resolveDefaultAdvanceTarget(ctx, entityType, info)
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
			return "", "", err
		}
		opts.Outcome = target
		return target, outcome, nil
	}
	outcome = strings.TrimSpace(strings.ToLower(outcome))
	target, ok := lookupOutcome(info.Outcomes, outcome)
	if !ok {
		span.SetStatus(codes.Error, "unknown outcome")
		return "", "", reportUnknownOutcome(info, outcome)
	}
	opts.Outcome = outcome
	// The resolved route is authoritative; record the outcome as the reason
	// so backward routes (e.g. fail) pass the backward-transition guard
	// without requiring --force.
	if opts.Reason == "" {
		opts.Reason = "release outcome: " + outcome
	}
	return target, outcome, nil
}

// lookupOutcome finds an outcome route, matching defined outcomes without
// regard to case.
func lookupOutcome(outcomes map[string]string, outcome string) (string, bool) {
	if target, ok := outcomes[outcome]; ok {
		return target, true
	}
	for name, target := range outcomes {
		if strings.EqualFold(name, outcome) {
			return target, true
		}
	}
	return "", false
}

// reportUnknownOutcome prints why an outcome cannot be released.
func reportUnknownOutcome(info *services.NextStatusInfo, outcome string) error {
	if len(info.Outcomes) == 0 {
		cli.Error(fmt.Sprintf("Status '%s' has no outcomes (route-based workflow required, or terminal/parking step). Use 'shark status set' to target a status directly.", info.CurrentStatus))
	} else {
		cli.Error(fmt.Sprintf("Unknown outcome '%s' for status '%s'. Valid outcomes: %s", outcome, info.CurrentStatus, strings.Join(sortedOutcomeKeys(info.Outcomes), ", ")))
	}
	return cli.NewSilentExitError(1, fmt.Errorf("unknown outcome %q", outcome))
}

// advanceRoute is the chosen transition of one `status advance`.
type advanceRoute struct {
	target  string
	outcome string
	opts    services.TransitionOptions
}

// performAdvance records the span, applies the Question gate and transitions.
func performAdvance(ctx context.Context, span trace.Span, entityType string, info *services.NextStatusInfo, route advanceRoute, result *EntityNextStatusResult) error {
	// Check whether the entity has a rejection note before transitioning.
	hadRejectionNote := advanceRejectionNote(ctx, entityType, info.EntityKey)

	// Set span attributes now that we have all values.
	setAdvanceSpanAttributes(span, entityType, info, route.target, hadRejectionNote)
	if route.outcome != "" {
		span.SetAttributes(attribute.String("outcome", route.outcome))
	}

	// Create adapter to satisfy entityTransitioner interface
	svc := entityTransitionerFunc(func(ctx context.Context, k string, ts string, opts services.TransitionOptions) (*services.TransitionResult, error) {
		return advanceTransition(ctx, entityType, k, ts, opts)
	})

	if err := guardQuestionBlockedStatusAdvance(ctx, advanceQuestionBlocker(), entityType, info.EntityKey); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	if err := performEntityTransition(ctx, svc, info.EntityKey, route.target, route.opts, result); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	return nil
}

// setAdvanceSpanAttributes sets the attributes every shark.advance span carries.
func setAdvanceSpanAttributes(span trace.Span, entityType string, info *services.NextStatusInfo, toStatus string, hadRejectionNote bool) {
	span.SetAttributes(
		attribute.String("entity_key", info.EntityKey),
		attribute.String("entity_type", entityType),
		attribute.String("from_status", info.CurrentStatus),
		attribute.String("to_status", toStatus),
		attribute.String("actor", advanceActor()),
		attribute.Bool("forced", false), // statusAdvanceCmd has no --force flag
		attribute.Bool("had_rejection_note", hadRejectionNote),
	)
}

// sortedOutcomeKeys returns the outcome names sorted for stable error output.
func sortedOutcomeKeys(outcomes map[string]string) []string {
	keys := make([]string, 0, len(outcomes))
	for k := range outcomes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// advanceActor returns the actor identity for the shark.advance span.
// It reads the SHARK_ACTOR environment variable, defaulting to "cli".
func advanceActor() string {
	if actor := os.Getenv("SHARK_ACTOR"); actor != "" {
		return actor
	}
	return "cli"
}

// checkRejectionNote returns true when the entity has at least one note of
// type "rejection". It is fail-soft: any error (DB unavailable, entity not
// found, etc.) returns false so the span is never blocked.
func checkRejectionNote(ctx context.Context, entityType, entityKey string) bool {
	// Only epic / feature / task entity types carry EntityNote records.
	// For bugs, change-cards, tech-debt, etc., fall back to false.
	var modelType models.EntityType
	switch entityType {
	case "epic":
		modelType = models.EntityTypeEpic
	case "feature":
		modelType = models.EntityTypeFeature
	case "task":
		modelType = models.EntityTypeTask
	default:
		return false
	}

	noteSvc, err := cli.GetNoteService(ctx)
	if err != nil {
		return false
	}

	notes, err := noteSvc.ListNotes(ctx, modelType, entityKey, []string{"rejection"})
	if err != nil {
		return false
	}
	return len(notes) > 0
}
