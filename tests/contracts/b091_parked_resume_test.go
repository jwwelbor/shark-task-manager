package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// b091ResumeCase names an origin that is not the first workable step in sorted
// order, so the pre-repair default cannot produce it by chance.
type b091ResumeCase struct {
	entity, origin, parking string
	create                  []string
	key                     string
}

var b091ResumeCases = []b091ResumeCase{
	{entity: "epic", origin: "design", parking: "blocked", key: "E01"},
	{entity: "feature", origin: "research", parking: "on_hold", key: "E01-F01"},
	{entity: "task", origin: "draft", parking: "blocked", create: []string{"task", "create", "E01", "F01", "Parked"}},
	{entity: "sprint", origin: "closing", parking: "on_hold", create: []string{
		"sprint", "create", "Parked", "--start", "2026-01-01", "--end", "2026-02-01"}},
	{entity: "bug", origin: "development", parking: "blocked", create: []string{"bug", "create", "Parked"}},
	{entity: "change", origin: "development", parking: "on_hold", create: []string{"change", "create", "Parked"}},
	{entity: "tech_debt", origin: "in_progress", parking: "blocked", create: []string{"td", "create", "Parked"}},
}

func (p *b091Project) parked(tc b091ResumeCase) string {
	p.t.Helper()
	key := tc.key
	if tc.create != nil {
		key = p.create(tc.create...)
	}
	p.place(key, tc.origin)
	p.place(key, tc.parking)
	return key
}

// A10 (O1): a plain advance of a parked entity returns it to its origin, for
// every entity type with a parking step.
func TestB091ParkedAdvanceResumesOrigin(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	for _, tc := range b091ResumeCases {
		t.Run(tc.entity, func(t *testing.T) {
			p := p.in(t)
			key := p.parked(tc)
			p.ok("status", "advance", key)
			require.Equal(t, tc.origin, p.status(key))
		})
	}
}

// A8, A10: a chained park, both next-status commands and interactive mode.
func TestB091ParkedResumeSiblings(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	t.Run("chained_park", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCase{origin: "draft", parking: "blocked", create: []string{"task", "create", "E01", "F01", "Chain"}})
		p.place(key, "on_hold")
		p.ok("status", "advance", key)
		require.Equal(t, "draft", p.status(key))
	})
	t.Run("feature_next_status", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCases[1])
		p.ok("feature", "next-status", key)
		require.Equal(t, "research", p.status(key))
	})
	t.Run("epic_next_status", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCases[0])
		p.ok("epic", "next-status", key)
		require.Equal(t, "design", p.status(key))
	})
	for name, interactive := range map[string]bool{"task_next_status": false, "task_next_status_interactive_mode": true} {
		t.Run(name, func(t *testing.T) {
			p := p.in(t)
			p.config(map[string]any{"interactive_mode": interactive})
			key := p.parked(b091ResumeCases[2])
			p.ok("task", "next-status", key)
			require.Equal(t, "draft", p.status(key))
		})
	}
}

// A9, as amended by B096: status set from a parking step accepts only what the
// parked-from step reaches, here development.
func TestB091ParkedStatusSetUnchanged(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := p.parked(b091ResumeCases[4])
	repark := func() {
		p.place(key, "development")
		p.place(key, "blocked")
	}
	for _, target := range []string{"development", "research"} {
		repark()
		p.ok("status", "set", key, target, "--reason", "operator choice")
		require.Equal(t, target, p.status(key))
	}
	repark()
	for target, fragment := range map[string]string{
		"code_review": "validated gate result is required",
		"qa":          "parking exit not allowed",
		"draft":       "parking exit not allowed",
	} {
		p.fails(1, []string{fragment}, "status", "set", key, target, "--reason", "operator choice")
		require.Equal(t, "blocked", p.status(key))
	}
}

// A2, A6: unusable history fails without writing and names the way out.
func TestB091ParkedAdvanceWithoutHistoryFails(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := p.parked(b091ResumeCases[2])
	_, err := p.database().Exec(`DELETE FROM entity_history WHERE entity_type = 'task'
		AND entity_id = (SELECT id FROM tasks WHERE key = ?)`, key)
	require.NoError(t, err)
	_, err = p.database().Exec(`DELETE FROM task_history
		WHERE task_id = (SELECT id FROM tasks WHERE key = ?)`, key)
	require.NoError(t, err)
	for _, command := range [][]string{{"status", "advance", key}, {"task", "next-status", key}} {
		p.fails(1, []string{
			key, `"blocked"`, "shark status history " + key,
			"shark status set " + key + ` <status> --reason "<why>"`,
		}, command...)
		require.Equal(t, "blocked", p.status(key))
		require.Empty(t, p.history("task", key))
	}
}

// A6: the span, the guard consumption row and the --workdir precedence on a
// parked entity.
func TestB091ParkedAdvanceBoundaries(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	t.Run("workdir_rejected_on_parked_bug", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCases[4])
		p.fails(1, []string{"--workdir is only supported when advancing bug research"},
			"status", "advance", key, "--workdir", t.TempDir())
		require.Equal(t, "blocked", p.status(key))
	})
	t.Run("span_and_guard_record_the_origin", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCases[2])
		p.config(map[string]any{
			"advance_guard": map[string]any{"enabled": true},
			"observability": map[string]any{"enabled": true, "tracing_enabled": true, "exporter": "file_jsonl"},
		})
		attrs := b091AdvanceSpan(p, nil, key, "--session", "s1", "--from-status", "blocked")
		require.Equal(t, "draft", attrs["to_status"])
		var outcome string
		require.NoError(t, p.database().QueryRow(`SELECT outcome FROM advance_guard_consumptions
			WHERE entity_type = 'task' AND entity_id = (SELECT id FROM tasks WHERE key = ?)`, key).Scan(&outcome))
		require.Equal(t, "draft", outcome)
	})
}
