package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

type ideaConvertIdeaServicer interface {
	GetIdea(ctx context.Context, key string) (*models.Idea, error)
	ConvertIdea(ctx context.Context, ideaKey, convertedToType, convertedToKey string) error
}

type ideaConvertEpicServicer interface {
	CreateEpic(ctx context.Context, input services.CreateEpicInput) (*models.Epic, error)
}

type ideaConvertFeatureServicer interface {
	CreateFeature(ctx context.Context, input services.CreateFeatureInput) (*models.Feature, error)
}

type ideaConvertTaskServicer interface {
	CreateTask(ctx context.Context, input services.CreateTaskInput) (*models.Task, bool, error)
}

var (
	ideaConvertIdeaSvcOverride    ideaConvertIdeaServicer
	ideaConvertEpicSvcOverride    ideaConvertEpicServicer
	ideaConvertFeatureSvcOverride ideaConvertFeatureServicer
	ideaConvertTaskSvcOverride    ideaConvertTaskServicer
)

func getIdeaConvertIdeaService() ideaConvertIdeaServicer {
	if ideaConvertIdeaSvcOverride != nil {
		return ideaConvertIdeaSvcOverride
	}
	return cli.GetIdeaService()
}

func getIdeaConvertEpicService() ideaConvertEpicServicer {
	if ideaConvertEpicSvcOverride != nil {
		return ideaConvertEpicSvcOverride
	}
	return cli.GetEpicService()
}

func getIdeaConvertFeatureService() ideaConvertFeatureServicer {
	if ideaConvertFeatureSvcOverride != nil {
		return ideaConvertFeatureSvcOverride
	}
	return cli.GetFeatureService()
}

func getIdeaConvertTaskService() ideaConvertTaskServicer {
	if ideaConvertTaskSvcOverride != nil {
		return ideaConvertTaskSvcOverride
	}
	return cli.GetTaskService()
}

func printIdeaConvertResult(ideaKey, entityType, entityKey string, extra map[string]interface{}) error {
	if cli.GlobalConfig.JSON {
		out := map[string]interface{}{"idea_key": ideaKey, "converted_to": entityKey, "type": entityType}
		for k, v := range extra {
			out[k] = v
		}
		return cli.OutputJSON(out)
	}
	switch entityType {
	case "feature":
		cli.Success(fmt.Sprintf("Idea %s converted to feature %s in epic %s", ideaKey, entityKey, extra["epic"]))
	case "task":
		cli.Success(fmt.Sprintf("Idea %s converted to task %s in %s/%s", ideaKey, entityKey, extra["epic"], extra["feature"]))
	default:
		cli.Success(fmt.Sprintf("Idea %s converted to %s %s", ideaKey, entityType, entityKey))
	}
	return nil
}

func getIdeaDescription(idea *models.Idea) string {
	if idea.Description != nil {
		return *idea.Description
	}
	return ""
}

func runIdeaConvertEpic(cmd *cobra.Command, args []string) error {
	ideaKey := args[0]
	ideaSvc := getIdeaConvertIdeaService()
	idea, err := ideaSvc.GetIdea(cmd.Context(), ideaKey)
	if err != nil {
		return fmt.Errorf("failed to get idea: %w", err)
	}
	epic, err := getIdeaConvertEpicService().CreateEpic(cmd.Context(), services.CreateEpicInput{
		Title: idea.Title, Description: idea.Description, Status: "draft", Priority: "medium",
	})
	if err != nil {
		return fmt.Errorf("failed to create epic: %w", err)
	}
	if err := ideaSvc.ConvertIdea(cmd.Context(), ideaKey, "epic", epic.Key); err != nil {
		return fmt.Errorf("failed to mark idea as converted: %w", err)
	}
	return printIdeaConvertResult(ideaKey, "epic", epic.Key, nil)
}

