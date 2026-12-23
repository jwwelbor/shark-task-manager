package commands

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// nextStatusGetter can retrieve next-status info for an entity.
type nextStatusGetter interface {
	entityTransitioner
	GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error)
}

// makeNextStatusCmd creates a "next-status" command for the given entity type.
func makeNextStatusCmd(entityName string, getSvc func() nextStatusGetter) *cobra.Command {
	cmd := &cobra.Command{
		Use:   fmt.Sprintf("next-status <%s-key>", entityName),
		Short: fmt.Sprintf("Progress %s to next workflow status", entityName),
		Long: fmt.Sprintf(`Progress %s through its configured workflow by selecting from available transitions.

When %s has multiple valid next statuses, this command auto-selects the first one.
From a parking status (for example blocked or on_hold) it resumes the status the
entity was parked from, computed from status history. If history cannot name it,
the command fails; inspect "shark status history" and use "shark status set",
adding --force if that command is rejected.
For automation/scripting, use --status to specify the target directly.

Flags:
  --status=<name>   Transition directly to this status (non-interactive)
  --preview         Show available transitions without making changes
  --force           Bypass workflow validation (administrative override)

Examples:
  shark %s next-status <key>              Auto-advance to next status
  shark %s next-status <key> --preview    Show available transitions
  shark %s next-status <key> --status=active  Direct transition
  shark %s next-status <key> --json       JSON output (for scripting)`,
			articleEntity(entityName), articleEntity(entityName),
			entityName, entityName, entityName, entityName),
		Args: cobra.ExactArgs(1),
		RunE: makeRunNextStatus(entityName, getSvc),
	}

	cmd.Flags().String("status", "", "Target status for direct transition (non-interactive)")
	cmd.Flags().Bool("preview", false, "Show available transitions without making changes")
	cmd.Flags().Bool("force", false, "Bypass workflow validation")
	cmd.Flags().String("reason", "", "Reason for backward or forced transitions")
	cmd.Flags().String("agent", "", "Agent or user performing the transition")
	return cmd
}

// nextStatusFlags holds the generic `next-status` flag values.
type nextStatusFlags struct {
	status  string
	preview bool
	force   bool
	reason  string
	agent   string
}

func (f nextStatusFlags) options() services.TransitionOptions {
	return services.TransitionOptions{Force: f.force, Reason: f.reason, Agent: f.agent}
}

func readNextStatusFlags(cmd *cobra.Command) nextStatusFlags {
	var flags nextStatusFlags
	flags.status, _ = cmd.Flags().GetString("status")
	flags.preview, _ = cmd.Flags().GetBool("preview")
	flags.force, _ = cmd.Flags().GetBool("force")
	flags.reason, _ = cmd.Flags().GetString("reason")
	flags.agent, _ = cmd.Flags().GetString("agent")
	return flags
}

func makeRunNextStatus(entityName string, getSvc func() nextStatusGetter) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		svc, err := safeCallGetter(getSvc)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		entityKey := strings.ToUpper(strings.TrimSpace(args[0]))
		flags := readNextStatusFlags(cmd)

		info, err := svc.GetNextStatus(ctx, entityKey)
		if err != nil {
			if isSystemOrTimeoutError(err) {
				return silentCLIError(2, fmt.Sprintf("Error: %v", err), err)
			}
			if strings.Contains(err.Error(), "not found") {
				return silentCLIError(1, fmt.Sprintf("%s %s not found", displayEntityTypeName(entityName), entityKey), err)
			}
			return fmt.Errorf("failed to get %s status: %w", entityName, err)
		}

		result := buildNextStatusResult(entityName, info)
		if message := noTransitionMessage(displayEntityTypeName(entityName), info); message != "" {
			result.Message = message
			return reportNoTransition(message, result)
		}
		if flags.preview {
			return previewNextStatus(entityName, info, result)
		}
		if flags.status != "" {
			return transitionToStatus(ctx, svc, info, flags, result)
		}
		return autoNextStatus(ctx, entityName, svc, info, flags, result)
	}
}

// previewNextStatus shows the available transitions without making changes.
func previewNextStatus(entityName string, info *services.NextStatusInfo, result *EntityNextStatusResult) error {
	result.Message = "Preview mode - no changes made"

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	printStatusHeader(displayEntityTypeName(entityName), info)
	fmt.Println()
	fmt.Println("Available transitions:")
	printEntityTransitions(result.AvailableTransitions)
	fmt.Println()
	fmt.Printf("Use 'shark %s next-status %s' to transition\n", entityName, info.EntityKey)
	return nil
}

