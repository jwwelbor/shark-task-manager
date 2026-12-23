package commands

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

func registerChangeFlags() {
	changeCreateCmd.Flags().StringVar(&changeLinkKey, "link", "", "Link to epic or feature (E## or E##-F##)")
	changeCreateCmd.Flags().StringVar(&changeDescription, "description", "", "Change-card description")
	changeCreateCmd.Flags().IntVar(&changePriority, "priority", 0, "Priority (1-10)")
	changeCreateCmd.Flags().StringVar(&changeRequestedBy, "requested-by", "", "Who requested this change")
	changeCreateCmd.Flags().StringSliceVar(&changeCreateTags, "tag", nil, "Tag to apply (repeatable). Tag must be registered; see 'shark tags list'.")
	changeCreateCmd.Flags().String("size", "", "Entity size: 1|2|3|5|8|13 or XS|S|M|L|XL|XXL")
	changeCreateCmd.Flags().String("content", "", "Pre-populate file body (stdin pipe also accepted)")

	changeListCmd.Flags().StringVar(&changeStatusFilter, "status", "", "Filter by status (proposed, approved, in_progress, completed, declined)")
	changeListCmd.Flags().StringVar(&changeLinkFilter, "link", "", "Filter by linked entity key (E## or E##-F##)")
	changeListCmd.Flags().Bool("all", false, "Show all change-cards including terminal statuses (completed, declined)")
	changeListCmd.Flags().StringSlice("tag", nil, "Filter by tag (repeatable; AND — all tags must match).")

	changeUpdateCmd.Flags().StringVar(&changeTitle, "title", "", "New title")
	changeUpdateCmd.Flags().StringVar(&changeDescription, "description", "", "New description")
	changeUpdateCmd.Flags().IntVar(&changePriority, "priority", 0, "New priority (1-10)")
	changeUpdateCmd.Flags().StringVar(&changeRequestedBy, "requested-by", "", "Update requested by")
	changeUpdateCmd.Flags().StringVar(&changeAssignedTo, "assigned-to", "", "Assign to a person")
	changeUpdateCmd.Flags().String("file", "", "New file path")
	changeUpdateCmd.Flags().String("filename", "", "Alias for --file")
	changeUpdateCmd.Flags().String("path", "", "Alias for --file")
	_ = changeUpdateCmd.Flags().MarkHidden("filename")
	_ = changeUpdateCmd.Flags().MarkHidden("path")
	changeUpdateCmd.Flags().StringSliceVar(&changeUpdateTags, "tag", nil, "Tag to apply additively (repeatable). Empty = no change; use 'shark change tag rm' to detach.")
	changeUpdateCmd.Flags().String("size", "", "Entity size: 1|2|3|5|8|13 or XS|S|M|L|XL|XXL (use 'clear' to remove on update)")

	changeDeleteCmd.Flags().BoolVar(&changeForce, "force", false, "Skip confirmation prompt")
}

func classifyChangeApproveError(key string, err error) error {
	if isSystemOrTimeoutError(err) {
		cli.Error(fmt.Sprintf("Failed to approve change-card %s: %v", key, err))
		return cli.NewSilentExitError(2, err)
	}
	errMsg := err.Error()
	if strings.Contains(errMsg, "not found") {
		cli.Error(fmt.Sprintf("Change-card not found: %s", key))
		return cli.NewSilentExitError(1, err)
	}
	if strings.Contains(errMsg, "cannot approve") || strings.Contains(errMsg, "invalid transition") ||
		strings.Contains(errMsg, "invalid status") || strings.Contains(errMsg, "cannot transition") {
		cli.Error(fmt.Sprintf("Cannot approve change-card %s: %s", key, errMsg))
		return cli.NewSilentExitError(3, err)
	}
	cli.Error(fmt.Sprintf("Failed to approve change-card %s: %s", key, errMsg))
	return cli.NewSilentExitError(2, err)
}

func outputChangeGetJSON(card *models.ChangeCard, tags []string, action *config.PopulatedAction, transitions []string, notes []*models.EntityNote, ctxData *models.ContextData) error {
	result, err := buildEnrichedJSON(card, action, transitions)
	if err != nil {
		return err
	}
	if notes != nil {
		result["notes"] = notes
	}
	if ctxData != nil {
		result["context_data"] = ctxData
	}
	if tags == nil {
		tags = []string{}
	}
	result["tags"] = tags
	// B032: size/size_label keys are always present (null when unset) so JSON
	// consumers can rely on `--field size` and `jq has("size")`.
	ensureSizeFieldsAlwaysPresent(result, card)
	return cli.OutputJSON(result)
}

