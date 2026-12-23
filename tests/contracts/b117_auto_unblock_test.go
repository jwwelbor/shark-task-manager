package contracts

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

type b117UnblockFixture struct {
	target, eligible, manual, waiting string
	epicBefore                        string
	epicHistoryBefore                 int
}

func b117PrepareUnblockFixture(t *testing.T, p *b091Project, db *sql.DB) b117UnblockFixture {
	t.Helper()
	upstream := p.task()
	f := b117UnblockFixture{target: b117Dependent(p, upstream)}
	f.eligible, f.manual, f.waiting = b117Dependent(p, f.target), b117Dependent(p, f.target), b117Dependent(p, f.target)
	for _, fixture := range []struct{ key, reason string }{
		{f.eligible, "Prerequisite task " + f.target + " was reopened"},
		{f.manual, "Waiting for a human"},
		{f.waiting, "Prerequisite task " + f.target + " was reopened"},
	} {
		_, err := db.Exec("UPDATE tasks SET status='blocked', blocked_reason=?, blocked_at=CURRENT_TIMESTAMP WHERE key=?", fixture.reason, fixture.key)
		require.NoError(t, err)
	}
	_, err := db.Exec("UPDATE tasks SET depends_on=? WHERE key=?", fmt.Sprintf(`["%s","%s"]`, f.target, upstream), f.waiting)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&f.epicBefore))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='epic' AND entity_id=(SELECT id FROM epics WHERE key='E01')").Scan(&f.epicHistoryBefore))
	return f
}

func b117AssertUnblockState(t *testing.T, p *b091Project, db *sql.DB, f b117UnblockFixture) {
	t.Helper()
	require.Equal(t, "completed", p.status(f.target))
	require.Equal(t, "draft", p.status(f.eligible))
	for _, fixture := range []struct{ key, reason string }{{f.manual, "Waiting for a human"}, {f.waiting, "Prerequisite task " + f.target + " was reopened"}} {
		require.Equal(t, "blocked", p.status(fixture.key))
		var reason string
		require.NoError(t, db.QueryRow("SELECT blocked_reason FROM tasks WHERE key=?", fixture.key).Scan(&reason))
		require.Equal(t, fixture.reason, reason)
		var count int
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key=?) AND from_status IS NOT NULL", fixture.key).Scan(&count))
		require.Zero(t, count)
	}
	var reason *string
	require.NoError(t, db.QueryRow("SELECT blocked_reason FROM tasks WHERE key=?", f.eligible).Scan(&reason))
	require.Nil(t, reason)
	var oldStatus, newStatus, notes string
	require.NoError(t, db.QueryRow(`SELECT from_status, to_status, notes FROM entity_history WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key=?) AND from_status='blocked'`, f.eligible).Scan(&oldStatus, &newStatus, &notes))
	require.Equal(t, "blocked", oldStatus)
	require.Equal(t, "draft", newStatus)
	require.Equal(t, "Auto-unblocked: all dependencies satisfied", notes)
	var progress float64
	require.NoError(t, db.QueryRow("SELECT progress_pct FROM features WHERE key='E01-F01'").Scan(&progress))
	require.InDelta(t, 20.0, progress, 0.001)
	var epicAfter string
	var epicHistoryAfter int
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicAfter))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='epic' AND entity_id=(SELECT id FROM epics WHERE key='E01')").Scan(&epicHistoryAfter))
	require.Equal(t, f.epicBefore, epicAfter)
	require.Equal(t, f.epicHistoryBefore, epicHistoryAfter)
}

// A forced completion still uses the ordinary transition's auto-unblock path.
func TestB117C05ForcedCompletionPreservesAutoUnblock(t *testing.T) {
	for _, jsonOutput := range []bool{true, false} {
		t.Run(fmt.Sprintf("json=%t", jsonOutput), func(t *testing.T) {
			p := newB091Project(t, b091Binary(t))
			db := p.database()
			f := b117PrepareUnblockFixture(t, p, db)
			args := []string{"task", "next-status", f.target, "--status=completed", "--force", "--reason", b117ForceReason}
			if jsonOutput {
				args = append(args, "--json")
			}
			result := p.ok(args...)
			if jsonOutput {
				output := p.decode(result)
				require.Equal(t, "Transitioned: draft -> completed (auto-unblocked: "+f.eligible+")", output["message"])
				require.Equal(t, []any{f.eligible}, output["auto_unblocked"])
			} else {
				require.Contains(t, result.out, "Auto-unblocked 1 dependent task(s):")
				require.Contains(t, result.out, "  - "+f.eligible)
				require.NotContains(t, result.out, f.manual)
				require.NotContains(t, result.out, f.waiting)
			}
			b117AssertUnblockState(t, p, db, f)
		})
	}
}
