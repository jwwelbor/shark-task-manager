package commands

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runSprintVelocity handles the `shark sprint velocity` command.
func runSprintVelocity(cmd *cobra.Command, _ []string) error {
	// Step 1: Parse
	n, _ := cmd.Flags().GetInt("sprints")

	// Step 2: Call service (validation of n range 1–100 happens in service)
	svc := getSprintAnalyticsService()
	result, err := svc.GetVelocity(cmd.Context(), n)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	return printVelocityTable(result)
}

// runSprintBurndown handles the `shark sprint burndown [SPRINT_KEY]` command.
func runSprintBurndown(cmd *cobra.Command, args []string) error {
	// Step 1: Parse — key is optional; empty string means "active sprint"
	var sprintKey string
	if len(args) > 0 {
		sprintKey = args[0]
	}

	// Step 2: Call service
	svc := getSprintAnalyticsService()
	result, err := svc.GetBurndown(cmd.Context(), sprintKey)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	return printBurndownTable(result)
}

// runSprintSummary handles the `shark sprint summary <SPRINT_KEY>` command.
func runSprintSummary(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]
	detailed, _ := cmd.Flags().GetBool("detailed")

	// Step 2: Call service
	svc := getSprintAnalyticsService()
	result, err := svc.GetSummary(cmd.Context(), sprintKey, detailed)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	return printSummaryTable(result, detailed)
}

// printVelocityTable formats and prints velocity data as a human-readable table.
func printVelocityTable(result *services.VelocityResult) error {
	if result.InsufficientData {
		cli.Warning(fmt.Sprintf("Insufficient data: need at least 3 completed sprints (have %d)", result.SprintCount))
	}

	if len(result.Sprints) == 0 {
		cli.Info("No completed sprints found")
		return nil
	}

	fmt.Printf("\nSprint Velocity (last %d sprints)\n", result.SprintCount)

	headers := []string{"KEY", "NAME", "COMPLETED", "UNSIZED"}
	const nameColIdx = 1
	rows := make([][]string, 0, len(result.Sprints))
	for _, s := range result.Sprints {
		rows = append(rows, []string{
			s.Key,
			"", // name placeholder; filled below after width is computed
			fmt.Sprintf("%d", s.CompletedSize),
			fmt.Sprintf("%d", s.UnsizedCompleted),
		})
	}
	nameMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, nameColIdx)
	for i, s := range result.Sprints {
		rows[i][nameColIdx] = truncateToWidth(s.Name, nameMax)
	}
	cli.OutputTable(headers, rows)

	fmt.Printf("Trailing Average: %.1f\n\n", result.TrailingAverage)
	return nil
}

// printBurndownTable formats and prints burndown data as a human-readable ASCII table.
// Uses ASCII-only characters except for em-dash (U+2014) for future days (AC-B-6).
func printBurndownTable(result *services.BurndownResult) error {
	if len(result.DataPoints) == 0 {
		cli.Info(fmt.Sprintf("No burndown data available for sprint %s (planning status has no data)", result.SprintKey))
		return nil
	}

	fmt.Printf("\nBurndown: %s (%s)\n", result.SprintKey, result.SprintName)
	fmt.Printf("Total Size: %d  Unsized: %d\n\n", result.TotalSize, result.UnsizedTotal)

	headers := []string{"DAY", "IDEAL", "ACTUAL", "UNSIZED"}
	rows := make([][]string, 0, len(result.DataPoints))
	for _, dp := range result.DataPoints {
		var actualStr string
		if dp.ActualRemaining != nil {
			actualStr = fmt.Sprintf("%.1f", *dp.ActualRemaining)
		} else {
			actualStr = "—" // em-dash U+2014 for future days (AC-B-6 allows em-dash)
		}
		rows = append(rows, []string{
			dp.Date.Format("2006-01-02"),
			fmt.Sprintf("%.1f", dp.IdealRemaining),
			actualStr,
			fmt.Sprintf("%d", dp.UnsizedRemaining),
		})
	}
	cli.OutputTable(headers, rows)
	fmt.Println()
	return nil
}

