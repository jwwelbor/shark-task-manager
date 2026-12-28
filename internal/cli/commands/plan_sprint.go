// `shark plan sprint|S###`: sprint item selection.

package commands

import (
	"context"

	"github.com/spf13/cobra"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type SprintPlanSelectionResponse struct {
	Mode             string                      `json:"mode"`
	Action           string                      `json:"action"`
	SprintKey        string                      `json:"sprint_key,omitempty"`
	Preview          bool                        `json:"preview,omitempty"`
	Entity           *services.BacklogItemView   `json:"entity,omitempty"`
	Entities         []*services.BacklogItemView `json:"entities,omitempty"`
	PortfolioEpicKey string                      `json:"portfolio_epic_key,omitempty"`
	ExcludedByReason map[string]int              `json:"excluded_by_reason,omitempty"`
}

func runPlanSprintSelection(ctx context.Context, cmd *cobra.Command, root, agent string, limit int) error {
	selector := planGetSprintSelector()
	input := services.SprintSelectionInput{AgentType: agent, Limit: limit}
	var selection *services.SprintSelection
	var err error
	if root == "sprint" {
		selection, err = selector.SelectActiveSprint(ctx, input)
	} else {
		input.SprintKey = root
		selection, err = selector.SelectSprint(ctx, input)
	}
	if err != nil {
		return err
	}
	response := SprintPlanSelectionResponse{Mode: "sprint_selection", SprintKey: selection.SprintKey, Preview: selection.Preview, PortfolioEpicKey: selection.PortfolioEpicKey, ExcludedByReason: selection.ExcludedByReason}
	switch len(selection.Items) {
	case 0:
		response.Action = "pause"
	case 1:
		response.Action = "select_item"
		response.Entity = selection.Items[0]
	default:
		response.Action = "parallel_candidates"
		response.Entities = selection.Items
	}
	return cli.OutputJSON(response)
}
