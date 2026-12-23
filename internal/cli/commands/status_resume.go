package commands

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/spf13/cobra"
)

var statusResumeCmd = &cobra.Command{
	Use:   "resume <key> --reason <text>",
	Short: "Reset the automatic rework window after a human review",
	Long: `Record a human decision to resume automatic rework for an entity that
shark run paused (no_progress, rework_limit or goal_phase_change).

The command writes a decision note and a status-history entry together. Rework
history recorded before it no longer counts toward the no-progress check or
the rework_limit ceiling. The status does not change; run the entity again to
continue.

Examples:
  shark status resume B001 --reason "split the remaining blocker into B002"
  shark status resume TD-004 --reason "reviewed the findings; retry the fix"`,
	Args: cobra.ExactArgs(1),
	RunE: runStatusResume,
}

func init() {
	statusResumeCmd.Flags().String("reason", "", "Why automatic rework may resume (required)")
	statusResumeCmd.Flags().String("agent", "", "Who resumed the rework (defaults to unset)")
	statusCmd.AddCommand(statusResumeCmd)
}

func runStatusResume(cmd *cobra.Command, args []string) error {
	entityType, key, err := ParseGetArgs(args)
	if err != nil {
		return fmt.Errorf("invalid key format: %w", err)
	}
	if entityType == "change_card" {
		entityType = "change"
	}
	if err := initCommandDB(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	reason, _ := cmd.Flags().GetString("reason")
	agent, _ := cmd.Flags().GetString("agent")
	svc, err := cli.GetReworkResumeService(ctx)
	if err != nil {
		return err
	}
	result, err := svc.Resume(ctx, models.EntityType(entityType), key, reason, agent)
	if err != nil {
		return err
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}
	cli.Success(fmt.Sprintf("Automatic rework resumed for %s at %s (note %d)", result.EntityKey, result.Marker.Status, result.NoteID))
	return nil
}
