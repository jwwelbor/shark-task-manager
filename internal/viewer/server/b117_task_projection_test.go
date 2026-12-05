package server

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

// b117ProjectionRoutes gives every target step explicit provider, model and
// effort so a lookup that drops any of them cannot hide behind empty values.
const b117ProjectionRoutes = `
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
    prompt: "Develop {id}"
    outcomes: {pass: qa, fail: draft}
  qa:
    phase: qa
    action: spawn_agent
    agent: qa
    provider: openai
    model: gpt-test
    effort: low
    skills: [quality]
    prompt: "Verify {id}"
    outcomes: {pass: completed}
  completed:
    phase: done
    action: archive
    terminal: true
    prompt: "Archive {id}"
`

func TestB117C04TaskHTTPGetPinsTargetActionMetadata(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	b117WireTaskRoutes(t, fixture, b117ProjectionRoutes)
	b117SeedTaskDependency(t, fixture, "development", "completed")
	response := b117CallTaskHTTP(b117TaskHTTPMux(fixture), http.MethodGet, "/api/v1/tasks/"+b117ChildKey+"/next-status", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.JSONEq(t, b117ProjectionBody, response.Body.String())
	b117witness.Record(t, "C04.http-target-metadata")
}

// b117ProjectionBody is the fixed expected response: every field of both
// choices, including the target steps' provider, model, effort and skills.
const b117ProjectionBody = `{"entity_type":"task","entity_key":"T-E01-F01-001","current_status":"development","current_phase":"development",
"available_transitions":[
{"target_status":"qa","phase":"qa","agent_types":["qa"],"orchestrator_action":{"action":"spawn_agent","agent_type":"qa","provider":"openai","model":"gpt-test","effort":"low","skills":["quality"],"instruction":"Verify T-E01-F01-001"}},
{"target_status":"draft","phase":"planning","orchestrator_action":{"action":"advance_status","instruction":"Plan T-E01-F01-001"}}],
"is_terminal":false,"outcomes":{"fail":"draft","pass":"qa"},"result_contract":"legacy"}`
