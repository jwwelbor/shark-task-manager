package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

// b117ActionRoutes gives development a configured action with a short, exact
// rendered instruction so a lost instruction cannot hide behind a substring.
const b117ActionRoutes = `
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
    outcomes: {pass: completed, fail: draft, blocked: blocked, on_hold: on_hold}
  completed:
    phase: done
    action: archive
    terminal: true
    prompt: "Archive {id}"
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

func b117InstallActionRoutes(p *b091Project) {
	p.t.Helper()
	directory := filepath.Join(p.dir, "workflow")
	require.NoError(p.t, os.MkdirAll(directory, 0o700))
	require.NoError(p.t, os.WriteFile(filepath.Join(directory, "task.yaml"), []byte(b117ActionRoutes), 0o600))
	p.config(map[string]any{"workflow_config": directory})
}

// TestB117C06ReadyDirectCLIActionRendersFullInstruction pins the whole rendered
// worker instruction for a ready prerequisite, on both direct CLI callers.
func TestB117C06ReadyDirectCLIActionRendersFullInstruction(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	b117InstallActionRoutes(p)
	prerequisite := p.task()
	p.place(prerequisite, "completed")
	for _, tc := range []struct {
		command         []string
		status, changed string
	}{
		{[]string{"status", "set"}, "status", "changed"},
		{[]string{"task", "set-status"}, "to_status", "transitioned"},
	} {
		t.Run(strings.Join(tc.command, " "), func(t *testing.T) {
			p := p.in(t)
			key := b117Dependent(p, prerequisite)
			result := p.decode(p.ok(append(tc.command, key, "development", "--json")...))
			require.Equal(t, "development", result[tc.status])
			require.Equal(t, true, result[tc.changed])
			action, ok := result["orchestrator_action"].(map[string]any)
			require.True(t, ok, "%v", result)
			require.Equal(t, "anthropic", action["provider"])
			require.Equal(t, "sonnet", action["model"])
			require.Equal(t, "high", action["effort"])
			require.Equal(t, "Develop "+key, action["instruction"])
			b117witness.Record(t, "C06.cli-ready-action")
		})
	}
}

// TestB117C05ForcedReasonThroughDirectCallers proves each supported direct
// caller forwards its own reason flag into the persisted audit trail.
func TestB117C05ForcedReasonThroughDirectCallers(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	prerequisite := p.task()
	for _, tc := range []struct {
		name, by string
		command  []string
	}{
		{"status set --reason", "cli", []string{"status", "set", "%s", "completed", "--force", "--reason", b117ForceReason, "--json"}},
		{"task set-status --notes", "", []string{"task", "set-status", "%s", "completed", "--force", "--notes", b117ForceReason, "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := p.in(t)
			key := b117Dependent(p, prerequisite)
			args := append([]string{}, tc.command...)
			args[2] = key
			p.ok(args...)
			require.Equal(t, "completed", p.status(key))
			require.Equal(t, []b091History{{From: "draft", To: "completed", By: tc.by, Notes: b117ForceReason}}, p.history("task", key))
			var forced int
			require.NoError(t, p.database().QueryRow(`SELECT forced FROM entity_history
				WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key=?) AND from_status IS NOT NULL`, key).Scan(&forced))
			require.Equal(t, 1, forced)
			b117witness.Record(t, "C05.direct-caller-force-reason")
		})
	}
}