// printSummaryTable formats and prints sprint summary data as a human-readable display.
func printSummaryTable(result *services.SprintSummaryResult, detailed bool) error {
	fmt.Printf("\nSprint Summary: %s (%s)\n\n", result.SprintKey, result.SprintName)
	fmt.Printf("  Planned size:     %d\n", result.PlannedSize)
	fmt.Printf("  Completed size:   %d  (%.1f%%)\n", result.CompletedSize, result.CompletionPctBySize)
	fmt.Printf("  Planned count:    %d\n", result.PlannedCount)
	fmt.Printf("  Completed count:  %d\n", result.CompletedCount)
	fmt.Printf("  Unsized planned:  %d\n", result.UnsizedPlanned)
	fmt.Printf("  Unsized completed:%d\n", result.UnsizedCompleted)
	fmt.Printf("\nVelocity\n")
	fmt.Printf("  This sprint:      %d\n", result.VelocityThisSprint)
	fmt.Printf("  Trailing average: %.1f\n", result.TrailingAvgVelocity)
	fmt.Printf("  Delta:            %+.1f  (%+.1f%%)\n", result.VelocityDelta, result.VelocityDeltaPct)

	if detailed {
		printSummaryDetailed(result)
		if err := printCycleTime(result.CycleTimeByPhase); err != nil {
			return err
		}
		if err := printSizeDistribution(result.SizeBandDistribution); err != nil {
			return err
		}
		if err := printCarryover(result.CarryoverEntities); err != nil {
			return err
		}
	}
	fmt.Println()
	return nil
}

// printSummaryDetailed prints the mid-sprint add/remove summary block.
func printSummaryDetailed(result *services.SprintSummaryResult) {
	fmt.Printf("\nDetailed\n")
	if result.AddedMidSprintCount != nil {
		addedSize := 0
		if result.AddedMidSprintSize != nil {
			addedSize = *result.AddedMidSprintSize
		}
		fmt.Printf("  Added mid-sprint: %d (size: %d)\n", *result.AddedMidSprintCount, addedSize)
	}
	if result.RemovedMidSprintCount != nil {
		removedSize := 0
		if result.RemovedMidSprintSize != nil {
			removedSize = *result.RemovedMidSprintSize
		}
		fmt.Printf("  Removed mid-sprint:%d (size: %d)\n", *result.RemovedMidSprintCount, removedSize)
	}
}

// printCycleTime prints the cycle-time table or the fallback no-data message.
func printCycleTime(phases []services.PhaseTime) error {
	if len(phases) == 0 {
		fmt.Printf("\n  No session data available (install E13 for cycle-time tracking)\n")
		return nil
	}

	fmt.Printf("\nCycle Time by Phase\n")
	cycleHeaders := []string{"PHASE", "AVG DAYS"}
	cycleRows := make([][]string, 0, len(phases))
	for _, p := range phases {
		cycleRows = append(cycleRows, []string{p.Phase, fmt.Sprintf("%.1f", p.AverageDays)})
	}
	cli.OutputTable(cycleHeaders, cycleRows)
	return nil
}

// printSizeDistribution prints the sprint size distribution table if present.
func printSizeDistribution(bands []services.SizeBand) error {
	if len(bands) == 0 {
		return nil
	}

	fmt.Printf("\nSize Distribution\n")
	sizeHeaders := []string{"SIZE", "COUNT"}
	sizeRows := make([][]string, 0, len(bands))
	for _, b := range bands {
		sizeRows = append(sizeRows, []string{b.Label, fmt.Sprintf("%d", b.Count)})
	}
	cli.OutputTable(sizeHeaders, sizeRows)
	return nil
}

// printCarryover prints the carryover entity list if present.
func printCarryover(entities []services.CarryoverEntity) error {
	if len(entities) == 0 {
		return nil
	}

	fmt.Printf("\nCarryover Entities (%d)\n", len(entities))
	for _, e := range entities {
		sizeStr := "unsized"
		if e.Size != nil {
			sizeStr = fmt.Sprintf("size=%d", *e.Size)
		}
		fmt.Printf("  %s (%s, %s)\n", e.Key, e.EntityType, sizeStr)
	}
	return nil
}
