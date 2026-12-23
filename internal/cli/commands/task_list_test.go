package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHiddenCompletedTaskCount_CustomCompletionTerminal(t *testing.T) {
	tmpDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(tmpDir, "workflow"), 0o700))
	taskYAML := `
version: "1.0"
start: queued
steps:
  queued: {phase: planning, outcomes: {pass: shipped}}
  shipped: {phase: done, terminal: true, primary: true, action: archive}
  cancelled: {phase: done, terminal: true, exclude_from_progress: true}
`
	cfgPath := filepath.Join(tmpDir, ".sharkconfig.json")
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"workflow_config":"workflow"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "workflow", "task.yaml"), []byte(taskYAML), 0o600))

	prevCfg := cli.GlobalConfig.ConfigFile
	cli.GlobalConfig.ConfigFile = cfgPath
	t.Chdir(tmpDir)
	cli.ResetServices()
	cli.ResetWorkflowService()
	t.Cleanup(func() {
		cli.GlobalConfig.ConfigFile = prevCfg
		cli.ResetServices()
		cli.ResetWorkflowService()
	})

	count, ok := hiddenCompletedTaskCount([]*models.Task{{Status: "shipped"}, {Status: "shipped"}})
	assert.True(t, ok)
	assert.Equal(t, 2, count)

	count, ok = hiddenCompletedTaskCount([]*models.Task{{Status: "shipped"}, {Status: "cancelled"}})
	assert.False(t, ok)
	assert.Equal(t, 0, count)

	count, ok = hiddenCompletedTaskCount([]*models.Task{{Status: "queued"}})
	assert.False(t, ok)
	assert.Equal(t, 0, count)

	count, ok = hiddenCompletedTaskCount(nil)
	assert.False(t, ok)
	assert.Equal(t, 0, count)
}
