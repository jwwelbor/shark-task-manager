package commands

import (
	"github.com/spf13/cobra"
)

// sprintCmd is the parent command for all sprint operations.
var sprintCmd = &cobra.Command{
	Use:     "sprint",
	Short:   "Manage sprints",
	GroupID: "advanced",
	Long: `Sprint management operations for planning and executing work sprints.

Sprints are assigned keys in format S### (e.g., S001, S042).

Examples:
  shark sprint create "Sprint 1" --start=2026-03-18 --end=2026-04-01
  shark sprint list
  shark sprint get S001
  shark sprint start S001
  shark sprint close S001`,
}

// sprintCreateCmd creates a new sprint.
var sprintCreateCmd = &cobra.Command{
	Use:   "create <name> --start=DATE --end=DATE [--goal=text]",
	Short: "Create a new sprint",
	Long: `Create a new sprint with auto-generated key (S### format).

Start and end dates must be in YYYY-MM-DD format.
End date must be after start date.

Examples:
  shark sprint create "Sprint 24" --start=2026-03-18 --end=2026-04-01
  shark sprint create "Sprint 24" --start=2026-03-18 --end=2026-04-01 --goal="Implement auth"
  shark sprint create "Sprint 24" --start=2026-03-18 --end=2026-04-01 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintCreate,
}

// sprintGetCmd retrieves a specific sprint by key.
var sprintGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get sprint details",
	Long: `Display detailed information about a specific sprint.

Examples:
  shark sprint get S001
  shark sprint get S001 --json
  shark sprint get S001 --field status`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintGet,
}

// sprintListCmd lists sprints with optional filters.
var sprintListCmd = &cobra.Command{
	Use:   "list",
	Short: "List sprints",
	Long: `List sprints with optional filtering by status.

Examples:
  shark sprint list
  shark sprint list --status=in_progress
  shark sprint list --status=completed --json`,
	RunE: runSprintList,
}

// sprintUpdateCmd updates sprint fields.
var sprintUpdateCmd = &cobra.Command{
	Use:   "update <key>",
	Short: "Update a sprint",
	Long: `Update sprint fields (name, goal, end date).

At least one update flag must be provided.

Examples:
  shark sprint update S001 --name="Sprint 24 (Extended)"
  shark sprint update S001 --goal="Complete authentication"
  shark sprint update S001 --end=2026-04-08
  shark sprint update S001 --name="Updated" --goal="New goal" --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintUpdate,
}

// sprintDeleteCmd deletes a sprint.
var sprintDeleteCmd = &cobra.Command{
	Use:   "delete <key>",
	Short: "Delete a sprint",
	Long: `Delete a sprint. Only sprints in planning status can be deleted.

Confirmation is required unless --force is provided.

Examples:
  shark sprint delete S001
  shark sprint delete S001 --force
  shark sprint delete S001 --force --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintDelete,
}

// sprintStartCmd starts a sprint (transitions to in_progress).
var sprintStartCmd = &cobra.Command{
	Use:   "start <key>",
	Short: "Start a sprint",
	Long: `Transition a sprint to in_progress status.

Only one sprint can be in_progress at a time.

Examples:
  shark sprint start S001
  shark sprint start S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintStart,
}

// sprintCloseCmd closes a sprint with optional carryover of incomplete entities.
var sprintCloseCmd = &cobra.Command{
	Use:   "close <key>",
	Short: "Close a sprint with carryover",
	Long: `Close an active sprint, optionally carrying over incomplete entities.

Carryover modes:
  next    — Move incomplete entities to the next planning sprint (auto-created if none exists).
  backlog — Soft-delete incomplete assignments, returning entities to the backlog.

The default mode is read from sprint_defaults.carryover_behavior in .sharkconfig.json
(defaults to "next" when absent).

Examples:
  shark sprint close S001
  shark sprint close S001 --carryover=next
  shark sprint close S001 --carryover=backlog
  shark sprint close S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintClose,
}

var sprintGoalReviewCmd = &cobra.Command{
	Use:   "goal-review <sprint-key>",
	Short: "Submit sprint goal review evidence",
	Args:  cobra.ExactArgs(1),
	RunE:  runSprintGoalReview,
}

// sprintArchiveCmd archives a sprint (transitions to completed).
var sprintArchiveCmd = &cobra.Command{
	Use:   "archive <key>",
	Short: "Archive a sprint",
	Long: `Transition a sprint to completed status.

Examples:
  shark sprint archive S001
  shark sprint archive S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintArchive,
}