func runIdeaConvertFeature(cmd *cobra.Command, args []string) error {
	ideaKey := args[0]
	ideaSvc := getIdeaConvertIdeaService()
	idea, err := ideaSvc.GetIdea(cmd.Context(), ideaKey)
	if err != nil {
		return fmt.Errorf("failed to get idea: %w", err)
	}
	feature, err := getIdeaConvertFeatureService().CreateFeature(cmd.Context(), services.CreateFeatureInput{
		EpicKey: ideaConvertEpic, Title: idea.Title, Description: idea.Description, Status: "draft",
	})
	if err != nil {
		return fmt.Errorf("failed to create feature: %w", err)
	}
	if err := ideaSvc.ConvertIdea(cmd.Context(), ideaKey, "feature", feature.Key); err != nil {
		return fmt.Errorf("failed to mark idea as converted: %w", err)
	}
	return printIdeaConvertResult(ideaKey, "feature", feature.Key, map[string]interface{}{"epic": ideaConvertEpic})
}

func runIdeaConvertTask(cmd *cobra.Command, args []string) error {
	ideaKey := args[0]
	ideaSvc := getIdeaConvertIdeaService()
	idea, err := ideaSvc.GetIdea(cmd.Context(), ideaKey)
	if err != nil {
		return fmt.Errorf("failed to get idea: %w", err)
	}
	task, _, err := getIdeaConvertTaskService().CreateTask(cmd.Context(), services.CreateTaskInput{
		EpicKey: ideaConvertEpic, FeatureKey: ideaConvertFeature,
		Title: idea.Title, Description: getIdeaDescription(idea),
	})
	if err != nil {
		return fmt.Errorf("failed to create task: %w", err)
	}
	if err := ideaSvc.ConvertIdea(cmd.Context(), ideaKey, "task", task.Key); err != nil {
		return fmt.Errorf("failed to mark idea as converted: %w", err)
	}
	return printIdeaConvertResult(ideaKey, "task", task.Key, map[string]interface{}{
		"epic": ideaConvertEpic, "feature": ideaConvertFeature,
	})
}

func filterIdeasByPriorityAndStatus(ideas []*models.Idea, priority int, status string) []*models.Idea {
	filtered := make([]*models.Idea, 0, len(ideas))
	for _, idea := range ideas {
		if priority > 0 && (idea.Priority == nil || *idea.Priority != priority) {
			continue
		}
		if status == "" && idea.Status == models.IdeaStatusArchived {
			continue
		}
		filtered = append(filtered, idea)
	}
	return filtered
}

var ideaListHeaders = []string{"Key", "Title", "Status", "Priority", "Created", "Size"}

const ideaListTitleColIdx = 1

func buildIdeaListRows(ideas []*models.Idea) [][]string {
	rows := make([][]string, 0, len(ideas))
	for _, idea := range ideas {
		priority := "-"
		if idea.Priority != nil {
			priority = strconv.Itoa(*idea.Priority)
		}
		rows = append(rows, []string{
			idea.Key, "", string(idea.Status), priority,
			idea.CreatedDate.Format("2006-01-02"), formatSize(idea.Size),
		})
	}
	titleMax := availableTitleWidth(cli.GetConsoleWidth(), ideaListHeaders, rows, ideaListTitleColIdx)
	for i, idea := range ideas {
		rows[i][ideaListTitleColIdx] = truncateToWidth(idea.Title, titleMax)
	}
	return rows
}

func printIdeaList(ideas []*models.Idea) error {
	if len(ideas) == 0 {
		fmt.Println("No ideas found")
		return nil
	}
	cli.OutputTable(ideaListHeaders, buildIdeaListRows(ideas))
	return nil
}

