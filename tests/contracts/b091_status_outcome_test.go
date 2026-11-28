package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A15 C2 (P6 to P9): outcome folding, default reason, explicit reason and the
// outcome errors.
func TestB091StatusC2Outcomes(t *testing.T) {
	p := newB091Project(t, b091Binary(t))

	t.Run("P6_trimmed_and_case_folded", func(t *testing.T) {
		p := p.in(t)
		key := p.task()
		p.ok("status", "advance", key, "--outcome", " PASS ")
		require.Equal(t, "development", p.status(key))
		require.Equal(t, "release outcome: pass", p.lastHistory("task", key).Notes)
	})
	t.Run("P7_default_reason_authorizes_backward_route", func(t *testing.T) {
		p := p.in(t)
		key := p.task()
		p.ok("status", "set", key, "development")
		p.ok("status", "advance", key, "--outcome", "fail")
		require.Equal(t, "draft", p.status(key))
		require.Equal(t, "release outcome: fail", p.lastHistory("task", key).Rejection)
	})
	t.Run("P8_explicit_reason_replaces_default", func(t *testing.T) {
		p := p.in(t)
		key := p.task()
		p.ok("status", "set", key, "development")
		p.ok("status", "advance", key, "--outcome", "fail", "--reason", "mine")
		require.Equal(t, "mine", p.lastHistory("task", key).Rejection)
	})
	t.Run("P9_unknown_outcome", func(t *testing.T) {
		p := p.in(t)
		key := p.task()
		p.ok("status", "set", key, "development")
		p.fails(1, []string{"Unknown outcome 'nope' for status 'development'. Valid outcomes: blocked, fail, on_hold, pass"},
			"status", "advance", key, "--outcome", "nope")
		require.Equal(t, "development", p.status(key))
	})
	t.Run("P9_outcome_on_parking_step", func(t *testing.T) {
		p := p.in(t)
		key := p.task()
		p.ok("status", "set", key, "blocked")
		p.fails(1, []string{"Status 'blocked' has no outcomes (route-based workflow required, or terminal/parking step). Use 'shark status set' to target a status directly."},
			"status", "advance", key, "--outcome", "pass")
		require.Equal(t, "blocked", p.status(key))
	})
}

// A15 C3 (P11): --workdir is accepted only for bug research with a bound
// directory.
func TestB091StatusC3Workdir(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	task := p.task()
	bug := p.create("bug", "create", "B091 workdir")
	const unsupported = "--workdir is only supported when advancing bug research"

	p.fails(1, []string{unsupported}, "status", "advance", task, "--workdir", t.TempDir())
	p.fails(1, []string{unsupported}, "status", "advance", bug, "--workdir", t.TempDir())
	require.Equal(t, "draft", p.status(task))
	require.Equal(t, "draft", p.status(bug))

	p.place(bug, "research")
	p.fails(1, []string{"cannot be bound"}, "status", "advance", bug, "--workdir", t.TempDir())
	require.Equal(t, "research", p.status(bug))
}
