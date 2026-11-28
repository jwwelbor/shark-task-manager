package contracts

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A15 C7 (P16 to P20, P35): status set and set-status.
func TestB091StatusC7Set(t *testing.T) {
	p := newB091Project(t, b091Binary(t))

	t.Run("P16_target_normalized_and_required", func(t *testing.T) { b091SetTarget(p.in(t)) })
	t.Run("P17_unchanged", func(t *testing.T) { b091SetUnchanged(p.in(t)) })
	t.Run("P18_json", func(t *testing.T) { b091SetJSON(p.in(t)) })
	t.Run("P18_human", func(t *testing.T) { b091SetHuman(p.in(t)) })
	t.Run("P18_child_count", func(t *testing.T) { b091SetChildren(p.in(t)) })
	t.Run("P19_P35_errors", func(t *testing.T) { b091SetErrors(p.in(t)) })
	t.Run("P20_reason_recorded", func(t *testing.T) {
		p := p.in(t)
		key := p.task()
		p.ok("status", "set", key, "development", "--reason", "recorded")
		require.Equal(t, "recorded", p.lastHistory("task", key).Notes)
	})
}

func b091SetTarget(p *b091Project) {
	key := p.task()
	p.fails(1, []string{"target status cannot be empty"}, "status", "set", key, "   ")
	p.ok("status", "set", key, " DEVELOPMENT ")
	require.Equal(p.t, "development", p.status(key))
}

func b091SetUnchanged(p *b091Project) {
	key := p.task()
	p.place(key, "blocked")
	before := p.history("task", key)
	require.Contains(p.t, p.ok("status", "set", key, "blocked").out, "Entity already at status 'blocked'")
	decoded := p.decode(p.ok("status", "set", key, "blocked", "--json"))
	require.Equal(p.t, false, decoded["changed"])
	require.Equal(p.t, "Entity already at status 'blocked'", decoded["message"])
	require.Equal(p.t, before, p.history("task", key))
}

func b091SetJSON(p *b091Project) {
	key := p.task()
	p.ok("status", "set", key, "development")
	decoded := p.decode(p.ok("status", "set", key, "draft", "--force", "--reason", "why", "--json"))
	delete(decoded, "orchestrator_action")
	require.Equal(p.t, map[string]any{
		"entity_type": "task", "entity_key": key, "status": "draft", "changed": true,
		"previous_status": "development", "message": "development -> draft",
		"is_backward": true, "is_forced": true, "reason": "why",
	}, decoded)
}

func b091SetHuman(p *b091Project) {
	key := p.task()
	forward := p.ok("status", "set", key, "development", "--reason", "go").out
	require.Contains(p.t, forward, "Task "+key+": draft -> development")
	require.Contains(p.t, forward, "Run `shark next "+key+" --json` to get your next instructions.")
	for _, absent := range []string{"Reason:", "bypassed", "child entities"} {
		require.NotContains(p.t, forward, absent)
	}
	backward := p.ok("status", "set", key, "draft", "--reason", "rework").out
	require.Contains(p.t, backward, "Reason: rework")
	require.NotContains(p.t, backward, "bypassed")
	forced := p.ok("status", "set", key, "completed", "--force", "--reason", "override").out
	require.Contains(p.t, forced, "Workflow validation was bypassed with --force")
}

func b091SetChildren(p *b091Project) {
	p.ok("feature", "create", "E01", "B091 parent")
	p.ok("task", "create", "E01", "F02", "B091 child")
	human := p.ok("status", "set", "E01-F02", "assessment").out
	require.Contains(p.t, human, "1 child entities remain in current states.")
	decoded := p.decode(p.ok("status", "set", "E01-F02", "research", "--json"))
	require.Equal(p.t, float64(1), decoded["child_count"])
}

func b091SetErrors(p *b091Project) {
	key := p.task()
	p.ok("status", "set", key, "development")
	p.fails(3, []string{"backward transition from 'development' to 'draft' requires --reason flag"},
		"status", "set", key, "draft")
	p.fails(1, []string{"Task T-E01-F01-099 not found"}, "status", "set", "E01-F01-099", "draft")
	result := p.fails(1, []string{"failed to set task status"}, "status", "set", key, "nonsense")
	require.False(p.t, strings.Contains(result.out, "SUCCESS"))
	require.Equal(p.t, "development", p.status(key))
	p.fails(1, []string{"--force requires --reason"}, "feature", "set-status", "E01-F01", "research", "--force")
}
