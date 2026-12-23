package commands

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runSprintAdd handles `shark sprint add <sprint-key> [entity-key]`.
// Supports single-entity add (positional args[1] or --entity flag) and
// bulk-add (--bulk, --bulk-bugs, --bulk-tech-debt, --bulk-changes).
// Bulk flags route to BulkAddToSprint; single-entity routes to AddEntityToSprint.
// F07: --at=N places the new entity at position N in the sprint pull queue.
// --at is mutually exclusive with all bulk flags (AC-T3).
func runSprintAdd(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]
	overrideReason, _ := cmd.Flags().GetString("override-reason")
	bulk := parseSprintBulkAdd(cmd)
	bulk.SprintKey, bulk.OverrideReason = sprintKey, overrideReason
	isBulk := bulk.FeatureKey != "" || len(bulk.EntityTypes) > 0

	// AC-T3: --at is mutually exclusive with all bulk flags.
	if cmd.Flags().Changed("at") && isBulk {
		return fmt.Errorf("--at cannot be combined with bulk flags (--bulk, --bulk-bugs, --bulk-tech-debt, --bulk-changes)")
	}

	svc := getSprintAssignmentService()

	// Step 2: Route — bulk paths call BulkAddToSprint; single path calls AddEntityToSprint.
	if isBulk {
		result, err := svc.BulkAddToSprint(cmd.Context(), bulk)
		if err != nil {
			return err
		}
		return formatBulkAddResult(result)
	}
	return addSingleSprintEntity(cmd, args, svc, sprintKey, overrideReason)
}

// addSingleSprintEntity assigns one entity to the sprint. The key may come from a
// positional arg or the --entity flag.
func addSingleSprintEntity(cmd *cobra.Command, args []string, svc sprintAssignmentServicer, sprintKey, overrideReason string) error {
	entityKey, _ := cmd.Flags().GetString("entity")
	if entityKey == "" && len(args) >= 2 {
		entityKey = args[1]
	}
	if entityKey == "" {
		return fmt.Errorf("provide an entity key (positional arg or --entity=<key>), or use --bulk/--bulk-bugs/--bulk-tech-debt/--bulk-changes for bulk add")
	}

	// Build AddEntityInput with optional Position (AC-T1: detect via Changed, not value).
	addInput := services.AddEntityInput{
		SprintKey:      sprintKey,
		EntityKey:      entityKey,
		OverrideReason: overrideReason,
	}
	if cmd.Flags().Changed("at") {
		atVal, _ := cmd.Flags().GetInt("at")
		addInput.Position = &atVal
	}

	assignment, warning, err := svc.AddEntityToSprint(cmd.Context(), addInput)
	if err != nil {
		return err
	}

	// Step 3: Format
	if warning != nil {
		message := fmt.Sprintf("Capacity warning: %s is over capacity (%.0f/%.0f pts allocated)",
			warning.AgentType, warning.Allocated, warning.Capacity)
		if cli.GlobalConfig.JSON {
			// Advisory write failure must not misreport a successful assignment;
			// the write error is discarded.
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), message)
		} else {
			cli.Warning(message)
		}
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(assignment)
	}
	// Human output: include sprint_order if set.
	if assignment.SprintOrder != nil {
		cli.Success(fmt.Sprintf("Added %s to sprint %s at position %d", entityKey, sprintKey, *assignment.SprintOrder))
	} else {
		cli.Success(fmt.Sprintf("Added %s to sprint %s", entityKey, sprintKey))
	}
	return nil
}

// parseSprintBulkAdd reads the bulk-add flags. A --bulk feature key takes
// precedence over the entity-type bulk flags.
func parseSprintBulkAdd(cmd *cobra.Command) services.BulkAddInput {
	if feature, _ := cmd.Flags().GetString("bulk"); feature != "" {
		return services.BulkAddInput{FeatureKey: feature}
	}
	var entityTypes []string
	for _, f := range []struct{ flag, entityType string }{
		{"bulk-bugs", "bug"},
		{"bulk-tech-debt", "tech_debt"},
		{"bulk-changes", "change_card"},
	} {
		if set, _ := cmd.Flags().GetBool(f.flag); set {
			entityTypes = append(entityTypes, f.entityType)
		}
	}
	return services.BulkAddInput{EntityTypes: entityTypes}
}

// runSprintReorder handles `shark sprint reorder <sprint-key> <entity-key> [<position>|--top|--bottom]`.
// Moves an entity to the specified position in the sprint pull queue and densely renumbers siblings.
// F07 (REQ-F-003): exactly one of positional position, --top, or --bottom must be specified.
func runSprintReorder(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]
	entityKey := args[1]

	target, err := parseReorderTarget(cmd, args)
	if err != nil {
		return err
	}

	// Step 2: Call service
	svc := getSprintAssignmentService()
	assignment, topN, err := svc.ReorderAssignment(cmd.Context(), sprintKey, entityKey, target)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]interface{}{
			"assignment": assignment,
			"queue":      topN,
		})
	}

	// Human output: print move confirmation then abbreviated pull queue (top-8).
	if assignment.SprintOrder != nil {
		fmt.Printf("Moved %s to position %d in %s.\n\n", entityKey, *assignment.SprintOrder, sprintKey)
	} else {
		fmt.Printf("Moved %s in %s.\n\n", entityKey, sprintKey)
	}
	printReorderQueue(topN)
	return nil
}

