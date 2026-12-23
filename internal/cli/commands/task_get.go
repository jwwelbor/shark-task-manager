package commands

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runTaskGet displays details for a single task with full rich output.
func runTaskGet(cmd *cobra.Command, args []string) error {
	if taskGetSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	taskKey, err := NormalizeTaskKey(args[0])
	if err != nil {
		return fmt.Errorf("invalid task key: %w", err)
	}

	// Use GetTaskWithTags for tag enrichment (REQ-F-014, REQ-F-015).
	// getTaskGetService() returns the test override when set, else the real accessor.
	svc := getTaskGetService()
	task, tags, err := svc.GetTaskWithTags(ctx, taskKey)
	if err != nil {
		return err
	}

	// Gather related data via single-query view (errors are non-fatal).
	displayData, _ := svc.GetTaskDisplayData(ctx, task)
	if displayData == nil {
		displayData = &services.TaskDisplayData{}
	}
	action := taskGetResolveAction(ctx, task)
	transitions := taskGetTransitions(string(task.Status))
	contextData, _ := taskGetContext(ctx, taskKey)
	return renderTaskGet(task, tags, displayData, action, transitions, contextData)

}

func renderTaskGet(task *models.Task, tags []string, data *services.TaskDisplayData, action *config.PopulatedAction, transitions []string, contextData *models.ContextData) error {
	if cli.GlobalConfig.JSON {
		result := buildTaskGetJSON(task, data.Dependencies, data.BlockedBy, data.Blocks, data.Relationships, data.RelatedDocs, transitions, action, data.Notes, contextData)
		if tags == nil {
			tags = []string{}
		}
		result["tags"] = tags
		return cli.OutputJSON(result)
	}
	basic := buildTaskBasicInfo(task, data.Dependencies, data.BlockedBy, data.Blocks)
	RenderEntity(EntityDisplayOptions{
		EntityType: "task", Key: task.Key, Status: string(task.Status),
		BasicInfo: appendTagsToBasicInfo(basic, tags), ValidTransitions: transitions,
		OrchestratorAction: action, RelatedDocs: data.RelatedDocs, Notes: data.Notes, ContextData: contextData,
	})
	return nil
}

// buildTaskBasicInfo assembles the key-value info table for task display.
func buildTaskBasicInfo(task *models.Task, deps []*models.Task, blockedBy, blocks []services.RelationshipWithTask) [][]string {
	var info [][]string

	info = append(info, []string{"Title", task.Title})
	info = append(info, []string{"Status", string(task.Status)})

	if agent := derefString(task.AgentType); agent != "" {
		info = append(info, []string{"Agent", agent})
	}
	if task.Priority > 0 {
		info = append(info, []string{"Priority", fmt.Sprintf("%d", task.Priority)})
	}
	if task.ExecutionOrder != nil && *task.ExecutionOrder > 0 {
		info = append(info, []string{"Execution Order", fmt.Sprintf("%d", *task.ExecutionOrder)})
	}
	// E07-F42 REQ-F-006: human display uses "<label> (<num>)" or omits the row entirely.
	if task.Size != nil {
		info = append(info, []string{"Size", formatSize(task.Size)})
	}
	if fp := derefString(task.FilePath); fp != "" {
		info = append(info, []string{"File", fp})
	}
	if desc := derefString(task.Description); desc != "" {
		info = append(info, []string{"Description", desc})
	}
	if reason := derefString(task.BlockedReason); reason != "" {
		info = append(info, []string{"Blocked Reason", reason})
	}

	return appendTaskRelations(appendTaskTimestamps(info, task), deps, blockedBy, blocks)
}

func appendTaskTimestamps(info [][]string, task *models.Task) [][]string {
	info = append(info, []string{"Created", task.CreatedAt.Format(time.RFC3339)})
	if task.StartedAt.Valid {
		info = append(info, []string{"Started", task.StartedAt.Time.Format(time.RFC3339)})
	}
	if task.CompletedAt.Valid {
		info = append(info, []string{"Completed", task.CompletedAt.Time.Format(time.RFC3339)})
	}
	if task.BlockedAt.Valid {
		info = append(info, []string{"Blocked At", task.BlockedAt.Time.Format(time.RFC3339)})
	}

	return info
}

func appendTaskRelations(info [][]string, deps []*models.Task, blockedBy, blocks []services.RelationshipWithTask) [][]string {

	for _, dep := range deps {
		info = append(info, []string{"Depends On", fmt.Sprintf("%s (%s)", dep.Key, string(dep.Status))})
	}
	for _, rel := range blockedBy {
		info = append(info, []string{"Blocked By", fmt.Sprintf("%s (%s)", rel.TaskKey, rel.TaskStatus)})
	}
	for _, rel := range blocks {
		info = append(info, []string{"Blocks", fmt.Sprintf("%s (%s)", rel.TaskKey, rel.TaskStatus)})
	}

	return info
}
