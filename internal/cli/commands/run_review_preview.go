package commands

import (
	"encoding/json"
	"fmt"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/spf13/cobra"
)

func runReviewPreview(cmd *cobra.Command, entityType, key string) error {
	if entityType != "bug" {
		return fmt.Errorf("review preview requires a bug")
	}
	root, err := cli.FindProjectRoot()
	if err != nil {
		return err
	}
	notes, err := cli.GetNoteService(cmd.Context())
	if err != nil {
		return err
	}
	preview, err := runner.PreviewBugReview(cmd.Context(), root, runReviewPreviewID, key, notes, cli.GetEntityHistoryService(), cli.GetWorkflowService().ForLevel("bug"))
	if err != nil {
		return err
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(preview)
}