// parseReorderTarget resolves the single reorder destination from the optional
// positional argument and the --top/--bottom flags.
func parseReorderTarget(cmd *cobra.Command, args []string) (services.ReorderTarget, error) {
	var target services.ReorderTarget

	topFlag, _ := cmd.Flags().GetBool("top")
	bottomFlag, _ := cmd.Flags().GetBool("bottom")
	top := cmd.Flags().Changed("top") && topFlag
	bottom := cmd.Flags().Changed("bottom") && bottomFlag

	// Positional position argument (optional third arg).
	set := 0
	if len(args) >= 3 {
		p, err := parsePositionArg(args[2])
		if err != nil {
			return target, err
		}
		target.Position = &p
		set++
	}
	if top {
		target.Top = true
		set++
	}
	if bottom {
		target.Bottom = true
		set++
	}

	// AC-T2: mutual exclusion — position, --top, --bottom are mutually exclusive.
	if set > 1 {
		return target, fmt.Errorf("position, --top, and --bottom are mutually exclusive — specify exactly one")
	}
	if set == 0 {
		// The service would reject an empty target; return a friendlier CLI error.
		return target, fmt.Errorf("specify a position (e.g., 3), --top, or --bottom")
	}
	return target, nil
}

// parsePositionArg converts a string position argument to an int, returning a user-friendly error.
func parsePositionArg(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 {
		return 0, fmt.Errorf("position must be a positive integer, got %q", s)
	}
	return p, nil
}

// printReorderQueue prints the abbreviated pull queue after a reorder (spec §3.5).
// Columns: # | KEY | TITLE (top-8 items).
func printReorderQueue(items []*models.SprintAssignment) {
	if len(items) == 0 {
		return
	}
	fmt.Printf("  %-4s %-20s %s\n", "#", "KEY", "TITLE")
	fmt.Printf("  %-4s %-20s %s\n", strings.Repeat("-", 4), strings.Repeat("-", 20), strings.Repeat("-", 40))
	for _, item := range items {
		posStr := "~"
		if item.SprintOrder != nil {
			posStr = fmt.Sprintf("%d", *item.SprintOrder)
		}
		key := item.Key
		if key == "" {
			key = fmt.Sprintf("%s #%d", item.EntityType, item.EntityID)
		}
		fmt.Printf("  %-4s %-20s %s\n", posStr, key, item.Title)
	}
}

// runSprintRemove handles `shark sprint remove <sprint-key> <entity-key>`.
func runSprintRemove(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]
	entityKey := args[1]

	// Step 2: Call service
	svc := getSprintAssignmentService()
	if err := svc.RemoveEntityFromSprint(cmd.Context(), sprintKey, entityKey); err != nil {
		return err
	}

	// Step 3: Format
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]interface{}{
			"ok":         true,
			"sprint_key": sprintKey,
			"entity_key": entityKey,
		})
	}
	cli.Success(fmt.Sprintf("Removed %s from sprint %s", entityKey, sprintKey))
	return nil
}

// formatBulkAddResult formats and outputs a BulkAddResult (JSON or human).
func formatBulkAddResult(result *services.BulkAddResult) error {
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}
	// Human output: summarise per-type counts
	totalAdded := 0
	for _, n := range result.AddedByType {
		totalAdded += n
	}
	totalSkipped := 0
	for _, n := range result.SkippedByType {
		totalSkipped += n
	}
	cli.Success(fmt.Sprintf("Bulk add complete: %d added, %d skipped", totalAdded, totalSkipped))
	for t, n := range result.AddedByType {
		if n > 0 {
			cli.Info(fmt.Sprintf("  %s: %d added", t, n))
		}
	}
	for _, w := range result.CapacityWarnings {
		cli.Warning(fmt.Sprintf("Capacity warning: %s over capacity (%.0f/%.0f pts)", w.AgentType, w.Allocated, w.Capacity))
	}
	return nil
}

// runSprintNext handles `shark sprint next [--agent=type]`.
func runSprintNext(cmd *cobra.Command, args []string) error {
	agentType, _ := cmd.Flags().GetString("agent")

	svc := getSprintAssignmentService()
	item, err := svc.GetNextTask(cmd.Context(), agentType)
	if err != nil {
		return err
	}

	if cli.GlobalConfig.JSON {
		// A nil item is encoded as JSON null.
		if item == nil {
			return cli.OutputJSON(nil)
		}
		return cli.OutputJSON(item)
	}

	if item == nil {
		if agentType != "" {
			cli.Info(fmt.Sprintf("No more items found for agent type %q in eligible execution-phase sprints.", agentType))
		} else {
			cli.Info("No more items found in eligible execution-phase sprints.")
		}
		return nil
	}

	printNextItem(item)
	return nil
}

// printNextItem prints the human-readable view of the next sprint item.
func printNextItem(item *services.BacklogItemView) {
	fmt.Printf("\nNext Item: %s — %s\n", item.Key, item.Title)
	fmt.Printf("  Type:    %s\n", item.EntityType)
	fmt.Printf("  Title:   %s\n", item.Title)
	if item.AgentType != "" {
		fmt.Printf("  Agent:   %s\n", item.AgentType)
	}
	fmt.Printf("  Status:  %s\n", item.Status)
	if item.RequiresExpansion {
		fmt.Printf("  Next:    expand via shark plan %s\n", item.Key)
	}
	fmt.Printf("  Priority: %d\n", item.Priority)
	if item.Size != nil {
		fmt.Printf("  Size:     %d\n", *item.Size)
	}
	// REQ-F-004 human-mode output: Sprint position and selection reason (spec §3.5).
	if item.SprintOrder != nil {
		fmt.Printf("  Sprint order: #%d", *item.SprintOrder)
	} else {
		fmt.Printf("  Sprint order: (unordered)")
	}
	if item.SelectionReason != "" {
		fmt.Printf("  |  Selected by: %s", item.SelectionReason)
	}
	fmt.Println()
	if item.SprintKey != "" {
		fmt.Printf("  Sprint:  %s\n", item.SprintKey)
	}
	fmt.Println()
}
