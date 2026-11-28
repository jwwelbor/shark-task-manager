package commands

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runSprintPlan handles `shark sprint plan <sprint-key>`.
func runSprintPlan(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]

	// Step 2: Call service
	svc := getSprintPlanningService()
	view, err := svc.PlanSprint(cmd.Context(), sprintKey)
	if err != nil {
		return err
	}

	// Step 3: Format
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(view)
	}
	return printSprintPlanView(view)
}

// printPlanBacklog prints the unassigned-backlog section of the planning view.
func printPlanBacklog(view *services.SprintPlanView) {
	// Section 1: Backlog (unassigned entities available to pull into the sprint).
	// Columns: KEY | SIZE | TITLE — same layout as printBacklogGrouped.
	fmt.Printf("=== Backlog (%d unassigned entities) ===\n", len(view.Backlog))
	if len(view.Backlog) == 0 {
		fmt.Println("  (no unassigned entities)")
	} else {
		headers := []string{"KEY", "SIZE", "TITLE"}
		const titleColIdx = 2
		rows := make([][]string, 0, len(view.Backlog))
		for _, item := range view.Backlog {
			rows = append(rows, []string{
				item.Key,
				formatBacklogSize(item.Size),
				"", // title placeholder
			})
		}
		titleMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, titleColIdx)
		for i, item := range view.Backlog {
			rows[i][titleColIdx] = truncateToWidth(item.Title, titleMax)
		}
		cli.OutputTable(headers, rows)
	}
}

// printSprintPlanView prints the three planning sections for human output.
func printSprintPlanView(view *services.SprintPlanView) error {
	sprintLabel := ""
	if view.Sprint != nil {
		sprintLabel = fmt.Sprintf(" %s (%s)", view.Sprint.Key, view.Sprint.Name)
	}
	fmt.Printf("\nSprint Planning View%s\n\n", sprintLabel)

	printPlanBacklog(view)

	// Section 2: Capacity (all narrow numeric columns; cli.OutputTable handles widths).
	fmt.Printf("\n=== Capacity ===\n")
	if len(view.Capacity) == 0 {
		fmt.Println("  (no capacity configured — use `shark sprint capacity set`)")
	} else {
		headers := []string{"AGENT", "CAPACITY", "ALLOCATED", "REMAINING", "UNSIZED"}
		rows := make([][]string, 0, len(view.Capacity))
		for _, row := range view.Capacity {
			rows = append(rows, []string{
				row.AgentType,
				fmt.Sprintf("%.0f", row.CapacityPoints),
				fmt.Sprintf("%.0f", row.AllocatedPoints),
				fmt.Sprintf("%.0f", row.Remaining),
				fmt.Sprintf("%d", row.UnsizedAssigned),
			})
		}
		cli.OutputTable(headers, rows)
	}

	// Section 3: Readiness (DETAIL is the variable-width column).
	fmt.Printf("\n=== Readiness ===\n")
	if view.Readiness != nil {
		fmt.Printf("Overall Score: %d / 100\n", view.Readiness.OverallScore)
		if len(view.Readiness.Factors) > 0 {
			headers := []string{"FACTOR", "SCORE", "MAX", "DETAIL"}
			const detailColIdx = 3
			rows := make([][]string, 0, len(view.Readiness.Factors))
			for _, f := range view.Readiness.Factors {
				rows = append(rows, []string{
					f.Name,
					fmt.Sprintf("%d", f.Score),
					fmt.Sprintf("%d", f.MaxScore),
					"", // detail placeholder
				})
			}
			detailMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, detailColIdx)
			for i, f := range view.Readiness.Factors {
				rows[i][detailColIdx] = truncateToWidth(f.Detail, detailMax)
			}
			cli.OutputTable(headers, rows)
		}
	}
	fmt.Println()
	return nil
}

// runSprintReadiness handles `shark sprint readiness <sprint-key>`.
func runSprintReadiness(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]

	// Step 2: Call service
	svc := getSprintPlanningService()
	readiness, err := svc.GetSprintReadiness(cmd.Context(), sprintKey)
	if err != nil {
		return err
	}

	// Step 3: Format
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(readiness)
	}
	return printReadiness(sprintKey, readiness)
}

