package commands

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/spf13/cobra"
)

// taskTimelineCmd shows task timeline — task-specific, not consolidated.
var taskTimelineCmd = &cobra.Command{
	Use:   "timeline <task-key>",
	Short: "Show task timeline with status changes and notes",
	Long: `Show a unified chronological timeline of status changes and notes for a task.

This command interleaves task status changes from entity_history with notes from entity_notes
to provide a complete history of what happened on the task.

Examples:
  shark task timeline T-E10-F01-001       Show timeline
  shark task timeline T-E10-F01-001 --json  Output as JSON`,
	Args: cobra.ExactArgs(1),
	RunE: runTaskTimeline,
}

// TimelineEvent represents a unified timeline event (status change, note, or rejection)
type TimelineEvent struct {
	Timestamp      time.Time `json:"timestamp"`
	EventType      string    `json:"event_type"` // "status", "rejection", or note type
	Content        string    `json:"content"`
	Actor          string    `json:"actor,omitempty"`
	Reason         string    `json:"reason,omitempty"`          // For rejection events
	ReasonDocument *string   `json:"reason_document,omitempty"` // Document path for rejection
}

func runTaskTimeline(cmd *cobra.Command, args []string) error {
	taskKey := args[0]
	taskSvc := cli.GetTaskServiceWithDocs()

	task, err := taskSvc.GetTask(cmd.Context(), taskKey)
	if err != nil {
		return fmt.Errorf("task %s not found", taskKey)
	}
	histories, err := taskSvc.GetTaskHistory(cmd.Context(), taskKey)
	if err != nil {
		return fmt.Errorf("failed to get task history: %w", err)
	}

	timeline := buildTimelineEventsFromHistory(task.CreatedAt, histories)
	timeline = appendTimelineNotes(cmd.Context(), taskKey, timeline)
	sort.SliceStable(timeline, func(i, j int) bool {
		return timeline[i].Timestamp.Before(timeline[j].Timestamp)
	})

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(timeline)
	}
	printTimeline(taskKey, task.Title, timeline)
	return nil
}

func buildTimelineEventsFromHistory(createdAt time.Time, histories []*models.TaskHistory) []TimelineEvent {
	timeline := []TimelineEvent{{Timestamp: createdAt, EventType: "status", Content: "Created"}}
	for _, history := range histories {
		timeline = append(timeline, timelineEventFromHistory(history))
	}
	return timeline
}

func timelineEventFromHistory(history *models.TaskHistory) TimelineEvent {
	oldStatus, agent := derefString(history.OldStatus), derefString(history.Agent)
	if history.RejectionReason != nil {
		return TimelineEvent{
			Timestamp: history.Timestamp,
			EventType: "rejection",
			Content:   formatRejectionContent(agent, oldStatus, history.NewStatus),
			Actor:     agent,
			Reason:    truncateRunes(*history.RejectionReason, 77),
		}
	}
	content := fmt.Sprintf("Status: → %s", history.NewStatus)
	if oldStatus != "" {
		content = fmt.Sprintf("Status: %s → %s", oldStatus, history.NewStatus)
	}
	return TimelineEvent{Timestamp: history.Timestamp, EventType: "status", Content: content, Actor: agent}
}

func formatRejectionContent(agent, oldStatus, newStatus string) string {
	if oldStatus != "" && newStatus != "" {
		return fmt.Sprintf("⚠️ Rejected by %s: %s → %s", agent, oldStatus, newStatus)
	}
	if agent != "" {
		return fmt.Sprintf("⚠️ Rejected by %s", agent)
	}
	return "⚠️ Rejected"
}

func appendTimelineNotes(ctx context.Context, taskKey string, timeline []TimelineEvent) []TimelineEvent {
	noteSvc, err := cli.GetNoteService(ctx)
	if err != nil {
		cli.Warning(fmt.Sprintf("Failed to get note service: %v", err))
		return timeline
	}
	notes, err := noteSvc.ListNotes(ctx, models.EntityTypeTask, taskKey, nil)
	if err != nil {
		cli.Warning(fmt.Sprintf("Failed to get notes: %v", err))
		return timeline
	}
	for _, note := range notes {
		timeline = append(timeline, TimelineEvent{
			Timestamp: note.CreatedAt,
			EventType: string(note.NoteType),
			Content:   truncateRunes(note.Content, 77),
			Actor:     derefString(note.CreatedBy),
		})
	}
	return timeline
}

func printTimeline(taskKey, title string, timeline []TimelineEvent) {
	fmt.Printf("Task %s: %s\n\n", taskKey, title)
	fmt.Println("Timeline:")
	for _, event := range timeline {
		printTimelineEvent(event)
	}
}

func printTimelineEvent(event TimelineEvent) {
	actor := ""
	if event.Actor != "" {
		actor = fmt.Sprintf(" (%s)", event.Actor)
	}
	ts := event.Timestamp.Format("2006-01-02 15:04")
	switch event.EventType {
	case "status":
		fmt.Printf("  %s  %s%s\n", ts, event.Content, actor)
	case "rejection":
		fmt.Printf("  %s  %s%s\n", ts, event.Content, actor)
		if event.Reason != "" {
			fmt.Printf("        Reason: %s\n", event.Reason)
		}
		if event.ReasonDocument != nil && *event.ReasonDocument != "" {
			fmt.Printf("        📄 %s\n", *event.ReasonDocument)
		}
	default:
		fmt.Printf("  %s  [%s] %s%s\n", ts, strings.ToUpper(event.EventType), event.Content, actor)
	}
}

func init() {
	// Use generic note commands for add and list
	taskCmd.AddCommand(makeNoteCmd("task"))
	taskCmd.AddCommand(makeNotesCmd("task"))

	// Task-specific timeline command
	taskCmd.AddCommand(taskTimelineCmd)
}