// sprintVelocityCmd shows velocity data for recent completed sprints.
var sprintVelocityCmd = &cobra.Command{
	Use:   "velocity",
	Short: "Show sprint velocity history",
	Long: `Show velocity data for the last N completed sprints.

Velocity is the total completed story-point size across the sprint.
Unsized entities are counted separately and do not contribute to velocity.

Examples:
  shark sprint velocity
  shark sprint velocity --sprints=10
  shark sprint velocity --json`,
	Args: cobra.NoArgs,
	RunE: runSprintVelocity,
}

// sprintBurndownCmd shows burndown data for a sprint.
var sprintBurndownCmd = &cobra.Command{
	Use:   "burndown [SPRINT_KEY]",
	Short: "Show sprint burndown chart",
	Long: `Show burndown data for a sprint.

When SPRINT_KEY is omitted, the current active sprint is used.
Future days show — in the Actual column.

Examples:
  shark sprint burndown
  shark sprint burndown S001
  shark sprint burndown S001 --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runSprintBurndown,
}

// sprintSummaryCmd shows a summary report for a completed or archived sprint.
var sprintSummaryCmd = &cobra.Command{
	Use:   "summary <SPRINT_KEY>",
	Short: "Show sprint summary report",
	Long: `Show a summary report for a completed or archived sprint.

Summary includes: planned/completed size and count, velocity metrics,
and optionally detailed cycle-time, size-band distribution, and carryover entities.

Use --detailed to include extended analytics.

Examples:
  shark sprint summary S001
  shark sprint summary S001 --detailed
  shark sprint summary S001 --json
  shark sprint summary S001 --detailed --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintSummary,
}

// sprintAddCmd assigns one entity (or a bulk set) to a sprint.
var sprintAddCmd = &cobra.Command{
	Use:   "add <sprint-key> [entity-key]",
	Short: "Add an entity (or bulk entities) to a sprint",
	Long: `Assign one entity or a group of entities to a sprint.

Supported entity types: task, bug, change-card (canonical CC-### key; C###/CC### aliases accepted), tech-debt (TD-###).
Features cannot be added directly — add their child tasks individually or use --bulk=<feature-key>.

Single-entity add (positional):
  shark sprint add S001 E07-F01-001

Single-entity add (flag):
  shark sprint add S001 --entity=E07-F01-001

Bulk-add all eligible tasks from a feature:
  shark sprint add S001 --bulk=E07-F34

Bulk-add all open bugs/tech-debt/change-cards not yet in a sprint:
  shark sprint add S001 --bulk-bugs
  shark sprint add S001 --bulk-tech-debt
  shark sprint add S001 --bulk-changes

Examples:
  shark sprint add S001 E07-F01-001
  shark sprint add S001 B001
  shark sprint add S001 --entity=B001
  shark sprint add S001 --bulk=E07-F34
  shark sprint add S001 --bulk-bugs --json`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runSprintAdd,
}

// sprintRemoveCmd removes an entity from a sprint.
var sprintRemoveCmd = &cobra.Command{
	Use:   "remove <sprint-key> <entity-key>",
	Short: "Remove an entity from a sprint",
	Long: `Remove an entity assignment from a sprint.

Examples:
  shark sprint remove S001 E07-F01-001
  shark sprint remove S001 B001
  shark sprint remove S001 CC-001
  shark sprint remove S001 TD-001 --json`,
	Args: cobra.ExactArgs(2),
	RunE: runSprintRemove,
}

// sprintBacklogCmd shows all entities assigned to a sprint.
var sprintBacklogCmd = &cobra.Command{
	Use:   "backlog <sprint-key> [--type=task|bug|change|change_card|tech_debt] [--blocked] [--all]",
	Short: "View all entities assigned to a sprint",
	Long: `Display all entities assigned to a sprint, grouped by status.

Use --type to filter by entity type. Use --blocked to show only blocked entities.
Use --all to include terminal-status items in ordered view.

Examples:
  shark sprint backlog S001
  shark sprint backlog S001 --type=task
  shark sprint backlog S001 --blocked
  shark sprint backlog S001 --all
  shark sprint backlog S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintBacklog,
}

// sprintPlanCmd shows the composite planning view for a sprint.
var sprintPlanCmd = &cobra.Command{
	Use:   "plan <sprint-key>",
	Short: "Show sprint planning view",
	Long: `Display the composite planning view for a sprint.

The planning view shows three sections:
  Backlog   — unassigned entities eligible for assignment
  Capacity  — per-agent-type capacity vs. allocated story points
  Readiness — 0-100 readiness score with 6-factor breakdown

Examples:
  shark sprint plan S001
  shark sprint plan S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintPlan,
}

