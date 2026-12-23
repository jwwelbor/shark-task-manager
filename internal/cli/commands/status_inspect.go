package commands

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runStatusTransitions implements the `shark status transitions <key>` command.
func runStatusTransitions(cmd *cobra.Command, args []string) error {
	// Step 1: Parse arguments
	entityType, key, err := ParseGetArgs(args)
	if err != nil {
		return fmt.Errorf("invalid key format: %w", err)
	}

	if !hasStatusServiceOverride(entityType) {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Step 2: Get current status info
	info, err := dispatchNextStatus(ctx, entityType, key)
	if err != nil {
		return handleStatusTransitionError("get", entityType, key, err)
	}

	// Step 3: Build result (read-only, never transitioned)
	result := buildNextStatusResult(entityType, info)
	result.Transitioned = false
	result.Message = noTransitionMessage(displayEntityTypeName(entityType), info)

	// Step 4: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	printStatusTransitions(entityType, info, result)
	return nil
}

// printStatusTransitions prints the human form of `status transitions`.
func printStatusTransitions(entityType string, info *services.NextStatusInfo, result *EntityNextStatusResult) {
	printStatusHeader(displayEntityTypeName(entityType), info)

	if info.IsTerminal {
		fmt.Println()
		cli.Warning("Terminal status - no transitions available")
		return
	}

	if len(info.AvailableTransitions) == 0 {
		fmt.Println()
		cli.Warning("No valid transitions from current status")
		return
	}

	fmt.Println()
	fmt.Println("Available transitions:")
	printEntityTransitions(result.AvailableTransitions)
	fmt.Println()
	fmt.Printf("Use 'shark status set %s <status>' or 'shark status advance %s' to transition\n", info.EntityKey, info.EntityKey)
}

// runStatusHistory implements the `shark status history <key>` command.
func runStatusHistory(cmd *cobra.Command, args []string) error {
	// Step 1: Parse arguments
	entityType, key, err := ParseGetArgs(args)
	if err != nil {
		return fmt.Errorf("invalid key format: %w", err)
	}

	if err := initCommandDB(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Step 2: Normalize entity type (ADR-1: change_card -> change)
	if entityType == "change_card" {
		entityType = "change"
	}

	limit, _ := cmd.Flags().GetInt("limit")

	// Step 3: Get history via EntityHistoryService
	svc := cli.GetEntityHistoryService()
	history, err := svc.GetHistory(ctx, models.EntityType(entityType), key)
	if err != nil {
		return classifyStatusHistoryError(entityType, key, err)
	}

	// Step 4: Apply limit (keep most recent entries; history is ordered DESC)
	if limit > 0 && len(history) > limit {
		history = history[:limit]
	}

	entries := toStatusHistoryEntries(history)
	result := &StatusHistoryResult{
		EntityType: entityType,
		EntityKey:  key,
		History:    entries,
		Total:      len(entries),
	}

	// Step 5: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}
	if len(entries) == 0 {
		cli.Info(fmt.Sprintf("No status history found for %s %s", displayEntityTypeName(entityType), key))
		return nil
	}
	printStatusHistory(entityType, key, entries)
	return nil
}

func classifyStatusHistoryError(entityType, key string, err error) error {
	if isSystemOrTimeoutError(err) {
		return silentCLIError(2, fmt.Sprintf("Error: %v", err), err)
	}
	if strings.Contains(err.Error(), "not found") {
		return silentCLIError(1, fmt.Sprintf("%s %s not found", displayEntityTypeName(entityType), key), err)
	}
	return fmt.Errorf("failed to get status history: %w", err)
}

// toStatusHistoryEntries maps history records to their output form.
func toStatusHistoryEntries(history []*models.EntityHistory) []StatusHistoryEntry {
	entries := make([]StatusHistoryEntry, 0, len(history))
	for _, h := range history {
		entry := StatusHistoryEntry{
			Timestamp: h.ChangedAt.Format(time.RFC3339),
			NewStatus: h.ToStatus,
		}
		if h.FromStatus != nil {
			entry.OldStatus = *h.FromStatus
		}
		if h.ChangedBy != nil {
			entry.Agent = *h.ChangedBy
		}
		if h.Notes != nil {
			entry.Notes = *h.Notes
		}
		entries = append(entries, entry)
	}
	return entries
}

// printStatusHistory prints history entries as a table.
func printStatusHistory(entityType, key string, entries []StatusHistoryEntry) {
	fmt.Printf("\nStatus History for %s %s (%d entries)\n", displayEntityTypeName(entityType), key, len(entries))
	fmt.Println(strings.Repeat("-", 80))

	headers := []string{"Timestamp", "Old Status", "New Status", "Agent", "Notes"}
	const notesColIdx = 4

	notesText := make([]string, 0, len(entries))
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		oldStatus := e.OldStatus
		if oldStatus == "" {
			oldStatus = "(initial)"
		}
		notesText = append(notesText, formatHistoryNotesForDisplay(e.Notes))
		rows = append(rows, []string{
			e.Timestamp,
			oldStatus,
			e.NewStatus,
			e.Agent,
			"",
		})
	}

	notesMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, notesColIdx)
	for i := range rows {
		rows[i][notesColIdx] = truncateToWidth(notesText[i], notesMax)
	}

	cli.OutputTable(headers, rows)
}

// formatHistoryNotesForDisplay returns the notes string for human-readable table output.
// If the notes start with the "auto_reopen:" prefix, a bracketed "[auto-reopen]" label
// is appended so operators can visually distinguish automated cascade-reopens from
// manually authored notes.  The raw notes value stored in JSON output is unchanged.
func formatHistoryNotesForDisplay(notes string) string {
	if strings.HasPrefix(notes, "auto_reopen:") {
		return notes + " [auto-reopen]"
	}
	return notes
}