func printIdeaDetailWithTags(idea *models.Idea, tags []string) error {
	fmt.Printf("Idea: %s\nTitle: %s\nStatus: %s\n", idea.Key, idea.Title, idea.Status)
	printOptionalIdeaFields(idea)
	if idea.Status == models.IdeaStatusConverted {
		if idea.ConvertedToType != nil && idea.ConvertedToKey != nil {
			fmt.Printf("\nConverted to: %s %s\n", *idea.ConvertedToType, *idea.ConvertedToKey)
		}
		if idea.ConvertedAt != nil {
			fmt.Printf("Converted at: %s\n", idea.ConvertedAt.Format("2006-01-02 15:04:05"))
		}
	}
	fmt.Printf("Created: %s\nUpdated: %s\n", idea.CreatedDate.Format("2006-01-02 15:04:05"), idea.UpdatedAt.Format("2006-01-02 15:04:05"))
	if tags != nil {
		if len(tags) == 0 {
			fmt.Println("Tags: (none)")
		} else {
			fmt.Printf("Tags: %s\n", strings.Join(tags, ", "))
		}
	}
	return nil
}

func printOptionalIdeaFields(idea *models.Idea) {
	if idea.Description != nil {
		fmt.Printf("Description: %s\n", *idea.Description)
	}
	if idea.Priority != nil {
		fmt.Printf("Priority: %d\n", *idea.Priority)
	}
	if idea.Order != nil {
		fmt.Printf("Order: %d\n", *idea.Order)
	}
	if idea.Notes != nil {
		fmt.Printf("Notes: %s\n", *idea.Notes)
	}
	if idea.RelatedDocs != nil && *idea.RelatedDocs != "" {
		fmt.Printf("Related Docs: %s\n", *idea.RelatedDocs)
	}
	if idea.Dependencies != nil && *idea.Dependencies != "" {
		fmt.Printf("Dependencies: %s\n", *idea.Dependencies)
	}
	if idea.Size != nil {
		fmt.Printf("Size: %s\n", formatSize(idea.Size))
	}
}

func parseCreateIdeaInput(title string) (services.CreateIdeaInput, error) {
	input := services.CreateIdeaInput{Title: title, Status: ideaStatus, Tags: ideaCreateTags}
	if ideaDescription != "" {
		input.Description = &ideaDescription
	}
	if ideaPriority > 0 {
		input.Priority = &ideaPriority
	}
	if ideaOrder > 0 {
		input.Order = &ideaOrder
	}
	if ideaNotes != "" {
		input.Notes = &ideaNotes
	}
	if err := marshalIdeaCreateLists(&input); err != nil {
		return input, err
	}
	if ideaCreateSizeFlag != "" {
		n, sizeErr := models.ParseSize(ideaCreateSizeFlag)
		if sizeErr != nil {
			return input, fmt.Errorf("invalid --size value: %w", sizeErr)
		}
		input.Size = &n
	}
	return input, nil
}

func marshalIdeaCreateLists(input *services.CreateIdeaInput) error {
	if len(ideaRelatedDocs) > 0 {
		docs, err := json.Marshal(ideaRelatedDocs)
		if err != nil {
			return fmt.Errorf("failed to marshal related docs: %w", err)
		}
		docsStr := string(docs)
		input.RelatedDocs = &docsStr
	}
	if len(ideaDependencies) > 0 {
		deps, err := json.Marshal(ideaDependencies)
		if err != nil {
			return fmt.Errorf("failed to marshal dependencies: %w", err)
		}
		depsStr := string(deps)
		input.Dependencies = &depsStr
	}
	return nil
}

// parseUpdateIdeaInput reads values via cmd.Flags().Get* (not package-level
// globals like ideaDescription / ideaStatus / ...) so it works under both
// `shark idea update` and unified `shark update <KEY>` dispatch (B031), where
// updateCmd registers its own flag set and package globals would be stale.
func parseUpdateIdeaInput(cmd *cobra.Command) (services.UpdateIdeaInput, error) {
	input := services.UpdateIdeaInput{}
	applyIdeaScalarUpdateFlags(cmd, &input)
	if err := applyIdeaComplexUpdateFlags(cmd, &input); err != nil {
		return input, err
	}
	return input, nil
}

