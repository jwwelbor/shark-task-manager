package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/require"
)

const b117TaskRoutes = `
version: "1.0"
start: draft
steps:
  draft:
    phase: planning
    action: advance_status
    prompt: "Plan {id}"
    outcomes: {pass: development}
  development:
    phase: development
    action: spawn_agent
    agent: developer
    provider: anthropic
    model: sonnet
    effort: high
    skills: [implementation]
    prompt: "Develop {id}"
    outcomes: {pass: completed, fail: draft, blocked: blocked, on_hold: on_hold, verified: completed}
    rework_outcomes: {fail: development}
  completed:
    phase: done
    action: archive
    terminal: true
    primary: true
    prompt: "Archive {id}"
    rework_outcomes: {fail: development}
  blocked:
    phase: blocked
    action: pause
    parking: true
    prompt: "Block {id}"
  on_hold:
    phase: paused
    action: pause
    parking: true
    prompt: "Hold {id}"
`

const b117StructuredRoutes = `
    result_contract: gate_result_v1
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked, on_hold: hold, verified: success}
`

func b117WireTaskRoutes(t *testing.T, fixture *progressCoherencyFixture, routes string) {
	t.Helper()
	dir := filepath.Join(fixture.projectRoot, "workflow")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(routes), 0o600))
	var projectConfig map[string]any
	require.NoError(t, json.Unmarshal([]byte(progressCoherencyWorkflow), &projectConfig))
	delete(projectConfig, "task_workflow")
	projectConfig["workflow_config"] = dir
	data, err := json.Marshal(projectConfig)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), data, 0o600))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
}
