package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A15 C1 (P1 to P5, P20): the advance guard is wired from config and flags, its
// errors exit 1, and status set never needs a session.
func TestB091StatusC1AdvanceGuard(t *testing.T) {
	p := newB091Project(t, b091Binary(t))

	// Each subtest creates its own task and writes the guard config it needs.
	t.Run("P1_P2_P3_P5_rejections_write_nothing", func(t *testing.T) { b091GuardRejections(p.in(t)) })
	t.Run("P3_matching_tuple_is_consumed", func(t *testing.T) { b091GuardConsumes(p.in(t)) })
	t.Run("P4_P5_P20_replay_and_override", func(t *testing.T) { b091GuardReplay(p.in(t)) })
	t.Run("P1_disabled_guard_needs_no_session", func(t *testing.T) {
		p := p.in(t)
		key := p.guardedTask(map[string]any{"enabled": false})
		p.ok("status", "advance", key)
		require.Equal(t, "development", p.status(key))
	})
}

// guardedTask writes the advance_guard config and returns a new draft task.
func (p *b091Project) guardedTask(guard map[string]any) string {
	p.t.Helper()
	p.config(map[string]any{"advance_guard": guard})
	return p.task()
}

// b091GuardedAdvance is the advance command carrying the matching guard tuple.
func b091GuardedAdvance(key string) []string {
	return []string{"status", "advance", key, "--session", "s1", "--from-status", "draft"}
}

func b091GuardRejections(p *b091Project) {
	key := p.guardedTask(map[string]any{"enabled": true})
	cases := []struct {
		message string
		flags   []string
	}{
		{"failed to transition status: advance guard requires --session for guarded advances", nil},
		{"advance guard requires --from-status for guarded advances", []string{"--session", "s1"}},
		{
			"guarded advance rejected because the entity is no longer at --from-status",
			[]string{"--session", "s1", "--from-status", "development"},
		},
	}
	for _, tc := range cases {
		p.fails(1, []string{tc.message}, append([]string{"status", "advance", key}, tc.flags...)...)
		require.Equal(p.t, "draft", p.status(key))
		require.Empty(p.t, p.history("task", key))
	}
}

func b091GuardConsumes(p *b091Project) {
	key := p.guardedTask(map[string]any{"enabled": true})
	p.ok("status", "advance", key, "--session", " s1 ", "--from-status", " draft ")
	require.Equal(p.t, "development", p.status(key))
	var session, from, outcome string
	err := p.database().QueryRow(`SELECT session_id, from_status, outcome FROM advance_guard_consumptions
		WHERE entity_type = 'task' AND entity_id = (SELECT id FROM tasks WHERE key = ?)`, key).
		Scan(&session, &from, &outcome)
	require.NoError(p.t, err)
	require.Equal(p.t, []string{"s1", "draft", "development"}, []string{session, from, outcome})
}

func b091GuardReplay(p *b091Project) {
	key := p.guardedTask(map[string]any{"enabled": true})
	replay := b091GuardedAdvance(key)
	p.ok(replay...)       // consume the tuple that is then replayed
	p.place(key, "draft") // status set needs no session with the guard on (P20)
	p.fails(1, []string{"guarded advance replay rejected"}, replay...)
	forced := append(append([]string{}, replay...), "--force-repeat", "--reason", "why")
	p.fails(1, []string{"advance guard override is disabled by config"}, forced...)
	require.Equal(p.t, "draft", p.status(key))
	p.config(map[string]any{"advance_guard": map[string]any{"enabled": true, "allow_repeat_with_force": true}})
	p.ok(forced...)
	require.Equal(p.t, "development", p.status(key))
}
