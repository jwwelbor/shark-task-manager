package contracts

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A15 C8 (P21, P22): status transitions is read-only.
func TestB091StatusC8Transitions(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := p.task()

	out := p.ok("status", "transitions", key).out
	for _, fragment := range []string{
		"Task: " + key, "Current status: draft (phase: planning)", "Available transitions:", "  1) development",
		"Use 'shark status set " + key + " <status>' or 'shark status advance " + key + "' to transition",
	} {
		require.Contains(t, out, fragment)
	}
	require.Equal(t, false, p.decode(p.ok("status", "transitions", key, "--json"))["transitioned"])
	require.Empty(t, p.history("task", key))
	require.Equal(t, "draft", p.status(key))

	p.fails(1, []string{"Task T-E01-F01-099 not found"}, "status", "transitions", "E01-F01-099")
	p.place(key, "completed")
	require.Contains(t, p.ok("status", "transitions", key).out, "Terminal status - no transitions available")

	p.inlineTaskWorkflow()
	stuck := p.task()
	p.place(stuck, "code_review")
	require.Contains(t, p.ok("status", "transitions", stuck).out, "No valid transitions from current status")
}

// A15 C9 (P23 to P26): status history.
func TestB091StatusC9History(t *testing.T) {
	p := newB091Project(t, b091Binary(t))

	t.Run("P23_change_card_normalized_and_empty", func(t *testing.T) { b091HistoryEmpty(p.in(t)) })
	t.Run("P24_P25_limit_fields_and_table", func(t *testing.T) { b091HistoryRows(p.in(t)) })
	t.Run("P26_errors", func(t *testing.T) {
		p := p.in(t)
		p.fails(1, []string{"Task T-E01-F01-099 not found"}, "status", "history", "E01-F01-099")
		p.fails(1, []string{"failed to get status history"}, "status", "history", "E01-F99")
	})
}

func b091HistoryEmpty(p *b091Project) {
	key := p.create("change", "create", "B091 change")
	decoded := p.decode(p.ok("status", "history", key, "--json"))
	require.Equal(p.t, map[string]any{
		"entity_type": "change", "entity_key": key, "history": []any{}, "total": float64(0),
	}, decoded)
	require.Contains(p.t, p.ok("status", "history", key).out, "No status history found for Change Card "+key)
}

// b091SeedHistory writes 52 rows for a bug; row 51 is the newest.
func b091SeedHistory(p *b091Project, key string) {
	database := p.database()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 52 {
		var from, by, notes any = fmt.Sprintf("s%d", i-1), "seeder", fmt.Sprintf("n%d", i)
		if i == 50 {
			from, by, notes = nil, nil, "auto_reopen: x"
		}
		_, err := database.Exec(`INSERT INTO entity_history
			(entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at)
			VALUES ('bug', (SELECT id FROM bugs WHERE key = ?), ?, ?, ?, ?, 0, ?)`,
			key, from, fmt.Sprintf("s%d", i), by, notes, base.Add(time.Duration(i)*time.Second).Format("2006-01-02 15:04:05"))
		require.NoError(p.t, err)
	}
}

func b091HistoryRows(p *b091Project) {
	key := p.create("bug", "create", "B091 history")
	b091SeedHistory(p, key)
	require.Equal(p.t, float64(50), p.decode(p.ok("status", "history", key, "--json"))["total"])
	require.Equal(p.t, float64(52), p.decode(p.ok("status", "history", key, "--limit=0", "--json"))["total"])

	newest := p.decode(p.ok("status", "history", key, "--limit=1", "--json"))
	require.Equal(p.t, []any{map[string]any{
		"timestamp": "2026-01-01T00:00:51Z", "old_status": "s50", "new_status": "s51",
		"agent": "seeder", "notes": "n51",
	}}, newest["history"])

	table := p.ok("status", "history", key, "--limit=2").out
	for _, fragment := range []string{
		"Status History for Bug " + key + " (2 entries)", "Timestamp", "Old Status", "New Status", "Agent", "Notes",
		"(initial)", "auto_reopen: x [auto-reopen]",
	} {
		require.Contains(p.t, table, fragment)
	}
	rows := p.decode(p.ok("status", "history", key, "--limit=2", "--json"))["history"].([]any)
	require.Equal(p.t, "auto_reopen: x", rows[1].(map[string]any)["notes"])
}
