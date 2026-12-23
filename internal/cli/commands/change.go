package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// changeCardServicer is the interface used by change-card CLI commands.
type changeCardServicer interface {
	CreateChangeCard(ctx context.Context, input services.CreateChangeCardInput) (*models.ChangeCard, bool, error)
	GetChangeCard(ctx context.Context, key string) (*models.ChangeCard, error)
	GetChangeCardWithTags(ctx context.Context, key string) (*models.ChangeCard, []string, error)
	ListChangeCards(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error)
	UpdateChangeCard(ctx context.Context, key string, updates services.ChangeCardUpdates) (*models.ChangeCard, error)
	DeleteChangeCard(ctx context.Context, key string) error
	TransitionStatus(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)
	GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error)
	GetNextStatusForCard(card *models.ChangeCard) *services.NextStatusInfo
	GetOrchestratorAction(card *models.ChangeCard) *config.PopulatedAction
}

var changeCardSvcOverride changeCardServicer

func getChangeCardService() changeCardServicer {
	if changeCardSvcOverride != nil {
		return changeCardSvcOverride
	}
	return cli.GetChangeCardService()
}

var changeCmd = &cobra.Command{
	Use:     "change",
	Aliases: []string{"changes", "change-card", "change-cards", "change_card", "change_cards"},
	Short:   "Manage change-cards",
	GroupID: "advanced",
	Long: `Change-card management operations for lightweight enhancement tracking.

Keys are displayed in canonical CC-### format. Accepted input aliases include
CC-001, CC001, and C001.`,
}

var changeCreateCmd = &cobra.Command{
	Use:   "create <title>",
	Short: "Create a new change-card",
	Args:  cobra.ExactArgs(1),
	RunE:  runChangeCreate,
}

var changeGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get change-card details",
	Args:  cobra.ExactArgs(1),
	RunE:  runChangeGet,
}

var changeListCmd = &cobra.Command{
	Use:   "list",
	Short: "List change-cards",
	Args:  cobra.NoArgs,
	RunE:  runChangeList,
}

var changeUpdateCmd = &cobra.Command{
	Use:   "update <key>",
	Short: "Update a change-card",
	Args:  cobra.ExactArgs(1),
	RunE:  runChangeUpdate,
}

var changeDeleteCmd = &cobra.Command{
	Use:   "delete <key>",
	Short: "Delete a change-card",
	Args:  cobra.ExactArgs(1),
	RunE:  runChangeDelete,
}

var changeApproveCmd = &cobra.Command{
	Use:   "approve <key>",
	Short: "Approve a change-card",
	Args:  cobra.ExactArgs(1),
	RunE:  runChangeApprove,
}

var (
	changeLinkKey      string
	changeStatusFilter string
	changeLinkFilter   string
	changeTitle        string
	changeDescription  string
	changePriority     int
	changeRequestedBy  string
	changeAssignedTo   string
	changeForce        bool
	changeCreateTags   []string
	changeUpdateTags   []string
)

func resolveChangeCardID(ctx context.Context, key string) (int64, error) {
	card, err := getChangeCardService().GetChangeCard(ctx, key)
	if err != nil {
		return 0, err
	}
	return card.ID, nil
}

func init() {
	cli.RootCmd.AddCommand(changeCmd)
	changeCmd.AddCommand(changeCreateCmd, changeGetCmd, changeListCmd, changeUpdateCmd, changeDeleteCmd, changeApproveCmd)
	changeCmd.AddCommand(makeNoteCmd("change"), makeNotesCmd("change"), makeContextCmd("change"))
	changeCmd.AddCommand(makeEntityTagCmd(models.EntityTypeChange, resolveChangeCardID, nil))
	registerChangeFlags()
}

func runChangeCreate(cmd *cobra.Command, args []string) error {
	input := buildCreateChangeCardInput(args[0])
	inputSize, tags, err := readChangeCreateSizeAndTags(cmd)
	if err != nil {
		return err
	}
	input.Size, input.Tags = inputSize, tags
	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return err
	}
	input.Body = body

	card, fileWasLinked, err := getChangeCardService().CreateChangeCard(cmd.Context(), input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeChange, input.Title)
	}
	projectRoot, _ := cli.FindProjectRoot()
	cardFilePath := card.GetFilePath()
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("change", card.Key, card.Title, cardFilePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("change", card.Key, card.Title, cardFilePath, projectRoot, fileWasLinked))
	return nil
}