// sprintReadinessCmd shows the readiness score for a sprint.
var sprintReadinessCmd = &cobra.Command{
	Use:   "readiness <sprint-key>",
	Short: "Show sprint readiness score",
	Long: `Display the readiness score (0-100) and 6-factor breakdown for a sprint.

Examples:
  shark sprint readiness S001
  shark sprint readiness S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintReadiness,
}

// sprintCapacityCmd is the parent for capacity sub-commands.
var sprintCapacityCmd = &cobra.Command{
	Use:   "capacity",
	Short: "Manage sprint capacity",
	Long: `Set or show per-sprint agent-type capacity configuration.

Examples:
  shark sprint capacity set S001 --agent=backend --points=21
  shark sprint capacity show S001
  shark sprint capacity set --default --agent=backend --points=21`,
}

// sprintCapacitySetCmd sets or updates agent-type capacity for a sprint (or default).
var sprintCapacitySetCmd = &cobra.Command{
	Use:   "set [sprint-key]",
	Short: "Set capacity for a sprint or update the default",
	Long: `Create or update capacity for a (sprint, agent-type) pair.

With --default, writes the value to sprint_defaults.capacity in .sharkconfig.json
and does NOT modify the sprint_capacity table. New sprints will inherit the value.

Without --default, upserts the sprint_capacity row for the given sprint key.

Examples:
  shark sprint capacity set S001 --agent=backend --points=21
  shark sprint capacity set --default --agent=backend --points=21`,
	Args: cobra.MaximumNArgs(1),
	RunE: runSprintCapacitySet,
}

// sprintCapacityShowCmd displays capacity vs. allocation for a sprint.
var sprintCapacityShowCmd = &cobra.Command{
	Use:   "show <sprint-key>",
	Short: "Show capacity vs. allocation for a sprint",
	Long: `Display a table of agent-type capacity vs. allocated story points.

Columns: AgentType | Capacity | Allocated | Remaining | Unsized

Examples:
  shark sprint capacity show S001
  shark sprint capacity show S001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runSprintCapacityShow,
}

// sprintReorderCmd moves an entity to a new position in the sprint pull queue.
var sprintReorderCmd = &cobra.Command{
	Use:   "reorder <sprint-key> <entity-key> [<position>]",
	Short: "Move an entity to a new position in the sprint pull queue",
	Long: `Move an entity to a specific position within the sprint's ordered pull queue.
Positions are 1-based and densely renumbered after each reorder.

Use --top to move to position 1, --bottom to move to the last position.
Exactly one of <position>, --top, or --bottom must be specified.

After a successful reorder the top-8 pull queue is displayed.

Note: concurrent reorders on the same sprint use last-writer-wins semantics
(SQLite WAL serializes writes).

Examples:
  shark sprint reorder S001 E07-F01-001 3
  shark sprint reorder S001 B042 --top
  shark sprint reorder S001 E07-F01-001 --bottom
  shark sprint reorder S001 E07-F01-001 3 --json`,
	Args: cobra.RangeArgs(2, 3),
	RunE: runSprintReorder,
}

// sprintNextCmd retrieves the next item to work on across execution-phase sprints.
var sprintNextCmd = &cobra.Command{
	Use:   "next",
	Short: "Get the next item across execution-phase sprints",
	Long: `Identify and display the next highest-priority item across execution-phase sprints.
Optionally filter by agent type.

This compatibility command returns the first candidate from the shared sprint
selector. To preview candidates for one specific sprint, use ` + "`shark plan S###`" + `.

Selection logic:
1. Sprint order (lowest first)
2. Explicit Execution Order (lowest first)
3. Priority (highest first, 1=highest)
4. Date Assigned (oldest first)

Examples:
  shark sprint next
  shark sprint next --agent=backend
  shark sprint next --json`,
	Args: cobra.NoArgs,
	RunE: runSprintNext,
}

// Command flag variables
var (
	sprintStartDate string
	sprintEndDate   string
	sprintGoal      string
	sprintStatus    string
	sprintName      string
	sprintForce     bool
)
