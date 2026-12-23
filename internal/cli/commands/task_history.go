package commands

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/formatters"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
)

var taskHistoryFormat string

// taskHistoryCmd shows the history of a task
var taskHistoryCmd = &cobra.Command{
	Use:   "history <task-key>",
	Short: "Show task history",
	Long: `Display the complete lifecycle history of a task showing all status transitions.

Shows all status changes with timestamps, agents, and notes in chronological order.

Examples:
  shark task history T-E04-F01-001
  shark task history T-E04-F01-001 --json
  shark task history T-E04-F01-001 --format=csv
  shark task history T-E04-F01-001 --format=json`,
	Args: cobra.ExactArgs(1),
	RunE: runTaskHistory,
}

// HistoryOutput represents the JSON output structure for task history
type HistoryOutput struct {
	TaskKey string         `json:"task_key"`
	History []HistoryEntry `json:"history"`
}

// HistoryEntry represents a single history record in the output
type HistoryEntry struct {
	Timestamp       string  `json:"timestamp"`
	RelativeAge     string  `json:"relative_age"`
	OldStatus       *string `json:"old_status,omitempty"`
	NewStatus       string  `json:"new_status"`
	Agent           *string `json:"agent,omitempty"`
	Notes           *string `json:"notes,omitempty"`
	RejectionReason *string `json:"rejection_reason,omitempty"`
	Forced          bool    `json:"forced,omitempty"`
}

func runTaskHistory(cmd *cobra.Command, args []string) error {
	// Step 1: Parse arguments
	taskKey, err := NormalizeTaskKey(args[0])
	if err != nil {
		return fmt.Errorf("invalid task key: %w", err)
	}

	// Step 2: Call service
	svc := cli.GetTaskServiceWithHistory()
	histories, err := svc.GetTaskHistory(cmd.Context(), taskKey)
	if err != nil {
		return err
	}

	// Check if task exists (empty history could mean no task or no transitions)
	if len(histories) == 0 {
		// Verify task exists by calling GetTask
		_, err := svc.GetTask(cmd.Context(), taskKey)
		if err != nil {
			return fmt.Errorf("task not found: %s", taskKey)
		}

		// Task exists but has no history
		if cli.GlobalConfig.JSON {
			output := HistoryOutput{
				TaskKey: taskKey,
				History: []HistoryEntry{},
			}
			return cli.OutputJSON(output)
		}

		cli.Info("No history found for task %s", taskKey)
		return nil
	}

	// Step 3: Format output based on --format flag or --json flag
	switch taskHistoryFormat {
	case "csv":
		return outputHistoryCSV(taskKey, histories)
	case "json":
		return outputHistoryJSONExport(taskKey, histories)
	case "":
		// Default behavior: use --json flag or table
		if cli.GlobalConfig.JSON {
			return outputHistoryJSON(taskKey, histories)
		}
		return outputHistoryTable(taskKey, histories)
	default:
		return fmt.Errorf("unsupported format: %s (supported formats: csv, json)", taskHistoryFormat)
	}
}

func outputHistoryJSON(taskKey string, histories []*models.TaskHistory) error {
	entries := make([]HistoryEntry, len(histories))

	for i, h := range histories {
		entries[i] = HistoryEntry{
			Timestamp:       h.Timestamp.Format("2006-01-02T15:04:05Z07:00"),
			RelativeAge:     utils.FormatRelativeTime(h.Timestamp),
			OldStatus:       h.OldStatus,
			NewStatus:       h.NewStatus,
			Agent:           h.Agent,
			Notes:           h.Notes,
			RejectionReason: h.RejectionReason,
			Forced:          h.Forced,
		}
	}

	output := HistoryOutput{
		TaskKey: taskKey,
		History: entries,
	}

	return cli.OutputJSON(output)
}

func outputHistoryTable(taskKey string, histories []*models.TaskHistory) error {
	cli.Title(fmt.Sprintf("Task History: %s", taskKey))
	fmt.Println()
	for i, h := range histories {
		printHistoryEntry(i, len(histories), h)
	}
	fmt.Println(pterm.LightCyan("└─"))
	fmt.Println()
	return nil
}

func printHistoryEntry(i, total int, h *models.TaskHistory) {
	marker := "├─"
	if i == 0 {
		marker = "┌─"
	}
	statusLine := fmt.Sprintf("created as %s", formatStatus(h.NewStatus))
	if h.OldStatus != nil {
		statusLine = fmt.Sprintf("%s → %s", formatStatus(*h.OldStatus), formatStatus(h.NewStatus))
	}
	fmt.Printf("%s %s %s (%s)\n",
		pterm.LightCyan(marker),
		pterm.LightCyan(h.Timestamp.Format("2006-01-02 15:04:05")),
		statusLine,
		pterm.Gray(utils.FormatRelativeTime(h.Timestamp)))
	printHistoryEntryDetails(h)
	if i < total-1 {
		fmt.Println(pterm.LightCyan("│"))
	}
}

func printHistoryEntryDetails(h *models.TaskHistory) {
	prefix := pterm.LightCyan("│  ")
	if h.Agent != nil && *h.Agent != "" {
		fmt.Printf(prefix+"Agent: %s\n", pterm.LightYellow(*h.Agent))
	}
	if h.Forced {
		fmt.Printf(prefix+"Forced: %s\n", pterm.LightRed("true"))
	}
	if h.RejectionReason != nil && *h.RejectionReason != "" {
		fmt.Printf(prefix+"Rejection: %s\n", pterm.LightRed(*h.RejectionReason))
	}
	if h.Notes != nil && *h.Notes != "" {
		fmt.Printf(prefix+"Notes: %s\n", *h.Notes)
	}
}

// formatStatus formats a status string with color
func formatStatus(status string) string {
	switch status {
	case "todo":
		return pterm.LightBlue(status)
	case "in_progress":
		return pterm.LightYellow(status)
	case "ready_for_review":
		return pterm.LightMagenta(status)
	case "completed":
		return pterm.LightGreen(status)
	case "blocked":
		return pterm.LightRed(status)
	default:
		return status
	}
}

func outputHistoryCSV(taskKey string, histories []*models.TaskHistory) error {
	// Convert to export records
	records := formatters.ConvertToExportRecords(histories, taskKey)

	// Format as CSV
	csv, err := formatters.FormatHistoryCSV(records)
	if err != nil {
		return fmt.Errorf("failed to format history as CSV: %w", err)
	}

	fmt.Print(csv)
	return nil
}

func outputHistoryJSONExport(taskKey string, histories []*models.TaskHistory) error {
	// Convert to export records
	records := formatters.ConvertToExportRecords(histories, taskKey)

	// Format as JSON
	jsonStr, err := formatters.FormatHistoryJSON(records)
	if err != nil {
		return fmt.Errorf("failed to format history as JSON: %w", err)
	}

	fmt.Println(jsonStr)
	return nil
}

func init() {
	// Register history command
	taskHistoryCmd.Flags().StringVar(&taskHistoryFormat, "format", "", "Output format (csv, json)")
	taskCmd.AddCommand(taskHistoryCmd)
}
