package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A15 C10 (P37 to P40, P42, P43): task next-status.
func TestB091StatusC10TaskNextStatus(t *testing.T) {
	p := newB091Project(t, b091Binary(t))

	t.Run("P37_validation", func(t *testing.T) { b091NextValidation(p.in(t)) })
	t.Run("P38_read_error_and_terminal", func(t *testing.T) { b091NextTerminal(p.in(t)) })
	t.Run("P39_preview", func(t *testing.T) { b091NextPreview(p.in(t)) })
	t.Run("P40_status_flag", func(t *testing.T) { b091NextStatusFlag(p.in(t)) })
	t.Run("P42_automatic_path", func(t *testing.T) { b091NextAutomatic(p.in(t)) })
	t.Run("P43_interactive_mode_still_auto_selects", func(t *testing.T) {
		p := p.in(t)
		p.config(map[string]any{"interactive_mode": true})
		for _, stdin := range []string{"", "x\n", "2\n"} {
			key := p.task()
			result := p.exec(nil, stdin, "task", "next-status", key)
			require.Equal(t, 0, result.code, result.out)
			require.Contains(t, result.out, "Auto-selected next status: development (from ")
			require.NotContains(t, result.out, "Enter selection")
			require.Equal(t, "development", p.status(key))
		}
	})
	t.Run("P38_no_transitions", func(t *testing.T) {
		p := p.in(t)
		p.inlineTaskWorkflow()
		key := p.task()
		p.place(key, "code_review")
		require.Contains(t, p.ok("task", "next-status", key).out, "No valid transitions from status 'code_review'")
	})
}

func b091NextValidation(p *b091Project) {
	key := p.task()
	p.fails(1, []string{"invalid task key"}, "task", "next-status", "zzz")
	p.fails(1, []string{"Invalid document path: document path traversal not allowed"},
		"task", "next-status", key, "--reason-doc", "../x")
	p.fails(1, []string{"Document not found: missing.md"}, "task", "next-status", key, "--reason-doc", "missing.md")
	require.Equal(p.t, "draft", p.status(key))
}

func b091NextTerminal(p *b091Project) {
	p.fails(1, []string{"failed to get task status"}, "task", "next-status", "E01-F01-099")
	key := p.task()
	p.place(key, "completed")
	const message = "Task is in terminal status 'completed' - no transitions available"
	require.Contains(p.t, p.ok("task", "next-status", key).out, message)
	decoded := p.decode(p.ok("task", "next-status", key, "--json"))
	require.Equal(p.t, message, decoded["message"])
	require.Equal(p.t, false, decoded["transitioned"])
}

func b091NextPreview(p *b091Project) {
	key := p.task()
	out := p.ok("task", "next-status", key, "--preview").out
	for _, fragment := range []string{
		"Task: " + key, "Current status: draft (phase: planning)", "Available transitions:", "  1) development",
		"Use 'shark task next-status " + key + "' to transition",
	} {
		require.Contains(p.t, out, fragment)
	}
	decoded := p.decode(p.ok("task", "next-status", key, "--preview", "--json"))
	require.Equal(p.t, "Preview mode - no changes made", decoded["message"])
	require.Equal(p.t, false, decoded["transitioned"])
	require.Empty(p.t, p.history("task", key))
}

func b091NextStatusFlag(p *b091Project) {
	key := p.task()
	p.fails(1, []string{
		"Invalid transition: 'draft' -> 'completed'", "Valid transitions from current status:", "  - development",
		"Use --force to bypass workflow validation", "invalid transition",
	}, "task", "next-status", key, "--status=completed")
	require.Empty(p.t, p.history("task", key))
	p.ok("task", "next-status", key, "--status=DEVELOPMENT")
	require.Equal(p.t, "development", p.lastHistory("task", key).To)
	other := p.task()
	p.ok("task", "next-status", other, "--status=completed", "--force", "--reason", "override")
	require.Equal(p.t, "completed", p.status(other))
}

func b091NextAutomatic(p *b091Project) {
	key := p.task()
	decoded := p.decode(p.ok("task", "next-status", key, "--json"))
	require.Equal(p.t, "Use --status=<name> to specify target status for JSON output", decoded["message"])
	require.Equal(p.t, false, decoded["transitioned"])
	require.Empty(p.t, p.history("task", key))
	out := p.ok("task", "next-status", key).out
	require.Contains(p.t, out, "Auto-selected next status: development (from ")
	require.Contains(p.t, out, "Transitioned: draft -> development")
	require.Equal(p.t, "development", p.status(key))
}
