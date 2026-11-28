package commands

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupBacklogLegendWorkflow(t *testing.T, configJSON string) {
	t.Helper()
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".sharkconfig.json"), []byte(configJSON), 0644))

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tmpDir))

	origJSON := cli.GlobalConfig.JSON
	origNoColor := cli.GlobalConfig.NoColor
	cli.GlobalConfig.JSON = false
	cli.GlobalConfig.NoColor = true

	cli.ResetWorkflowService()
	config.ClearWorkflowCache()

	t.Cleanup(func() {
		cli.GlobalConfig.JSON = origJSON
		cli.GlobalConfig.NoColor = origNoColor
		_ = os.Chdir(origWD)
		cli.ResetWorkflowService()
		config.ClearWorkflowCache()
	})
}

func runSprintBacklogForTest(t *testing.T, view string, backlog *services.SprintBacklog) string {
	t.Helper()
	mock := &MockSprintService{
		GetSprintBacklogFunc: func(ctx context.Context, sprintKey string, opts services.BacklogOptions) (*services.SprintBacklog, error) {
			return backlog, nil
		},
	}
	cleanup := setupSprintTest(t, mock)
	defer cleanup()

	var ptermBuf bytes.Buffer
	pterm.SetDefaultOutput(&ptermBuf)
	defer pterm.SetDefaultOutput(os.Stdout)

	r, w, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	origOut := os.Stdout
	os.Stdout = w

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.Flags().String("type", "", "")
	cmd.Flags().Bool("blocked", false, "")
	cmd.Flags().String("view", "", "")
	cmd.Flags().Bool("include-completed", false, "")
	require.NoError(t, cmd.Flags().Set("view", view))

	runErr := runSprintBacklog(cmd, []string{"S001"})
	_ = w.Close()
	os.Stdout = origOut

	var stdoutBuf bytes.Buffer
	_, _ = stdoutBuf.ReadFrom(r)
	require.NoError(t, runErr)
	return stdoutBuf.String() + ptermBuf.String()
}

func TestSprintBacklog_OrderedViewPrintsSortedLegendForPresentStatuses(t *testing.T) {
	setupBacklogLegendWorkflow(t, `{
  "status_flow_version": "1.0",
  "status_flow": {"draft": ["development"], "development": ["completed"], "completed": []},
  "status_metadata": {
    "draft": {"color": "gray", "display_token": "DFT"},
    "development": {"color": "yellow", "display_token": "DEV"},
    "completed": {"color": "green", "display_token": "CMP"}
  },
  "special_statuses": {"_start_": ["draft"], "_complete_": ["completed"]}
}`)

	pos1, pos2 := 1, 2
	output := runSprintBacklogForTest(t, "ordered", &services.SprintBacklog{
		SprintKey:  "S001",
		SprintName: "Sprint 1",
		View:       "ordered",
		Items: []*services.BacklogItemView{
			{Key: "E07-F01-001", EntityType: "task", Status: "development", Title: "Build feature", Position: &pos1, SprintOrder: &pos1},
			{Key: "E07-F01-002", EntityType: "task", Status: "completed", Title: "Done item", Position: &pos2, SprintOrder: &pos2},
		},
	})

	assert.Contains(t, output, "DEV")
	assert.Contains(t, output, "ST: CMP=completed  DEV=development")
	assert.NotContains(t, output, "DFT=draft")
}

func TestSprintBacklog_GroupedViewPrintsLegendWithFallbackTokens(t *testing.T) {
	setupBacklogLegendWorkflow(t, `{
  "status_flow_version": "1.0",
  "status_flow": {"todo": ["ready_for_review"], "ready_for_review": ["completed"], "completed": []},
  "status_metadata": {
    "todo": {"color": "gray"},
    "ready_for_review": {"color": "yellow"},
    "completed": {"color": "green", "display_token": "CMP"}
  },
  "special_statuses": {"_start_": ["todo"], "_complete_": ["completed"]}
}`)

	output := runSprintBacklogForTest(t, "grouped", &services.SprintBacklog{
		SprintKey:  "S001",
		SprintName: "Sprint 1",
		View:       "grouped",
		TotalCount: 2,
		Groups: []*services.BacklogGroup{
			{
				StatusCategory: "review",
				Items: []*services.BacklogItemView{
					{Key: "E07-F01-001", EntityType: "task", Status: "ready_for_review", Title: "Review work"},
				},
			},
			{
				StatusCategory: "done",
				Items: []*services.BacklogItemView{
					{Key: "E07-F01-002", EntityType: "task", Status: "completed", Title: "Shipped"},
				},
			},
		},
	})

	assert.Contains(t, output, "RFR")
	assert.Contains(t, output, "ST: CMP=completed  RFR=ready_for_review")
	assert.NotContains(t, output, "TOD=todo")
}

func TestFormatBacklogStatusLegend_EdgeCases(t *testing.T) {
	setupBacklogLegendWorkflow(t, `{
  "status_flow_version": "1.0",
  "status_flow": {"development": ["in_dev"], "in_dev": []},
  "status_metadata": {
    "development": {"color": "yellow", "display_token": "DEV"},
    "in_dev": {"color": "yellow", "display_token": "DEV"}
  },
  "special_statuses": {"_start_": ["development"], "_complete_": ["in_dev"]}
}`)

	assert.Equal(t, "", formatBacklogStatusLegend(nil))
	legend := formatBacklogStatusLegend([]*services.BacklogItemView{
		{EntityType: "task", Status: "in_dev"},
		{EntityType: "task", Status: "development"},
		{EntityType: "task", Status: "development"},
	})
	assert.Equal(t, "ST: DEV=development/in_dev", legend)
}