// transitionToStatus handles --status: the target must be a listed transition
// unless --force is set.
func transitionToStatus(ctx context.Context, svc entityTransitioner, info *services.NextStatusInfo, flags nextStatusFlags, result *EntityNextStatusResult) error {
	targetStatus := strings.TrimSpace(strings.ToLower(flags.status))
	if !flags.force {
		canonical, ok := findTransition(info.AvailableTransitions, targetStatus)
		if !ok {
			return rejectTransition(info, targetStatus)
		}
		targetStatus = canonical
	}
	return performEntityTransition(ctx, svc, info.EntityKey, targetStatus, flags.options(), result)
}

// autoNextStatus transitions to the default next status.
func autoNextStatus(ctx context.Context, entityName string, svc entityTransitioner, info *services.NextStatusInfo, flags nextStatusFlags, result *EntityNextStatusResult) error {
	if cli.GlobalConfig.JSON {
		result.Message = "Use --status=<name> to specify target status for JSON output"
		return cli.OutputJSON(result)
	}

	targetStatus, err := resolveDefaultAdvanceTarget(ctx, entityName, info)
	if err != nil {
		return err
	}
	cli.Info(fmt.Sprintf("Auto-selected next status: %s (from %d options)", targetStatus, len(info.AvailableTransitions)))
	return performEntityTransition(ctx, svc, info.EntityKey, targetStatus, flags.options(), result)
}

// makeSetStatusCmd creates a "set-status" command for the given entity type.
func makeSetStatusCmd(entityName string, getSvc func() entityTransitioner) *cobra.Command {
	cmd := &cobra.Command{
		Use:   fmt.Sprintf("set-status <%s-key> <status>", entityName),
		Short: fmt.Sprintf("Set %s to a specific workflow status", entityName),
		Long: fmt.Sprintf(`Set %s to a specific workflow status with validation and backward transition guards.

Backward transitions (moving to an earlier workflow phase) require --reason.
Use --force to bypass workflow validation (requires --reason).

Flags:
  --reason=<text>   Reason for backward or forced transitions (required for backward)
  --force           Bypass workflow validation (administrative override, requires --reason)
  --agent=<name>    Agent or user performing the transition

Examples:
  shark %s set-status <key> active                        Forward transition
  shark %s set-status <key> draft --reason="Rework needed"  Backward transition
  shark %s set-status <key> custom --force --reason="Override"  Force transition
  shark %s set-status <key> active --json                 JSON output`,
			articleEntity(entityName), entityName, entityName, entityName, entityName),
		Args: cobra.ExactArgs(2),
		RunE: makeRunSetStatus(entityName, getSvc),
	}

	cmd.Flags().String("reason", "", "Reason for backward or forced transitions")
	cmd.Flags().Bool("force", false, "Bypass workflow validation (requires --reason)")
	cmd.Flags().String("agent", "", "Agent or user performing the transition")
	return cmd
}

func makeRunSetStatus(entityName string, getSvc func() entityTransitioner) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		svc, err := safeCallGetter(getSvc)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		entityKey := strings.ToUpper(strings.TrimSpace(args[0]))
		targetStatus := strings.TrimSpace(strings.ToLower(args[1]))

		reason, _ := cmd.Flags().GetString("reason")
		force, _ := cmd.Flags().GetBool("force")
		agent, _ := cmd.Flags().GetString("agent")

		opts := services.TransitionOptions{
			Force:  force,
			Reason: reason,
			Agent:  agent,
		}

		result, err := svc.TransitionStatus(ctx, entityKey, targetStatus, opts)
		if err != nil {
			return setStatusError(entityName, entityKey, err)
		}

		if cli.GlobalConfig.JSON {
			return cli.OutputJSON(result)
		}

		printTransitionSummary(displayEntityTypeName(entityName), result)
		return nil
	}
}

// setStatusError maps a set-status failure to its exit code or returned error.
func setStatusError(entityName, entityKey string, err error) error {
	if isSystemOrTimeoutError(err) {
		return silentCLIError(2, fmt.Sprintf("Error: %v", err), err)
	}
	if strings.Contains(err.Error(), "reason required") || strings.Contains(err.Error(), "reason is required") {
		return silentCLIError(3, err.Error(), err)
	}
	if strings.Contains(err.Error(), "not found") {
		return silentCLIError(1, fmt.Sprintf("%s %s not found", displayEntityTypeName(entityName), entityKey), err)
	}
	return fmt.Errorf("failed to set %s status: %w", entityName, err)
}