// printReadiness formats the readiness score and factor table for human output.
// FACTOR and DETAIL columns are width-aware: DETAIL absorbs the remaining
// console width, with FACTOR capped so a single long factor name doesn't
// crowd out the detail message.
func printReadiness(sprintKey string, r *services.SprintReadiness) error {
	fmt.Printf("\nSprint Readiness: %s\n", sprintKey)
	fmt.Printf("Overall Score: %d / 100\n\n", r.OverallScore)

	if len(r.Factors) > 0 {
		headers := []string{"FACTOR", "SCORE", "MAX", "DETAIL"}
		const detailColIdx = 3
		rows := make([][]string, 0, len(r.Factors))
		for _, f := range r.Factors {
			rows = append(rows, []string{
				f.Name,
				fmt.Sprintf("%d", f.Score),
				fmt.Sprintf("%d", f.MaxScore),
				"", // detail placeholder; filled below after width is computed
			})
		}
		detailMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, detailColIdx)
		for i, f := range r.Factors {
			rows[i][detailColIdx] = truncateToWidth(f.Detail, detailMax)
		}
		cli.OutputTable(headers, rows)
	}

	if len(r.UnsizedEntities) > 0 {
		fmt.Printf("\nUnsized entities (%d):\n", len(r.UnsizedEntities))
		for _, e := range r.UnsizedEntities {
			fmt.Printf("  %s  %s\n", e.Key, e.Title)
		}
	}
	if len(r.OversizedEntities) > 0 {
		fmt.Printf("\nOversized entities (%d):\n", len(r.OversizedEntities))
		for _, e := range r.OversizedEntities {
			fmt.Printf("  %s  %s\n", e.Key, e.Title)
		}
	}
	fmt.Println()
	return nil
}

// runSprintCapacitySet handles `shark sprint capacity set [sprint-key]`.
// With --default, writes to .sharkconfig.json and does NOT call the service.
// Without --default, calls SetSprintCapacity on the service for the sprint.
func runSprintCapacitySet(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	agentType, _ := cmd.Flags().GetString("agent")
	points, _ := cmd.Flags().GetFloat64("points")
	isDefault, _ := cmd.Flags().GetBool("default")

	// Step 2: Route based on --default flag
	if isDefault {
		// Write to config file only — do NOT call SetSprintCapacity service
		configPath, err := cli.GetConfigPath()
		if err != nil {
			return fmt.Errorf("failed to find config path: %w", err)
		}
		mgr := config.NewManager(configPath)
		if err := mgr.SetSprintCapacityDefault(agentType, points); err != nil {
			return fmt.Errorf("failed to update sprint defaults: %w", err)
		}
		if cli.GlobalConfig.JSON {
			return cli.OutputJSON(map[string]interface{}{
				"agent_type": agentType,
				"points":     points,
				"updated":    "sprint_defaults.capacity",
			})
		}
		cli.Success(fmt.Sprintf("Updated sprint default capacity: %s = %.0f pts", agentType, points))
		return nil
	}

	// Per-sprint set
	if len(args) == 0 {
		return fmt.Errorf("sprint key required (or use --default to set config default)")
	}
	sprintKey := args[0]

	svc := getSprintCapacityService()
	cap, err := svc.SetSprintCapacity(cmd.Context(), services.SetSprintCapacityInput{
		SprintKey: sprintKey,
		AgentType: agentType,
		Points:    points,
	})
	if err != nil {
		return err
	}

	// Step 3: Format
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cap)
	}
	cli.Success(fmt.Sprintf("Set capacity for %s in sprint %s: %.0f pts", agentType, sprintKey, points))
	return nil
}

// runSprintCapacityShow handles `shark sprint capacity show <sprint-key>`.
func runSprintCapacityShow(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]

	// Step 2: Call service
	svc := getSprintCapacityService()
	rows, err := svc.GetSprintCapacity(cmd.Context(), sprintKey)
	if err != nil {
		return err
	}

	// Step 3: Format
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(rows)
	}
	return printCapacityTable(sprintKey, rows)
}

// printCapacityTable formats and prints capacity rows for human output.
// Renders via cli.OutputTable so column widths match the rest of the
// CLI list views; all cells are short numeric/identifier values that
// fit comfortably even on narrow terminals.
func printCapacityTable(sprintKey string, rows []services.CapacityRow) error {
	fmt.Printf("\nCapacity: %s\n\n", sprintKey)
	if len(rows) == 0 {
		cli.Info("No capacity configured. Use `shark sprint capacity set` to configure agent capacity.")
		return nil
	}
	headers := []string{"AGENT", "CAPACITY", "ALLOCATED", "REMAINING", "UNSIZED"}
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, []string{
			row.AgentType,
			fmt.Sprintf("%.0f", row.CapacityPoints),
			fmt.Sprintf("%.0f", row.AllocatedPoints),
			fmt.Sprintf("%.0f", row.Remaining),
			fmt.Sprintf("%d", row.UnsizedAssigned),
		})
	}
	cli.OutputTable(headers, tableRows)
	fmt.Println()
	return nil
}