func readChangeCreateSizeAndTags(cmd *cobra.Command) (*int, []string, error) {
	sizeStr, err := cmd.Flags().GetString("size")
	if err != nil {
		return nil, nil, fmt.Errorf("read --size: %w", err)
	}
	var size *int
	if sizeStr != "" {
		parsedSize, err := models.ParseSize(sizeStr)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid --size value: %w", err)
		}
		size = &parsedSize
	}
	tags, err := cmd.Flags().GetStringSlice("tag")
	if err != nil {
		return nil, nil, fmt.Errorf("read --tag: %w", err)
	}
	return size, tags, nil
}

func buildCreateChangeCardInput(title string) services.CreateChangeCardInput {
	input := services.CreateChangeCardInput{
		Title: title, Description: changeDescription, RequestedBy: changeRequestedBy,
	}
	if changeLinkKey != "" {
		if strings.Contains(strings.ToUpper(changeLinkKey), "-F") {
			input.FeatureKey = changeLinkKey
		} else {
			input.EpicKey = changeLinkKey
		}
	}
	if changePriority > 0 {
		input.Priority = changePriority
	}
	return input
}

// buildChangeCardUpdates reads values via cmd.Flags().Get* (not package-level
// globals) so it works under both `shark change update` and unified
// `shark update <KEY>` dispatch (B031), where updateCmd owns its flag set.
func buildChangeCardUpdates(cmd *cobra.Command) (services.ChangeCardUpdates, error) {
	updates := services.ChangeCardUpdates{}
	applyChangeCardStringUpdates(cmd, &updates)
	if cmd.Flags().Changed("priority") {
		pri, err := readPriorityIntFromFlag(cmd)
		if err != nil {
			return updates, err
		}
		updates.Priority = &pri
	}
	if cmd.Flags().Changed("tag") {
		if tags, err := cmd.Flags().GetStringSlice("tag"); err == nil {
			updates.Tags = tags
		}
	}
	if cmd.Flags().Changed("size") {
		sizePtr, clearSize, sizeErr := parseSizeUpdateFlag(cmd)
		if sizeErr != nil {
			return updates, sizeErr
		}
		updates.Size, updates.ClearSize = sizePtr, clearSize
	}
	return updates, nil
}

func applyChangeCardStringUpdates(cmd *cobra.Command, updates *services.ChangeCardUpdates) {
	if cmd.Flags().Changed("title") {
		title, _ := cmd.Flags().GetString("title")
		updates.Title = &title
	}
	if cmd.Flags().Changed("description") {
		desc, _ := cmd.Flags().GetString("description")
		updates.Description = &desc
	}
	if cmd.Flags().Changed("requested-by") {
		v, _ := cmd.Flags().GetString("requested-by")
		updates.RequestedBy = &v
	}
	if cmd.Flags().Changed("assigned-to") {
		v, _ := cmd.Flags().GetString("assigned-to")
		updates.AssignedTo = &v
	}
	if v := getFileFlagValue(cmd); v != "" {
		updates.FilePath = &v
	}
}

func confirmChangeDelete(card *models.ChangeCard) bool {
	fmt.Printf("Are you sure you want to delete change-card %s: %s? (yes/no): ", card.Key, card.Title)
	var response string
	_, _ = fmt.Scanln(&response)
	return strings.EqualFold(response, "yes") || strings.EqualFold(response, "y")
}

var changeCardListHeaders = []string{"Key", "Title", "Status", "Linked Entity", "Created", "Size"}

const changeCardListTitleColIdx = 1

func buildChangeCardListRows(cards []*models.ChangeCard) [][]string {
	rows := make([][]string, 0, len(cards))
	for _, c := range cards {
		linkedEntity := "--"
		if c.FeatureID != nil {
			linkedEntity = fmt.Sprintf("F#%d", *c.FeatureID)
		} else if c.EpicID != nil {
			linkedEntity = fmt.Sprintf("E#%d", *c.EpicID)
		}
		rows = append(rows, []string{
			c.Key, "", string(c.Status), linkedEntity,
			c.CreatedAt.Format("2006-01-02"), formatSize(c.Size),
		})
	}
	titleMax := availableTitleWidth(cli.GetConsoleWidth(), changeCardListHeaders, rows, changeCardListTitleColIdx)
	for i, c := range cards {
		rows[i][changeCardListTitleColIdx] = truncateToWidth(c.Title, titleMax)
	}
	return rows
}

func printChangeCardList(cards []*models.ChangeCard) error {
	if len(cards) == 0 {
		fmt.Println("No change-cards found")
		return nil
	}
	cli.OutputTable(changeCardListHeaders, buildChangeCardListRows(cards))
	return nil
}
