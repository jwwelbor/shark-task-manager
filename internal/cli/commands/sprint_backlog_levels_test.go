package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// Each entity level owns its display tokens, so a backlog row must resolve
// against its own workflow rather than falling back to the task workflow.
func TestResolveBacklogStatus_UsesEntityLevelWorkflow(t *testing.T) {
	setupBacklogLegendWorkflow(t, `{}`)

	// Status and token pairs differ from the task-workflow result where the
	// level has such a status, so routing to the wrong workflow fails.
	for _, tc := range []struct{ entityType, status, token string }{
		{"epic", "feature_review", "FRV"},
		{"feature", "specification", "SPC"},
		{"feature", "task_generation", "TGN"},
		{"task", "development", "DEV"},
		{"bug", "repair_plan", "PLN"},
		{"change", "code_review", "CRV"},
		{"change_card", "research", "RSR"},
		{"tech_debt", "resolved", "CMP"},
	} {
		t.Run(tc.entityType+"/"+tc.status, func(t *testing.T) {
			token, color := resolveBacklogStatus(&services.BacklogItemView{EntityType: tc.entityType, Status: tc.status})
			require.Equal(t, tc.token, token)
			require.NotEmpty(t, color)
		})
	}
}

func TestFormatBacklogStatusLegend_MergesAcrossEntityLevels(t *testing.T) {
	setupBacklogLegendWorkflow(t, `{}`)
	original := cli.GlobalConfig.NoColor
	t.Cleanup(func() { cli.GlobalConfig.NoColor = original })
	cli.GlobalConfig.NoColor = false

	item := func(entityType, status string) *services.BacklogItemView {
		return &services.BacklogItemView{EntityType: entityType, Status: status}
	}

	t.Run("agreeing colors keep the color", func(t *testing.T) {
		legend := formatBacklogStatusLegend([]*services.BacklogItemView{
			item("task", "development"), item("bug", "development"),
		})
		assert.Equal(t, "ST: "+colorizeBacklogStatusToken("DEV", "yellow")+"=development", legend)
		assert.Contains(t, legend, "\033[")
	})

	t.Run("conflicting colors drop the color", func(t *testing.T) {
		legend := formatBacklogStatusLegend([]*services.BacklogItemView{
			item("epic", "assessment"), item("feature", "assessment"),
		})
		assert.Equal(t, "ST: ASM=assessment", legend)
	})

	t.Run("empty status is labelled unknown", func(t *testing.T) {
		assert.Equal(t, "ST: ?=?", formatBacklogStatusLegend([]*services.BacklogItemView{item("task", "")}))
	})
}
