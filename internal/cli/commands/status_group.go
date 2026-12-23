package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// --- Result types for JSON output ---

// StatusSetResult is the JSON output for the status set command.
type StatusSetResult struct {
	EntityType         string      `json:"entity_type"`
	EntityKey          string      `json:"entity_key"`
	Status             string      `json:"status"`
	Changed            bool        `json:"changed"`
	Message            string      `json:"message,omitempty"`
	PreviousStatus     string      `json:"previous_status,omitempty"`
	IsBackward         bool        `json:"is_backward,omitempty"`
	IsForced           bool        `json:"is_forced,omitempty"`
	Reason             string      `json:"reason,omitempty"`
	ChildCount         int         `json:"child_count,omitempty"`
	OrchestratorAction interface{} `json:"orchestrator_action,omitempty"`
}

// StatusHistoryResult is the JSON output for the status history command.
type StatusHistoryResult struct {
	EntityType string               `json:"entity_type"`
	EntityKey  string               `json:"entity_key"`
	History    []StatusHistoryEntry `json:"history"`
	Total      int                  `json:"total"`
}

// StatusHistoryEntry represents a single status change in the history.
type StatusHistoryEntry struct {
	Timestamp string `json:"timestamp"`
	OldStatus string `json:"old_status"`
	NewStatus string `json:"new_status"`
	Agent     string `json:"agent,omitempty"`
	Notes     string `json:"notes,omitempty"`
}

// --- Adapter type for entityTransitioner interface ---

// entityTransitionerFunc adapts a function to the entityTransitioner interface.
type entityTransitionerFunc func(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)

func (f entityTransitionerFunc) TransitionStatus(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	return f(ctx, key, targetStatus, opts)
}

// --- Command definitions ---

// statusSetCmd sets an entity to a specific status.
var statusSetCmd = &cobra.Command{
	Use:   "set <key> <status>",
	Short: "Set entity to a specific status",
	Long: `Set an epic, feature, or task to a specific status. Entity type is auto-detected from the key format.

Idempotent: if the entity is already at the target status, returns exit 0 with "changed": false.

Note: unlike "shark status advance", this command does NOT check for an open
blocking Question on the target entity. Use "shark status advance" when a
Question-blocking gate must be enforced.

Key Formats:
  E07                Epic
  E07-F01            Feature
  E07-F01-001        Task

Examples:
  shark status set E07 active                       Set epic to active
  shark status set E07-F01 active                   Set feature to active
  shark status set E07-F01-001 in_development       Set task to in_development
  shark status set E07-F01-001 todo --reason="Needs rework" --force   Force backward transition
  shark status set E07-F01-001 in_development --json                   JSON output`,
	Args: cobra.ExactArgs(2),
	RunE: runStatusSet,
}

// statusAdvanceCmd advances an entity to its next workflow status.
var statusAdvanceCmd = &cobra.Command{
	Use:   "advance <key>",
	Short: "Advance entity to next workflow status",
	Long: `Advance an epic, feature, or task to its next workflow status.

Auto-selects the default next status. If the entity is in a terminal status
or has no valid transitions, reports that and exits.

From a parking status (for example blocked or on_hold) the default is the status
the entity was parked from, computed from status history (chained parks are
walked back). If history cannot name it, nothing changes and the command fails:
inspect "shark status history <key>", then use
"shark status set <key> <status> --reason <why>".

For choosing a specific target status, use 'shark status set'.
For viewing available transitions, use 'shark status transitions'.

Examples:
  shark status advance E07-F01-001              Advance to next status
  shark status advance E07-F01-001 --outcome pass --session "$SID" --from-status code_review
  shark status advance E07                      Advance epic
  shark status advance E07-F01-001 --json       JSON output`,
	Args: cobra.ExactArgs(1),
	RunE: runStatusAdvance,
}

// statusTransitionsCmd shows available transitions for an entity (read-only).
var statusTransitionsCmd = &cobra.Command{
	Use:   "transitions <key>",
	Short: "Show available status transitions",
	Long: `Show the available status transitions for an epic, feature, or task without making any changes.

This is a read-only command that displays what transitions are currently valid.

Key Formats:
  E07                Epic
  E07-F01            Feature
  E07-F01-001        Task

Examples:
  shark status transitions E07-F01-001          Show transitions for task
  shark status transitions E07                  Show transitions for epic
  shark status transitions E07-F01 --json       JSON output`,
	Args: cobra.ExactArgs(1),
	RunE: runStatusTransitions,
}

