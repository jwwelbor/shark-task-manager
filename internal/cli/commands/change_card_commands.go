package commands

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// runChangeCardGet retrieves and displays a specific change-card.
// Called from runGet when a CC-### key is detected.
// Delegates to runChangeGet to avoid duplicating the enrichment and display logic.
func runChangeCardGet(cmd *cobra.Command, args []string) error {
	return runChangeGet(cmd, args)
}

// runChangeCardCreate creates a new change-card.
// Called from runCreate when "change" or "change-card" entity type is given.
func runChangeCardCreate(cmd *cobra.Command, args []string) error {
	if changeCardSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	if len(args) < 1 {
		return fmt.Errorf("change-card title is required")
	}

	input, err := buildChangeCardCreateInputFromCmd(cmd, args[0])
	if err != nil {
		return err
	}

	svc := getChangeCardService()
	card, fileWasLinked, err := svc.CreateChangeCard(ctx, input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeChange, input.Title)
	}

	return outputChangeCardCreated(card, fileWasLinked)
}

func buildChangeCardCreateInputFromCmd(cmd *cobra.Command, title string) (services.CreateChangeCardInput, error) {
	description, _ := cmd.Flags().GetString("description")
	justification, _ := cmd.Flags().GetString("justification")
	requestedBy, _ := cmd.Flags().GetString("requested-by")
	epicKey, _ := cmd.Flags().GetString("epic")
	featureKey, _ := cmd.Flags().GetString("feature")
	size, tags, err := readChangeCreateSizeAndTags(cmd)
	if err != nil {
		return services.CreateChangeCardInput{}, err
	}
	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return services.CreateChangeCardInput{}, err
	}
	return services.CreateChangeCardInput{
		Title:         title,
		Description:   description,
		Justification: justification,
		RequestedBy:   requestedBy,
		EpicKey:       epicKey,
		FeatureKey:    featureKey,
		Size:          size,
		Tags:          tags,
		Body:          body,
	}, nil
}

func outputChangeCardCreated(card *models.ChangeCard, fileWasLinked bool) error {
	projectRoot, _ := cli.FindProjectRoot()
	cardFilePath := card.GetFilePath()
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("change", card.Key, card.Title, cardFilePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("change", card.Key, card.Title, cardFilePath, projectRoot, fileWasLinked))
	return nil
}

// runChangeCardDelete deletes a change-card by key.
// Called from runDelete when a CC-### key is detected.
func runChangeCardDelete(cmd *cobra.Command, args []string) error {
	if changeCardSvcOverride == nil {
		if err := initCommandDB(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	cardKey := args[0]
	svc := getChangeCardService()
	if err := svc.DeleteChangeCard(ctx, cardKey); err != nil {
		return fmt.Errorf("failed to delete change-card %s: %w", cardKey, err)
	}

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]string{"deleted": cardKey})
	}

	cli.Success(fmt.Sprintf("Deleted change-card %s", cardKey))
	return nil
}

// buildChangeCardBasicInfo assembles the key-value info table for change-card display.
func buildChangeCardBasicInfo(card *models.ChangeCard) [][]string {
	info := [][]string{
		{"Title", card.Title},
		{"Status", string(card.Status)},
		{"Priority", fmt.Sprintf("%d", card.Priority)},
	}
	info = appendOptionalInfoRow(info, "Requested By", card.RequestedBy)
	info = appendOptionalInfoRow(info, "Assigned To", card.AssignedTo)
	info = appendOptionalInfoRow(info, "File", card.FilePath)
	info = appendOptionalInfoRow(info, "Description", card.Description)
	info = appendOptionalInfoRow(info, "Justification", card.Justification)
	// E07-F42 REQ-F-006: human display uses "<label> (<num>)" or omits the row entirely.
	if card.Size != nil {
		info = append(info, []string{"Size", formatSize(card.Size)})
	}
	info = append(info, []string{"Created", card.CreatedAt.Format(time.RFC3339)})
	info = append(info, []string{"Updated", card.UpdatedAt.Format(time.RFC3339)})
	return info
}

func appendOptionalInfoRow(info [][]string, label string, value *string) [][]string {
	if value != nil && *value != "" {
		return append(info, []string{label, *value})
	}
	return info
}
