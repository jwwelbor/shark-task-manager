package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

func TestB117C01ForcedAutomaticParkingUsesOrigin(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	prerequisite := p.task()
	for _, disposition := range []string{"valid", "missing", "invalid"} {
		t.Run(disposition, func(t *testing.T) {
			p := p.in(t)
			key := b117Dependent(p, prerequisite)
			p.place(key, "blocked")
			preview := p.decode(p.ok("task", "next-status", key, "--preview", "--force", "--json"))
			choices := preview["available_transitions"].([]any)
			require.NotEqual(t, "draft", choices[0].(map[string]any)["status"])
			b117SetParkingHistory(t, p, key, disposition)
			before := p.history("task", key)
			beforeState := b117WriteState(p, key)
			args := []string{"task", "next-status", key, "--force", "--reason", b117ForceReason}
			if disposition == "valid" {
				result := p.ok(args...)
				require.Contains(t, result.out, "Auto-selected next status: draft")
				require.Equal(t, "draft", p.status(key))
				require.Len(t, p.history("task", key), len(before)+1)
				return
			}
			p.fails(1, []string{"shark status history " + key}, args...)
			require.Equal(t, "blocked", p.status(key))
			require.Equal(t, before, p.history("task", key))
			require.Equal(t, beforeState, b117WriteState(p, key), "failed parking exit must write no history or notes")
		})
	}
	b117witness.Record(t, "C01.ForcedAutomaticParkingUsesOrigin")
}

func b117SetParkingHistory(t *testing.T, p *b091Project, key, disposition string) {
	t.Helper()
	const predicate = " WHERE entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key=?)"
	const taskPredicate = " WHERE task_id=(SELECT id FROM tasks WHERE key=?)"
	switch disposition {
	case "missing":
		_, err := p.database().Exec("DELETE FROM entity_history"+predicate, key)
		require.NoError(t, err)
		_, err = p.database().Exec("DELETE FROM task_history"+taskPredicate, key)
		require.NoError(t, err)
	case "invalid":
		_, err := p.database().Exec("UPDATE entity_history SET from_status='unknown-source'"+predicate, key)
		require.NoError(t, err)
		_, err = p.database().Exec("UPDATE task_history SET old_status='unknown-source'"+taskPredicate, key)
		require.NoError(t, err)
	}
}

func TestB117C02ForcePreservesUnknownStatusWithNoChoices(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := b117Dependent(p, p.task())
	_, err := p.database().Exec("UPDATE tasks SET status='old-unrecognized-status' WHERE key=?", key)
	require.NoError(t, err)
	result := p.decode(p.ok("task", "next-status", key, "--force", "--status=development", "--reason=override", "--json"))
	require.Equal(t, "No valid transitions from status 'old-unrecognized-status'", result["message"])
	require.Equal(t, false, result["transitioned"])
	require.Nil(t, result["available_transitions"])
	require.NotContains(t, result, "new_status")
	b117AssertNoWrites(p, key, "old-unrecognized-status")
	b117witness.Record(t, "C02.ForcePreservesUnknownStatusWithNoChoices")
}

func TestB117C07ForceHelpDescribesPrerequisitesAndReason(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	help := p.ok("task", "next-status", "--help").out
	require.Contains(t, help, "Bypass workflow validation and unmet task prerequisites")
	require.Contains(t, help, "--preview --force")
	require.Contains(t, help, `--force --reason="Administrative override"`)
	advance := p.ok("status", "advance", "--help").out
	require.Contains(t, advance, "--force-repeat")
	require.NotContains(t, advance, "unmet task prerequisites")
	b117witness.Record(t, "C07.ForceHelpDescribesPrerequisitesAndReason")
}
