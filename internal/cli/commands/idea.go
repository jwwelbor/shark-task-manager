package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// ideaGetServicer defines the narrow interface used by runIdeaGet.
type ideaGetServicer interface {
	GetIdea(ctx context.Context, key string) (*models.Idea, error)
	GetIdeaWithTags(ctx context.Context, key string) (*models.Idea, []string, error)
}

var ideaGetSvcOverride ideaGetServicer

func getIdeaGetService() ideaGetServicer {
	if ideaGetSvcOverride != nil {
		return ideaGetSvcOverride
	}
	return cli.GetIdeaService()
}

var ideaCmd = &cobra.Command{
	Use:     "idea",
	Short:   "Manage ideas",
	GroupID: "advanced",
	Long: `Idea capture and management operations for lightweight idea tracking.

Ideas are captured with keys in format I-YYYY-MM-DD-xx (e.g., I-2026-01-01-01).

Examples:
  shark idea list                    List all ideas
  shark idea create "New Feature"    Create a new idea
  shark idea get I-2026-01-01-01     Get idea details
  shark idea update I-2026-01-01-01  Update an idea
  shark idea delete I-2026-01-01-01  Delete an idea`,
}

var ideaListCmd = &cobra.Command{
	Use:   "list",
	Short: "List ideas",
	Long: `List ideas with optional filtering by status and priority.

By default, archived ideas are hidden unless --status=archived is specified.

Examples:
  shark idea list                     List all non-archived ideas
  shark idea list --status=new        List only new ideas
  shark idea list --priority=5        List ideas with priority 5
  shark idea list --json              Output as JSON`,
	RunE: runIdeaList,
}

var ideaGetCmd = &cobra.Command{
	Use:   "get <idea-key>",
	Short: "Get idea details",
	Long: `Display detailed information about a specific idea.

Examples:
  shark idea get I-2026-01-01-01        Get idea by key
  shark idea get I-2026-01-01-01 --json JSON output`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaGet,
}

var ideaCreateCmd = &cobra.Command{
	Use:   "create <title>",
	Short: "Create a new idea",
	Long: `Create a new idea with auto-generated key (I-YYYY-MM-DD-xx format).

All properties can be set on creation using flags.

Examples:
  shark idea create "New feature idea"
  shark idea create "Backend optimization" --description="Improve query performance" --priority=8
  shark idea create "UI redesign" --status=on_hold --notes="Waiting for design review"`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaCreate,
}

var ideaUpdateCmd = &cobra.Command{
	Use:   "update <idea-key>",
	Short: "Update an existing idea",
	Long: `Update properties of an existing idea.

All properties can be updated using flags.

Examples:
  shark idea update I-2026-01-01-01 --title="Updated title"
  shark idea update I-2026-01-01-01 --priority=9 --status=on_hold
  shark idea update I-2026-01-01-01 --notes="Additional context"`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaUpdate,
}

var ideaDeleteCmd = &cobra.Command{
	Use:   "delete <idea-key>",
	Short: "Delete an idea",
	Long: `Delete an idea (soft delete by default, archives the idea).

By default, ideas are archived (soft delete). Use --hard flag for permanent deletion.
Confirmation is required unless --force flag is provided.

Examples:
  shark idea delete I-2026-01-01-01               Soft delete (archive)
  shark idea delete I-2026-01-01-01 --hard        Hard delete (permanent)
  shark idea delete I-2026-01-01-01 --force       Skip confirmation prompt`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaDelete,
}

var ideaConvertCmd = &cobra.Command{
	Use:   "convert <idea-key> <type>",
	Short: "Convert an idea to epic, feature, or task",
	Long: `Convert a lightweight idea into a structured entity (epic, feature, task).

Once converted, the idea status changes to 'converted' and a new entity is created.

Examples:
  shark idea convert epic I-2026-01-01-01
  shark idea convert feature I-2026-01-01-01 --epic=E10
  shark idea convert task I-2026-01-01-01 --epic=E10 --feature=E10-F02`,
}

var ideaConvertEpicCmd = &cobra.Command{
	Use:   "epic <idea-key>",
	Short: "Convert idea to epic",
	Long: `Convert an idea to a new epic.

The idea's title and description are copied to the epic.
A new epic key is auto-generated (E##).

Examples:
  shark idea convert epic I-2026-01-01-01
  shark idea convert epic I-2026-01-01-01 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaConvertEpic,
}

var ideaConvertFeatureCmd = &cobra.Command{
	Use:   "feature <idea-key> --epic=<epic-key>",
	Short: "Convert idea to feature",
	Long: `Convert an idea to a feature in a specified epic.

The idea's title and description are copied to the feature.
Requires --epic flag to specify the target epic.

Examples:
  shark idea convert feature I-2026-01-01-01 --epic=E10
  shark idea convert feature I-2026-01-01-01 --epic=E10 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaConvertFeature,
}