func runChangeGet(cmd *cobra.Command, args []string) error {
	key, ctx := args[0], cmd.Context()
	svc := getChangeCardService()
	card, tags, err := svc.GetChangeCardWithTags(ctx, key)
	if err != nil {
		return mapRepositoryError("change-card", key, err)
	}
	orchestratorAction := svc.GetOrchestratorAction(card)
	validTransitions := svc.GetNextStatusForCard(card).TargetStatuses()
	var notes []*models.EntityNote
	if noteSvc, nErr := cli.GetNoteService(ctx); nErr == nil && noteSvc != nil {
		notes, _ = noteSvc.ListNotes(ctx, models.EntityTypeChange, key, nil)
	}
	var contextData *models.ContextData
	if ctxSvc := cli.GetContextService(); ctxSvc != nil {
		contextData, _ = ctxSvc.GetContext(ctx, models.EntityTypeChange, key)
	}
	if cli.GlobalConfig.JSON {
		return outputChangeGetJSON(card, tags, orchestratorAction, validTransitions, notes, contextData)
	}
	basicInfo := appendTagsToBasicInfo(buildChangeCardBasicInfo(card), tags)
	RenderEntity(EntityDisplayOptions{
		EntityType: "change-card", Key: card.Key, Status: string(card.Status),
		BasicInfo: basicInfo, ValidTransitions: validTransitions,
		OrchestratorAction: orchestratorAction, Notes: notes, ContextData: contextData,
	})
	return nil
}

func runChangeList(cmd *cobra.Command, args []string) error {
	allFlag, _ := cmd.Flags().GetBool("all")
	filters := services.ChangeCardFilters{Status: changeStatusFilter, ShowAll: allFlag || changeStatusFilter != ""}
	if changeLinkFilter != "" {
		if strings.Contains(strings.ToUpper(changeLinkFilter), "-F") {
			filters.FeatureKey = changeLinkFilter
		} else {
			filters.EpicKey = changeLinkFilter
		}
	}
	if rawTags, tagErr := cmd.Flags().GetStringSlice("tag"); tagErr == nil && len(rawTags) > 0 {
		filters.Tags = rawTags
	}
	cards, err := getChangeCardService().ListChangeCards(cmd.Context(), filters)
	if err != nil {
		return handleEntityServiceError(cmd, cli.GetTagService(), err, models.EntityTypeChange, "")
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cards)
	}
	return printChangeCardList(cards)
}

func runChangeUpdate(cmd *cobra.Command, args []string) error {
	key := args[0]
	updates, err := buildChangeCardUpdates(cmd)
	if err != nil {
		return err
	}
	card, err := getChangeCardService().UpdateChangeCard(cmd.Context(), key, updates)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), mapRepositoryError("change-card", key, err), models.EntityTypeChange, key)
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(card)
	}
	cli.Success(fmt.Sprintf("Updated change-card %s", card.Key))
	return nil
}

func runChangeDelete(cmd *cobra.Command, args []string) error {
	key := args[0]
	svc := getChangeCardService()
	if !changeForce {
		card, err := svc.GetChangeCard(cmd.Context(), key)
		if err != nil {
			return mapRepositoryError("change-card", key, err)
		}
		if !confirmChangeDelete(card) {
			return nil
		}
	}
	if err := svc.DeleteChangeCard(cmd.Context(), key); err != nil {
		return fmt.Errorf("failed to delete change-card %s: %w", key, mapRepositoryError("change-card", key, err))
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]string{"status": "deleted", "key": key})
	}
	cli.Success(fmt.Sprintf("Deleted change-card %s", key))
	return nil
}

func runChangeApprove(cmd *cobra.Command, args []string) error {
	key := args[0]
	svc := getChangeCardService()
	result, err := svc.TransitionStatus(cmd.Context(), key, "approved", services.TransitionOptions{})
	if err != nil {
		return classifyChangeApproveError(key, err)
	}
	if cli.GlobalConfig.JSON {
		if card, getErr := svc.GetChangeCard(cmd.Context(), key); getErr == nil {
			return cli.OutputJSON(card)
		}
		return cli.OutputJSON(result)
	}
	cli.Success(fmt.Sprintf("Approved change-card %s", result.EntityKey))
	return nil
}
