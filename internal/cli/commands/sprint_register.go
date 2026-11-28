package commands

import (
	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

func init() {
	registerSprintCommands()
	registerSprintLifecycleFlags()
	registerSprintAssignmentFlags()
}

// registerSprintCommands attaches the sprint command and its subcommands.
func registerSprintCommands() {
	cli.RootCmd.AddCommand(sprintCmd)
	sprintCmd.AddCommand(sprintCreateCmd)
	sprintCmd.AddCommand(sprintGetCmd)
	sprintCmd.AddCommand(sprintListCmd)
	sprintCmd.AddCommand(sprintUpdateCmd)
	sprintCmd.AddCommand(sprintDeleteCmd)
	sprintCmd.AddCommand(sprintStartCmd)
	sprintCmd.AddCommand(sprintCloseCmd)
	sprintCmd.AddCommand(sprintGoalReviewCmd)
	sprintCmd.AddCommand(sprintArchiveCmd)
	sprintCmd.AddCommand(sprintVelocityCmd)
	sprintCmd.AddCommand(sprintBurndownCmd)
	sprintCmd.AddCommand(sprintSummaryCmd)
	// F03 assignment commands
	sprintCmd.AddCommand(sprintAddCmd)
	sprintCmd.AddCommand(sprintRemoveCmd)
	sprintCmd.AddCommand(sprintBacklogCmd)
	sprintCmd.AddCommand(sprintNextCmd)
	// F07 ordering commands
	sprintCmd.AddCommand(sprintReorderCmd)
	// F05 commands
	sprintCmd.AddCommand(sprintPlanCmd)
	sprintCmd.AddCommand(sprintReadinessCmd)
	sprintCapacityCmd.AddCommand(sprintCapacitySetCmd)
	sprintCapacityCmd.AddCommand(sprintCapacityShowCmd)
	sprintCmd.AddCommand(sprintCapacityCmd)
}

// registerSprintLifecycleFlags registers flags for sprint lifecycle and reporting commands.
func registerSprintLifecycleFlags() {
	// Create flags
	sprintCreateCmd.Flags().StringVar(&sprintStartDate, "start", "", "Sprint start date (YYYY-MM-DD)")
	sprintCreateCmd.Flags().StringVar(&sprintEndDate, "end", "", "Sprint end date (YYYY-MM-DD)")
	sprintCreateCmd.Flags().StringVar(&sprintGoal, "goal", "", "Sprint goal (optional)")
	_ = sprintCreateCmd.MarkFlagRequired("start")
	_ = sprintCreateCmd.MarkFlagRequired("end")

	// List flags
	sprintListCmd.Flags().StringVar(&sprintStatus, "status", "", "Filter by status")

	// Update flags
	sprintUpdateCmd.Flags().StringVar(&sprintName, "name", "", "New sprint name")
	sprintUpdateCmd.Flags().StringVar(&sprintGoal, "goal", "", "New sprint goal")
	sprintUpdateCmd.Flags().StringVar(&sprintEndDate, "end", "", "New sprint end date (YYYY-MM-DD)")

	// Delete flags
	sprintDeleteCmd.Flags().BoolVar(&sprintForce, "force", false, "Skip confirmation prompt")

	// Close flags (T-E19-F03-007)
	sprintCloseCmd.Flags().String("carryover", "", "Carryover mode: next or backlog (default from config)")
	sprintGoalReviewCmd.Flags().String("goal", "", "Declared executable sprint goal")
	sprintGoalReviewCmd.Flags().String("before", "", "Observed result before the demonstration")
	sprintGoalReviewCmd.Flags().String("after", "", "Observed result after the demonstration")
	sprintGoalReviewCmd.Flags().String("reviewer", "", "Reviewer identity")
	sprintGoalReviewCmd.Flags().String("outcome", "", "Review outcome: accepted or rejected")

	// Velocity flags
	sprintVelocityCmd.Flags().Int("sprints", 5, "Number of recent sprints to include (1–100, default 5)")

	// Summary flags
	sprintSummaryCmd.Flags().Bool("detailed", false, "Include detailed cycle-time, size-band distribution, and carryover entities")

}

// registerSprintAssignmentFlags registers flags for backlog, assignment and capacity commands.
func registerSprintAssignmentFlags() {
	// Backlog flags (F03 base filters + F07 view/include-completed)
	sprintBacklogCmd.Flags().String("type", "", "Filter by entity type: task, bug, change/change_card, tech_debt")
	sprintBacklogCmd.Flags().Bool("blocked", false, "Show only blocked entities")
	sprintBacklogCmd.Flags().Bool("all", false, "Show all items regardless of status (includes terminal-status items in ordered view)")
	sprintBacklogCmd.Flags().Bool("include-completed", false, "Include completed/terminal-status items in ordered view")

	// Add flags (F05 - single entity and bulk; F07 - --at position)
	sprintAddCmd.Flags().String("entity", "", "Entity key to assign (e.g., E07-F01-001, B001)")
	sprintAddCmd.Flags().String("bulk", "", "Feature key: assign all eligible tasks from this feature")
	sprintAddCmd.Flags().Bool("bulk-bugs", false, "Assign all open bugs not already in a sprint")
	sprintAddCmd.Flags().Bool("bulk-tech-debt", false, "Assign all open tech-debt items not already in a sprint")
	sprintAddCmd.Flags().Bool("bulk-changes", false, "Assign all open change-cards not already in a sprint")
	sprintAddCmd.Flags().Int("at", 0, "Insert at this 1-based position in the sprint pull queue (mutually exclusive with bulk flags)")
	sprintAddCmd.Flags().String("override-reason", "", "Reason (20-500 characters) for admitting blocked prerequisite work")

	// Reorder flags (F07)
	sprintReorderCmd.Flags().Bool("top", false, "Move to position 1 (equivalent to --at=1)")
	sprintReorderCmd.Flags().Bool("bottom", false, "Move to the last position")

	// Backlog view flag (F07)
	sprintBacklogCmd.Flags().String("view", "", "Display mode: ordered (pull queue) or grouped (by status). Default: ordered for active sprints, grouped otherwise")

	// Capacity set flags
	sprintCapacitySetCmd.Flags().String("agent", "", "Agent type (e.g., backend, frontend, qa)")
	sprintCapacitySetCmd.Flags().Float64("points", 0, "Capacity in story points (must be > 0)")
	sprintCapacitySetCmd.Flags().Bool("default", false, "Write to sprint_defaults in .sharkconfig.json instead of per-sprint DB row")
	_ = sprintCapacitySetCmd.MarkFlagRequired("agent")
	_ = sprintCapacitySetCmd.MarkFlagRequired("points")

	// Next flags
	sprintNextCmd.Flags().String("agent", "", "Filter by agent type (e.g., backend, frontend)")
}
