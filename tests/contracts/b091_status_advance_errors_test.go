package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A15 C6 (P14): advance cases that do not transition, and its errors.
func TestB091StatusC6AdvanceNonTransition(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	done := p.task()
	p.place(done, "completed")

	t.Run("terminal", func(t *testing.T) {
		b091AssertNoTransition(p.in(t), done, "Task is in terminal status 'completed' - no transitions available")
	})
	t.Run("not_found", func(t *testing.T) {
		p := p.in(t)
		p.fails(1, []string{"Task T-E01-F01-099 not found"}, "status", "advance", "E01-F01-099")
		decoded := p.decode(p.fails(1, nil, "status", "advance", "E01-F01-099", "--json"))
		require.Equal(t, "COMMAND_ERROR", decoded["code"])
		require.Equal(t, "Task T-E01-F01-099 not found", decoded["message"])
	})
	t.Run("bad_key", func(t *testing.T) {
		p.in(t).fails(1, []string{"invalid key format"}, "status", "advance", "zzz")
	})
	t.Run("no_transitions", func(t *testing.T) {
		p := p.in(t)
		p.inlineTaskWorkflow()
		stuck := p.task()
		p.place(stuck, "code_review")
		b091AssertNoTransition(p, stuck, "No valid transitions from status 'code_review'")
	})
}

func b091AssertNoTransition(p *b091Project, key, message string) {
	before := p.history("task", key)
	require.Contains(p.t, p.ok("status", "advance", key).out, message)
	decoded := p.decode(p.ok("status", "advance", key, "--json"))
	require.Equal(p.t, false, decoded["transitioned"])
	require.Equal(p.t, message, decoded["message"])
	require.Equal(p.t, before, p.history("task", key))
}