var ideaConvertTaskCmd = &cobra.Command{
	Use:   "task <idea-key> --epic=<epic-key> --feature=<feature-key>",
	Short: "Convert idea to task",
	Long: `Convert an idea to a task in a specified epic and feature.

The idea's title, description, and priority are copied to the task.
Requires --epic and --feature flags to specify the target location.

Examples:
  shark idea convert task I-2026-01-01-01 --epic=E10 --feature=E10-F02
  shark idea convert task I-2026-01-01-01 --epic=E10 --feature=E10-F02 --json`,
	Args: cobra.ExactArgs(1),
	RunE: runIdeaConvertTask,
}

var (
	ideaStatus         string
	ideaPriority       int
	ideaDescription    string
	ideaNotes          string
	ideaRelatedDocs    []string
	ideaDependencies   []string
	ideaOrder          int
	ideaForce          bool
	ideaHard           bool
	ideaConvertEpic    string
	ideaConvertFeature string
	ideaCreateTags     []string
	ideaUpdateTags     []string
	ideaCreateSizeFlag string
)

func resolveIdeaID(ctx context.Context, key string) (int64, error) {
	idea, err := cli.GetIdeaService().GetIdea(ctx, key)
	if err != nil {
		return 0, err
	}
	return idea.ID, nil
}

func init() {
	cli.RootCmd.AddCommand(ideaCmd)
	ideaCmd.AddCommand(ideaListCmd, ideaGetCmd, ideaCreateCmd, ideaUpdateCmd, ideaDeleteCmd, ideaConvertCmd)
	ideaConvertCmd.AddCommand(ideaConvertEpicCmd, ideaConvertFeatureCmd, ideaConvertTaskCmd)
	ideaCmd.AddCommand(makeEntityTagCmd(models.EntityTypeIdea, resolveIdeaID, nil))

	ideaConvertFeatureCmd.Flags().StringVar(&ideaConvertEpic, "epic", "", "Target epic key (required)")
	_ = ideaConvertFeatureCmd.MarkFlagRequired("epic")
	ideaConvertTaskCmd.Flags().StringVar(&ideaConvertEpic, "epic", "", "Target epic key (required)")
	ideaConvertTaskCmd.Flags().StringVar(&ideaConvertFeature, "feature", "", "Target feature key (required)")
	_ = ideaConvertTaskCmd.MarkFlagRequired("epic")
	_ = ideaConvertTaskCmd.MarkFlagRequired("feature")

	ideaListCmd.Flags().StringVar(&ideaStatus, "status", "", "Filter by status (new, on_hold, converted, archived)")
	ideaListCmd.Flags().IntVar(&ideaPriority, "priority", 0, "Filter by priority (1-10)")
	ideaListCmd.Flags().StringSlice("tag", nil, "Filter by tag (repeatable; AND — all tags must match).")

	ideaCreateCmd.Flags().StringVar(&ideaDescription, "description", "", "Idea description")
	ideaCreateCmd.Flags().IntVar(&ideaPriority, "priority", 0, "Priority (1-10)")
	ideaCreateCmd.Flags().IntVar(&ideaOrder, "order", 0, "Order for sorting ideas")
	ideaCreateCmd.Flags().StringVar(&ideaNotes, "notes", "", "Additional notes")
	ideaCreateCmd.Flags().StringSliceVar(&ideaRelatedDocs, "related-docs", []string{}, "Related document paths")
	ideaCreateCmd.Flags().StringSliceVar(&ideaDependencies, "depends-on", []string{}, "Dependent idea keys")
	ideaCreateCmd.Flags().StringVar(&ideaStatus, "status", "new", "Initial status (new, on_hold, converted, archived)")
	ideaCreateCmd.Flags().StringSliceVar(&ideaCreateTags, "tag", nil, "Tag to apply (repeatable). Tag must be registered; see 'shark tags list'.")
	ideaCreateCmd.Flags().StringVar(&ideaCreateSizeFlag, "size", "", "Entity size: 1|2|3|5|8|13 or XS|S|M|L|XL|XXL")
	ideaCreateCmd.Flags().String("content", "", "Pre-populate description (stdin pipe also accepted; overrides --description)")

	ideaUpdateCmd.Flags().StringVar(&ideaStatus, "status", "", "Update status")
	ideaUpdateCmd.Flags().IntVar(&ideaPriority, "priority", 0, "Update priority (1-10)")
	ideaUpdateCmd.Flags().StringVar(&ideaDescription, "description", "", "Update description")
	ideaUpdateCmd.Flags().StringVar(&ideaNotes, "notes", "", "Update notes")
	ideaUpdateCmd.Flags().StringSliceVar(&ideaRelatedDocs, "related-docs", []string{}, "Update related document paths")
	ideaUpdateCmd.Flags().StringSliceVar(&ideaDependencies, "depends-on", []string{}, "Update dependencies")
	ideaUpdateCmd.Flags().IntVar(&ideaOrder, "order", 0, "Update order")
	ideaUpdateCmd.Flags().StringVar(&ideaDescription, "title", "", "Update title")
	ideaUpdateCmd.Flags().StringSliceVar(&ideaUpdateTags, "tag", nil, "Tag to apply additively (repeatable). Empty = no change; use 'shark idea tag rm' to detach.")
	ideaUpdateCmd.Flags().String("size", "", "Entity size: 1|2|3|5|8|13 or XS|S|M|L|XL|XXL (use 'clear' to remove on update)")

	ideaDeleteCmd.Flags().BoolVar(&ideaForce, "force", false, "Skip confirmation prompt")
	ideaDeleteCmd.Flags().BoolVar(&ideaHard, "hard", false, "Perform hard delete (permanent)")
}

