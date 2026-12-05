package contracts

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// A forced completion still uses the ordinary transition's auto-unblock path.
func TestB117C05ForcedCompletionPreservesAutoUnblock(t *testing.T) {
	for _, jsonOutput := range []bool{true, false} {
		t.Run(fmt.Sprintf("json=%t", jsonOutput), func(t *testing.T) {
			p := newB091Project(t, b091Binary(t))
			upstream := p.task()
			target := b117Dependent(p, upstream)
			eligible := b117Dependent(p, target)
			manual := b117Dependent(p, target)
			waiting := b117Dependent(p, target)
			db := p.database()
			for _, fixture := range []struct{ key, reason string }{
				{eligible, "Prerequisite task " + target + " was reopened"},
				{manual, "Waiting for a human"},
				{waiting, "Prerequisite task " + target + " was reopened"},
			} {
				_, err := db.Exec("UPDATE tasks SET status='blocked', blocked_reason=?, blocked_at=CURRENT_TIMESTAMP WHERE key=?", fixture.reason, fixture.key)
				require.NoError(t, err)
			}
			_, err := db.Exec("UPDATE tasks SET depends_on=? WHERE key=?", fmt.Sprintf(`["%s","%s"]`, target, upstream), waiting)
			require.NoError(t, err)
			var epicBefore string
			var epicHistoryBefore int
			require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicBefore))
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='epic' AND entity_id=(SELECT id FROM epics WHERE key='E01')").Scan(&epicHistoryBefore))
			args := []string{"task", "next-status", target, "--status=completed", "--force", "--reason", b117ForceReason}
			if jsonOutput {
				args = append(args, "--json")
			}
			result := p.ok(args...)
			if jsonOutput {
				output := p.decode(result)
				require.Equal(t, "Transitioned: draft -> completed (auto-unblocked: "+eligible+")", output["message"])
				require.Equal(t, []any{eligible}, output["auto_unblocked"])
			} else {
				require.Contains(t, result.out, "Auto-unblocked 1 dependent task(s):")
				require.Contains(t, result.out, "  - "+eligible)
				require.NotContains(t, result.out, manual)
				require.NotContains(t, result.out, waiting)
			}
			require.Equal(t, "completed", p.status(target))
			require.Equal(t, "draft", p.status(eligible))
			require.Equal(t, "blocked", p.status(manual))
			require.Equal(t, "blocked", p.status(waiting))
			var reason *string
			require.NoError(t, db.QueryRow("SELECT blocked_reason FROM tasks WHERE key=?", eligible).Scan(&reason))
			require.Nil(t, reason)
			require.NoError(t, db.QueryRow("SELECT blocked_reason FROM tasks WHERE key=?", manual).Scan(&reason))
			require.NotNil(t, reason)
			require.Equal(t, "Waiting for a human", *reason)
			var manualHistory int
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=(SELECT id FROM tasks WHERE key=?) AND old_status IS NOT NULL", manual).Scan(&manualHistory))
			require.Zero(t, manualHistory)
			require.NoError(t, db.QueryRow("SELECT blocked_reason FROM tasks WHERE key=?", waiting).Scan(&reason))
			require.NotNil(t, reason)
			require.Equal(t, "Prerequisite task "+target+" was reopened", *reason)
			var waitingHistory int
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=(SELECT id FROM tasks WHERE key=?) AND old_status IS NOT NULL", waiting).Scan(&waitingHistory))
			require.Zero(t, waitingHistory)
			var oldStatus, newStatus, notes string
			require.NoError(t, db.QueryRow(`SELECT old_status, new_status, notes FROM task_history WHERE task_id=(SELECT id FROM tasks WHERE key=?) AND old_status='blocked'`, eligible).Scan(&oldStatus, &newStatus, &notes))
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
			require.Equal(t, epicBefore, epicAfter)
			require.Equal(t, epicHistoryBefore, epicHistoryAfter)
		})
	}
}