// statusHistoryCmd shows entity status change history.
var statusHistoryCmd = &cobra.Command{
	Use:   "history <key>",
	Short: "Show entity status change history",
	Long: `Show the status change history for any entity type. Entity type is auto-detected
from the key format.

Key Formats:
  E07                Epic
  E07-F01            Feature
  E07-F01-001        Task (short format)
  T-E07-F01-001      Task (traditional format)
  B001               Bug
  CC-001             Change Card

Examples:
  shark status history E07                      Show epic history
  shark status history E07-F01                  Show feature history
  shark status history E07-F01-001              Show task history
  shark status history B001                     Show bug history
  shark status history CC-001                   Show change-card history
  shark status history E07-F01 --limit=10       Show last 10 changes
  shark status history E07-F01-001 --json       JSON output`,
	Args: cobra.ExactArgs(1),
	RunE: runStatusHistory,
}

func init() {
	// statusSetCmd flags
	statusSetCmd.Flags().String("reason", "", "Reason for backward or forced transitions")
	statusSetCmd.Flags().Bool("force", false, "Bypass workflow validation")
	statusSetCmd.Flags().String("notes", "", "Transition notes")
	statusSetCmd.Flags().String("agent", "", "Actor identity recorded as changed_by (default: $SHARK_ACTOR or 'cli')")

	addStatusAdvanceFlags(statusAdvanceCmd)

	// statusHistoryCmd flags
	statusHistoryCmd.Flags().Int("limit", 50, "Maximum number of history entries to show")

	// Register subcommands under statusCmd (defined in status.go)
	statusCmd.AddCommand(statusSetCmd)
	statusCmd.AddCommand(statusAdvanceCmd)
	statusCmd.AddCommand(statusTransitionsCmd)
	statusCmd.AddCommand(statusHistoryCmd)
}

// addStatusAdvanceFlags registers the `status advance` flags. --outcome is the
// route-based release: without it the command advances to the default next
// status; with it step.outcomes[outcome] is resolved (E35-F02).
func addStatusAdvanceFlags(cmd *cobra.Command) {
	cmd.Flags().String("outcome", "", "Release a semantic outcome (pass|fail|blocked|…) and route via the workflow's outcomes map")
	cmd.Flags().String("reason", "", "Reason recorded with the transition")
	cmd.Flags().String("agent", "", "Actor identity recorded as changed_by (default: $SHARK_ACTOR or 'cli')")
	cmd.Flags().String("session", "", "Lease/session id for guarded advances when advance_guard is enabled")
	cmd.Flags().String("from-status", "", "Expected current status for guarded advances when advance_guard is enabled")
	cmd.Flags().String("workdir", "", "Worker working directory for a bug research result")
	cmd.Flags().Bool("force-repeat", false, "Override guarded replay rejection when advance_guard.allow_repeat_with_force is enabled (requires --reason)")
}

// --- Helper functions ---

// dispatchTransition routes a transition request to the correct service based on entity type.
func dispatchTransition(ctx context.Context, entityType, key, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	switch entityType {
	case "epic":
		return cli.GetEpicService().TransitionStatus(ctx, key, targetStatus, opts)
	case "feature":
		return cli.GetFeatureService().TransitionStatus(ctx, key, targetStatus, opts)
	case "task":
		return cli.GetTaskService().TransitionStatus(ctx, key, targetStatus, opts)
	case "bug":
		return cli.GetBugService().TransitionStatus(ctx, key, targetStatus, opts)
	case "change", "change_card":
		return getChangeCardService().TransitionStatus(ctx, key, targetStatus, opts)
	case "tech_debt":
		return cli.GetTechDebtService().TransitionStatus(ctx, key, targetStatus, opts)
	case "question":
		return getQuestionService().TransitionStatus(ctx, key, targetStatus, opts)
	case "sprint":
		return cli.GetSprintService().TransitionStatus(ctx, key, targetStatus, opts)
	default:
		return nil, fmt.Errorf("unsupported entity type: %s", entityType)
	}
}

// dispatchNextStatus routes a next-status request to the correct service based on entity type.
func dispatchNextStatus(ctx context.Context, entityType, key string) (*services.NextStatusInfo, error) {
	switch entityType {
	case "epic":
		return cli.GetEpicService().GetNextStatus(ctx, key)
	case "feature":
		return cli.GetFeatureService().GetNextStatus(ctx, key)
	case "task":
		return cli.GetTaskService().GetNextStatus(ctx, key)
	case "bug":
		return cli.GetBugService().GetNextStatus(ctx, key)
	case "change", "change_card":
		return getChangeCardService().GetNextStatus(ctx, key)
	case "tech_debt":
		return cli.GetTechDebtService().GetNextStatus(ctx, key)
	case "question":
		return getQuestionService().GetNextStatus(ctx, key)
	case "sprint":
		return cli.GetSprintService().GetNextStatus(ctx, key)
	default:
		return nil, fmt.Errorf("unsupported entity type: %s", entityType)
	}
}