func runIdeaList(cmd *cobra.Command, args []string) error {
	filters := services.IdeaFilters{Status: ideaStatus}
	if rawTags, tagErr := cmd.Flags().GetStringSlice("tag"); tagErr == nil && len(rawTags) > 0 {
		filters.Tags = rawTags
	}
	ideas, err := cli.GetIdeaService().ListIdeas(cmd.Context(), filters)
	if err != nil {
		return handleEntityServiceError(cmd, cli.GetTagService(), err, models.EntityTypeIdea, "")
	}
	ideas = filterIdeasByPriorityAndStatus(ideas, ideaPriority, ideaStatus)
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(ideas)
	}
	return printIdeaList(ideas)
}

func buildIdeaGetJSON(idea *models.Idea, tags []string) map[string]interface{} {
	ideaJSON, _ := json.Marshal(idea)
	var result map[string]interface{}
	_ = json.Unmarshal(ideaJSON, &result)
	if tags == nil {
		tags = []string{}
	}
	result["tags"] = tags
	if idea.Size != nil {
		if label, err := models.SizeLabel(*idea.Size); err == nil {
			result["size_label"] = label
		}
	}
	return result
}

func runIdeaGet(cmd *cobra.Command, args []string) error {
	idea, tags, err := getIdeaGetService().GetIdeaWithTags(cmd.Context(), args[0])
	if err != nil {
		return fmt.Errorf("failed to get idea: %w", err)
	}
	if cli.GlobalConfig.JSON {
		if tags == nil {
			tags = []string{}
		}
		return cli.OutputJSON(buildIdeaGetJSON(idea, tags))
	}
	return printIdeaDetailWithTags(idea, tags)
}

func runIdeaCreate(cmd *cobra.Command, args []string) error {
	input, err := parseCreateIdeaInput(args[0])
	if err != nil {
		return err
	}
	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return err
	}
	if body != "" {
		desc := body
		input.Description = &desc
	}
	idea, err := cli.GetIdeaService().CreateIdea(cmd.Context(), input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeIdea, input.Title)
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(idea)
	}
	cli.Success(fmt.Sprintf("Created idea %s: %s", idea.Key, idea.Title))
	return nil
}

func runIdeaUpdate(cmd *cobra.Command, args []string) error {
	input, err := parseUpdateIdeaInput(cmd)
	if err != nil {
		return err
	}
	idea, err := cli.GetIdeaService().UpdateIdea(cmd.Context(), args[0], input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeIdea, args[0])
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(idea)
	}
	cli.Success(fmt.Sprintf("Updated idea %s", idea.Key))
	return nil
}

func runIdeaDelete(cmd *cobra.Command, args []string) error {
	ideaKey := args[0]
	svc := cli.GetIdeaService()
	idea, err := svc.GetIdea(cmd.Context(), ideaKey)
	if err != nil {
		return fmt.Errorf("failed to get idea: %w", err)
	}
	if !ideaForce && !confirmIdeaDelete(idea, ideaHard) {
		return nil
	}
	return performIdeaDelete(cmd, svc, ideaKey, idea, ideaHard)
}

type ideaKeyRepo interface {
	GetNextSequenceForDate(ctx context.Context, dateStr string) (int, error)
}

func generateIdeaKey(ctx context.Context, repo ideaKeyRepo) (string, error) {
	dateStr := time.Now().Format("2006-01-02")
	nextSeq, err := repo.GetNextSequenceForDate(ctx, dateStr)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("I-%s-%02d", dateStr, nextSeq), nil
}