func applyIdeaScalarUpdateFlags(cmd *cobra.Command, input *services.UpdateIdeaInput) {
	if cmd.Flags().Changed("tag") {
		if tags, err := cmd.Flags().GetStringSlice("tag"); err == nil {
			input.Tags = tags
		}
	}
	if cmd.Flags().Changed("title") {
		title, _ := cmd.Flags().GetString("title")
		input.Title = &title
	}
	if cmd.Flags().Changed("description") {
		desc, _ := cmd.Flags().GetString("description")
		input.Description = &desc
	}
	if cmd.Flags().Changed("status") {
		status, _ := cmd.Flags().GetString("status")
		input.Status = &status
	}
	if cmd.Flags().Changed("order") {
		order, _ := cmd.Flags().GetInt("order")
		input.Order = &order
	}
	if cmd.Flags().Changed("notes") {
		notes, _ := cmd.Flags().GetString("notes")
		input.Notes = &notes
	}
}

func applyIdeaComplexUpdateFlags(cmd *cobra.Command, input *services.UpdateIdeaInput) error {
	if cmd.Flags().Changed("priority") {
		pri, err := readPriorityIntFromFlag(cmd)
		if err != nil {
			return err
		}
		input.Priority = &pri
	}
	if cmd.Flags().Changed("related-docs") {
		docsSlice, _ := cmd.Flags().GetStringSlice("related-docs")
		docs, err := json.Marshal(docsSlice)
		if err != nil {
			return fmt.Errorf("failed to marshal related docs: %w", err)
		}
		docsStr := string(docs)
		input.RelatedDocs = &docsStr
	}
	if cmd.Flags().Changed("depends-on") {
		depsSlice, err := readStringSliceFromFlag(cmd, "depends-on")
		if err != nil {
			return err
		}
		deps, err := json.Marshal(depsSlice)
		if err != nil {
			return fmt.Errorf("failed to marshal dependencies: %w", err)
		}
		depsStr := string(deps)
		input.Dependencies = &depsStr
	}
	if cmd.Flags().Changed("size") {
		sizePtr, clearSize, sizeErr := parseSizeUpdateFlag(cmd)
		if sizeErr != nil {
			return sizeErr
		}
		input.Size, input.ClearSize = sizePtr, clearSize
	}
	return nil
}

func confirmIdeaDelete(idea *models.Idea, hard bool) bool {
	deleteType := "archive"
	if hard {
		deleteType = "permanently delete"
	}
	fmt.Printf("Are you sure you want to %s idea %s: %s? (yes/no): ", deleteType, idea.Key, idea.Title)
	var response string
	_, _ = fmt.Scanln(&response)
	return strings.EqualFold(response, "yes") || strings.EqualFold(response, "y")
}

func performIdeaDelete(cmd *cobra.Command, svc *services.IdeaService, ideaKey string, _ *models.Idea, hard bool) error {
	if hard {
		if err := svc.DeleteIdea(cmd.Context(), ideaKey); err != nil {
			return fmt.Errorf("failed to delete idea: %w", err)
		}
		if cli.GlobalConfig.JSON {
			return cli.OutputJSON(map[string]string{"status": "deleted", "key": ideaKey})
		}
		cli.Success(fmt.Sprintf("Permanently deleted idea %s", ideaKey))
		return nil
	}
	archivedStatus := string(models.IdeaStatusArchived)
	updated, err := svc.UpdateIdea(cmd.Context(), ideaKey, services.UpdateIdeaInput{Status: &archivedStatus})
	if err != nil {
		return fmt.Errorf("failed to archive idea: %w", err)
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]string{"status": "archived", "key": updated.Key})
	}
	cli.Success(fmt.Sprintf("Archived idea %s", updated.Key))
	return nil
}