var statusTransitionUserErrors = []error{
	services.ErrReasonRequired,
	services.ErrForceReasonRequired,
	services.ErrAdvanceGuardSessionRequired,
	services.ErrAdvanceGuardFromStatusRequired,
	services.ErrAdvanceGuardForceRepeatNotAllowed,
	services.ErrAdvanceGuardForceRepeatReasonRequired,
	services.ErrAdvanceGuardRepeatRejected,
	services.ErrAdvanceGuardStaleFromStatus,
}

func isStatusTransitionUserError(err error) bool {
	for _, target := range statusTransitionUserErrors {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// handleStatusTransitionError maps known status transition errors onto typed
// *cli.ExitError values and wraps unrecognized errors with the command verb.
func handleStatusTransitionError(verb, entityType, key string, err error) error {
	if isStatusTransitionUserError(err) {
		return silentCLIError(3, err.Error(), err)
	}
	if isSystemOrTimeoutError(err) {
		return silentCLIError(2, fmt.Sprintf("Error: %v", err), err)
	}
	if strings.Contains(err.Error(), "not found") {
		return silentCLIError(1, fmt.Sprintf("%s %s not found", displayEntityTypeName(entityType), key), err)
	}
	return fmt.Errorf("failed to %s %s status: %w", verb, entityType, err)
}

// --- Command implementations ---

// runStatusSet implements the `shark status set <key> <status>` command.
func runStatusSet(cmd *cobra.Command, args []string) error {
	// Step 1: Parse arguments
	entityType, key, err := ParseGetArgs(args[:1])
	if err != nil {
		return fmt.Errorf("invalid key format: %w", err)
	}

	targetStatus := strings.ToLower(strings.TrimSpace(args[1]))
	if targetStatus == "" {
		return fmt.Errorf("target status cannot be empty")
	}

	if !hasStatusServiceOverride(entityType) {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Step 2: Perform transition (idempotency is handled in the service layer)
	transResult, err := dispatchTransition(ctx, entityType, key, targetStatus, statusSetOptions(cmd))
	if err != nil {
		return handleStatusTransitionError("set", entityType, key, err)
	}

	// Step 3: Format output
	return outputStatusSet(entityType, transResult)
}

func hasStatusServiceOverride(entityType string) bool {
	if (entityType == "change" || entityType == "change_card") && changeCardSvcOverride != nil {
		return true
	}
	return entityType == "question" && questionSvcOverride != nil
}

// statusSetOptions reads the `status set` flags into transition options.
func statusSetOptions(cmd *cobra.Command) services.TransitionOptions {
	reason, _ := cmd.Flags().GetString("reason")
	force, _ := cmd.Flags().GetBool("force")
	agent, _ := cmd.Flags().GetString("agent")
	if agent == "" {
		agent = advanceActor()
	}
	return services.TransitionOptions{Force: force, Reason: reason, Agent: agent}
}

// outputStatusSet formats a `status set` result; Transitioned decides between
// the changed and unchanged forms.
func outputStatusSet(entityType string, transResult *services.TransitionResult) error {
	if !transResult.Transitioned {
		result := &StatusSetResult{
			EntityType: entityType,
			EntityKey:  transResult.EntityKey,
			Status:     transResult.ToStatus,
			Changed:    false,
			Message:    fmt.Sprintf("Entity already at status '%s'", transResult.ToStatus),
		}

		if cli.GlobalConfig.JSON {
			return cli.OutputJSON(result)
		}

		cli.Success(result.Message)
		return nil
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(newChangedStatusSetResult(entityType, transResult))
	}

	printTransitionSummary(displayEntityTypeName(entityType), transResult)
	return nil
}

// newChangedStatusSetResult builds the JSON result of an applied `status set`.
func newChangedStatusSetResult(entityType string, transResult *services.TransitionResult) *StatusSetResult {
	return &StatusSetResult{
		EntityType:         entityType,
		EntityKey:          transResult.EntityKey,
		Status:             transResult.ToStatus,
		Changed:            true,
		Message:            fmt.Sprintf("%s -> %s", transResult.FromStatus, transResult.ToStatus),
		PreviousStatus:     transResult.FromStatus,
		IsBackward:         transResult.IsBackward,
		IsForced:           transResult.IsForced,
		Reason:             transResult.Reason,
		ChildCount:         transResult.ChildCount,
		OrchestratorAction: transResult.OrchestratorAction,
	}
}
