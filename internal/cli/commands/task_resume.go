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

// taskResumeCmd provides comprehensive context for resuming a task
var taskResumeCmd = &cobra.Command{
	Use:   "resume <task-key>",
	Short: "Get comprehensive context for resuming a task",
	Long: `Get all context needed to resume work on a task in a single command.

This includes:
  - Task details (title, description, status, priority, dependencies)
  - Context data (progress, decisions, questions, blockers)
  - Task notes (chronologically ordered)
  - Completion metadata (if task is completed)
  - Work sessions (all sessions with durations and outcomes)

Examples:
  shark task resume T-E10-F05-001
  shark task resume T-E10-F05-001 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runTaskResume,
}

func init() {
	taskCmd.AddCommand(taskResumeCmd)
}

// ResumeContext aggregates all context needed to resume a task.
// This is the CLI-layer view backed by services.TaskResumeContext.
type ResumeContext struct {
	Task           *models.Task                 `json:"task"`
	ContextData    *models.ContextData          `json:"context_data,omitempty"`
	Notes          []*models.EntityNote         `json:"notes,omitempty"`
	WorkSessions   []*models.WorkSession        `json:"work_sessions,omitempty"`
	SessionStats   *services.ResumeSessionStats `json:"session_stats,omitempty"`
	ActiveSession  *models.WorkSession          `json:"active_session,omitempty"`
	Dependencies   []string                     `json:"dependencies,omitempty"`
	CompletionMeta *models.CompletionMetadata   `json:"completion_metadata,omitempty"`
}

type resumeCommandServicer interface {
	GetTaskResume(ctx context.Context, taskKey string) (*services.TaskResumeContext, error)
}

var resumeSvcOverride resumeCommandServicer

// runTaskResume retrieves and displays comprehensive task context
func runTaskResume(cmd *cobra.Command, args []string) error {
	taskKey := args[0]

	cmdCtx := commandContext(cmd)

	// Get resume service
	var svc resumeCommandServicer
	if resumeSvcOverride != nil {
		svc = resumeSvcOverride
	} else {
		if err := initCommandDB(); err != nil {
			return err
		}
		realSvc, err := cli.GetResumeService(cmdCtx)
		if err != nil {
			return cli.NewExitError(2, fmt.Errorf("failed to get resume service: %w", err))
		}
		svc = realSvc
	}

	// Get comprehensive task context from service
	taskResume, err := svc.GetTaskResume(cmdCtx, taskKey)
	if err != nil {
		return classifyCommandError(err, "task", taskKey)
	}

	// Map service DTO to CLI-layer struct for output
	resumeCtx := &ResumeContext{
		Task:           taskResume.Task,
		ContextData:    taskResume.ContextData,
		Notes:          taskResume.Notes,
		WorkSessions:   taskResume.WorkSessions,
		SessionStats:   taskResume.SessionStats,
		ActiveSession:  taskResume.ActiveSession,
		Dependencies:   taskResume.Dependencies,
		CompletionMeta: taskResume.CompletionMeta,
	}

	// Output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(resumeCtx)
	}

	printResumeContext(resumeCtx)
	return nil
}

// printResumeContext prints human-readable resume context
func printResumeContext(ctx *ResumeContext) {
	fmt.Printf("═══════════════════════════════════════════════════════════════\n")
	fmt.Printf("Task Resume Context: %s\n", ctx.Task.Key)
	fmt.Printf("═══════════════════════════════════════════════════════════════\n\n")
	printResumeOverview(ctx)
	printResumeContextSections(ctx.ContextData)
	printResumeWorkSessions(ctx)
	printResumeNotes(ctx.Notes)
	printResumeCompletionMeta(ctx.CompletionMeta)
	printResumeNextSteps(ctx)
}

func printResumeOverview(ctx *ResumeContext) {
	fmt.Printf("┌─ TASK OVERVIEW ─────────────────────────────────────────────\n")
	fmt.Printf("│ Title:    %s\n", ctx.Task.Title)
	fmt.Printf("│ Status:   %s\n", ctx.Task.Status)
	fmt.Printf("│ Priority: %d/10\n", ctx.Task.Priority)
	if ctx.Task.AgentType != nil {
		fmt.Printf("│ Agent:    %s\n", *ctx.Task.AgentType)
	}
	if ctx.Task.Description != nil && *ctx.Task.Description != "" {
		fmt.Printf("│\n│ Description:\n")
		for _, line := range strings.Split(*ctx.Task.Description, "\n") {
			fmt.Printf("│   %s\n", line)
		}
	}
	if len(ctx.Dependencies) > 0 {
		fmt.Printf("│\n│ Dependencies:\n")
		for _, dep := range ctx.Dependencies {
			if dep != "" {
				fmt.Printf("│   - %s\n", dep)
			}
		}
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeContextSections(data *models.ContextData) {
	if data == nil {
		return
	}
	printResumeProgress(data.Progress)
	printResumeOpenQuestions(data.OpenQuestions)
	printResumeBlockers(data.Blockers)
	printResumeDecisions(data.ImplementationDecisions)
}

func printResumeProgress(progress *models.ProgressContext) {
	if progress == nil {
		return
	}
	fmt.Printf("┌─ PROGRESS ──────────────────────────────────────────────────\n")
	if progress.CurrentStep != nil {
		fmt.Printf("│ ➤ CURRENT: %s\n│\n", *progress.CurrentStep)
	}
	if len(progress.CompletedSteps) > 0 {
		fmt.Printf("│ ✓ COMPLETED:\n")
		for _, step := range progress.CompletedSteps {
			fmt.Printf("│   • %s\n", step)
		}
		fmt.Printf("│\n")
	}
	if len(progress.RemainingSteps) > 0 {
		fmt.Printf("│ ☐ REMAINING:\n")
		for _, step := range progress.RemainingSteps {
			fmt.Printf("│   • %s\n", step)
		}
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeOpenQuestions(questions []string) {
	if len(questions) == 0 {
		return
	}
	fmt.Printf("┌─ ⚠ OPEN QUESTIONS ⚠ ───────────────────────────────────────\n")
	for i, q := range questions {
		fmt.Printf("│ %d. %s\n", i+1, q)
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeBlockers(blockers []models.BlockerContext) {
	if len(blockers) == 0 {
		return
	}
	fmt.Printf("┌─ 🚧 BLOCKERS 🚧 ────────────────────────────────────────────\n")
	for _, b := range blockers {
		fmt.Printf("│ • %s\n", b.Description)
		fmt.Printf("│   Type: %s | Since: %s\n", b.BlockerType, b.BlockedSince.Format("2006-01-02 15:04"))
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeDecisions(decisions map[string]string) {
	if len(decisions) == 0 {
		return
	}
	fmt.Printf("┌─ IMPLEMENTATION DECISIONS ──────────────────────────────────\n")
	for key, value := range decisions {
		fmt.Printf("│ %s:\n│   %s\n", key, value)
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeWorkSessions(ctx *ResumeContext) {
	if len(ctx.WorkSessions) == 0 {
		return
	}
	fmt.Printf("┌─ WORK SESSIONS ─────────────────────────────────────────────\n")
	fmt.Printf("│ Total Sessions: %d\n", len(ctx.WorkSessions))
	printResumeSessionStats(ctx.SessionStats)
	if ctx.ActiveSession != nil {
		fmt.Printf("│\n│ ⏱ ACTIVE SESSION:\n")
		fmt.Printf("│   Started: %s\n", ctx.ActiveSession.StartedAt.Format("2006-01-02 15:04"))
		fmt.Printf("│   Duration: %s\n", formatDuration(ctx.ActiveSession.Duration()))
	}
	fmt.Printf("│\n│ Session History:\n")
	printResumeSessionHistory(ctx.WorkSessions)
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeSessionStats(stats *services.ResumeSessionStats) {
	if stats == nil {
		return
	}
	fmt.Printf("│ Total Time:     %s\n", formatDuration(stats.TotalDuration))
	if stats.AverageDuration > 0 {
		fmt.Printf("│ Average:        %s\n", formatDuration(stats.AverageDuration))
	}
}

func printResumeSessionHistory(sessions []*models.WorkSession) {
	for i, session := range sessions {
		if i >= 5 {
			fmt.Printf("│   ... (%d more sessions)\n", len(sessions)-5)
			return
		}
		startTime := session.StartedAt.Format("01/02 15:04")
		if session.EndedAt.Valid {
			outcome := "unknown"
			if session.Outcome != nil {
				outcome = string(*session.Outcome)
			}
			fmt.Printf("│   %d. %s - %s (%s) → %s\n", i+1, startTime, session.EndedAt.Time.Format("15:04"), formatDuration(session.Duration()), outcome)
		} else {
			fmt.Printf("│   %d. %s - active (%s)\n", i+1, startTime, formatDuration(session.Duration()))
		}
		if session.SessionNotes != nil && *session.SessionNotes != "" {
			fmt.Printf("│      Note: %s\n", *session.SessionNotes)
		}
	}
}

func printResumeNotes(notes []*models.EntityNote) {
	if len(notes) == 0 {
		return
	}
	fmt.Printf("┌─ RECENT NOTES ──────────────────────────────────────────────\n")
	start := 0
	if len(notes) > 5 {
		start = len(notes) - 5
		fmt.Printf("│ Showing last 5 of %d notes\n│\n", len(notes))
	}
	for i := start; i < len(notes); i++ {
		printResumeNoteEntry(notes[i], i < len(notes)-1)
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeNoteEntry(note *models.EntityNote, addBlankLine bool) {
	author := "unknown"
	if note.CreatedBy != nil {
		author = *note.CreatedBy
	}
	fmt.Printf("│ [%s] %s (%s):\n", note.CreatedAt.Format("2006-01-02 15:04"), note.NoteType, author)
	for _, line := range strings.Split(note.Content, "\n") {
		if line != "" {
			fmt.Printf("│   %s\n", line)
		}
	}
	if addBlankLine {
		fmt.Printf("│\n")
	}
}

func printResumeCompletionMeta(meta *models.CompletionMetadata) {
	if meta == nil {
		return
	}
	fmt.Printf("┌─ COMPLETION DETAILS ────────────────────────────────────────\n")
	if meta.CompletedBy != nil {
		fmt.Printf("│ Completed By: %s\n", *meta.CompletedBy)
	}
	fmt.Printf("│ Tests Passed: %t\n", meta.TestsPassed)
	fmt.Printf("│ Verification: %s\n", meta.VerificationStatus)
	if meta.TimeSpentMinutes != nil {
		fmt.Printf("│ Time Spent:   %d minutes\n", *meta.TimeSpentMinutes)
	}
	if len(meta.FilesChanged) > 0 {
		fmt.Printf("│ Files Changed: %d\n", len(meta.FilesChanged))
	}
	if meta.CompletionNotes != nil && *meta.CompletionNotes != "" {
		fmt.Printf("│\n│ Notes:\n│   %s\n", *meta.CompletionNotes)
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeNextSteps(ctx *ResumeContext) {
	fmt.Printf("┌─ NEXT STEPS ────────────────────────────────────────────────\n")
	if ctx.ContextData != nil && ctx.ContextData.Progress != nil {
		printResumeProgressNextSteps(ctx.ContextData.Progress)
	} else {
		printResumeStatusNextSteps(ctx.Task)
	}
	fmt.Printf("└─────────────────────────────────────────────────────────────\n\n")
}

func printResumeProgressNextSteps(progress *models.ProgressContext) {
	if progress.CurrentStep != nil {
		fmt.Printf("│ Continue: %s\n", *progress.CurrentStep)
	}
	if len(progress.RemainingSteps) == 0 {
		return
	}
	fmt.Printf("│ Then:\n")
	for i, step := range progress.RemainingSteps {
		if i == 3 {
			fmt.Printf("│   ... and %d more steps\n", len(progress.RemainingSteps)-3)
			return
		}
		fmt.Printf("│   %d. %s\n", i+1, step)
	}
}

func printResumeStatusNextSteps(task *models.Task) {
	switch task.Status {
	case models.TaskStatus("todo"):
		fmt.Printf("│ Run: shark task next-status %s\n", task.Key)
	case models.TaskStatus("in_progress"):
		fmt.Printf("│ Continue implementation\n")
		fmt.Printf("│ When done: shark task next-status %s\n", task.Key)
	case models.TaskStatus("ready_for_review"):
		fmt.Printf("│ Awaiting review\n│ To approve: shark task next-status %s\n", task.Key)
	case models.TaskStatus("completed"):
		fmt.Printf("│ Task completed\n")
	case models.TaskStatus("blocked"):
		fmt.Printf("│ Resolve blocker, then: shark task unblock %s\n", task.Key)
	}
}

// formatDuration formats a duration in a human-readable way
func formatDuration(d time.Duration) string {
	if d == 0 {
		return "0s"
	}

	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60

	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, minutes)
	} else if minutes > 0 {
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	}
	return fmt.Sprintf("%ds", seconds)
}
