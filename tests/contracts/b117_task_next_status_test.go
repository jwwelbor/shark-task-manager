package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

const b117ForceReason = "administrative override"

func b117Dependent(p *b091Project, prerequisite string) string {
	p.t.Helper()
	return p.create("task", "create", "E01", "F01", "Dependent", "--depends-on", prerequisite)
}

func TestB117C01ForceSelection(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	prerequisite := p.task()
	for _, tc := range []struct {
		name, target, expected string
	}{
		{"canonical direct", "DEVELOPMENT", "development"},
		{"unlisted direct", "completed", "completed"},
		{"automatic", "", "development"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := p.in(t)
			key := b117Dependent(p, prerequisite)
			args := []string{"task", "next-status", key, "--force", "--reason", b117ForceReason}
			if tc.target == "" {
				require.Contains(t, p.ok(args...).out, "Auto-selected next status: development (from 5 options)")
			} else {
				result := p.decode(p.ok(append(args, "--status", tc.target, "--json")...))
				require.Equal(t, tc.expected, result["new_status"])
				require.Equal(t, true, result["transitioned"])
			}
			require.Equal(t, tc.expected, p.status(key))
		})
	}
	t.Run("ordinary rejects until prerequisite is complete", func(t *testing.T) {
		p := p.in(t)
		key := b117Dependent(p, prerequisite)
		p.fails(1, []string{"dependency not met", prerequisite}, "task", "next-status", key, "--status", "development")
		b117AssertNoWrites(p, key, "draft")
		p.place(prerequisite, "completed")
		result := p.decode(p.ok("task", "next-status", key, "--status", "development", "--json"))
		require.Equal(t, "development", result["new_status"])
		require.Equal(t, true, result["transitioned"])
		require.Equal(t, "development", p.status(key))
	})
	b117witness.Record(t, "C01.ForceSelection")
}

func TestB117C02ForceReadOnly(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	blocked := b117Dependent(p, p.task())
	finished := p.task()
	ready := b117Dependent(p, finished)
	p.place(finished, "completed")
	for _, tc := range []struct {
		name, key, message string
		flags              []string
	}{
		{"ready preview", ready, "Preview mode - no changes made", []string{"--preview"}},
		{"blocked preview", blocked, "Preview mode - no changes made", []string{"--preview", "--force"}},
		{"preview precedence", blocked, "Preview mode - no changes made", []string{"--preview", "--status=development", "--force", "--reason=override"}},
		{"preview precedence without reason", blocked, "Preview mode - no changes made", []string{"--preview", "--status=development", "--force"}},
		{"no target", blocked, "Use --status=<name> to specify target status for JSON output", []string{"--force", "--reason=override"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := p.in(t)
			result := p.decode(p.ok(append([]string{"task", "next-status", tc.key, "--json"}, tc.flags...)...))
			require.Equal(t, tc.key, result["task_key"])
			require.Equal(t, "draft", result["current_status"])
			require.Equal(t, "planning", result["current_phase"])
			require.Equal(t, tc.message, result["message"])
			require.Equal(t, false, result["transitioned"])
			require.NotContains(t, result, "new_status")
			require.Equal(t, b117DraftChoices(), result["available_transitions"])
			b117AssertNoWrites(p, tc.key, "draft")
		})
	}
	p.fails(1, []string{"dependency not met"}, "task", "next-status", blocked, "--preview", "--json")
	b117AssertNoWrites(p, blocked, "draft")
	b117witness.Record(t, "C02.ForceReadOnly")
}

func b117DraftChoices() []any {
	return []any{
		map[string]any{"number": float64(1), "status": "development", "description": "Ready for TDD implementation", "phase": "development", "color": "yellow", "agent_types": []any{"developer"}},
		map[string]any{"number": float64(2), "status": "draft", "description": "Task created from feature decomposition", "phase": "planning", "color": "gray"},
		map[string]any{"number": float64(3), "status": "blocked", "description": "External blocker preventing progress", "phase": "blocked", "color": "red"},
		map[string]any{"number": float64(4), "status": "cancelled", "description": "Task abandoned", "phase": "done", "color": "red"},
		map[string]any{"number": float64(5), "status": "on_hold", "description": "Intentionally paused", "phase": "paused", "color": "gray"},
	}
}

func TestB117C05ForcedAuditAndSameTarget(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	blocked := b117Dependent(p, p.task())
	ready := p.task()
	for _, key := range []string{ready, blocked} {
		t.Run("same target "+key, func(t *testing.T) {
			p := p.in(t)
			result := p.decode(p.ok("task", "next-status", key, "--status=draft", "--force", "--json"))
			require.Equal(t, "draft", result["new_status"])
			require.Equal(t, false, result["transitioned"])
			b117AssertNoWrites(p, key, "draft")
		})
	}
	t.Run("missing reason", func(t *testing.T) {
		p := p.in(t)
		p.fails(1, []string{"--force requires --reason"}, "task", "next-status", blocked, "--status=development", "--force")
		b117AssertNoWrites(p, blocked, "draft")
	})

	const doc = "reason.md"
	require.NoError(t, os.WriteFile(filepath.Join(p.dir, doc), []byte(b117ForceReason), 0o600))
	result := p.exec([]string{"SHARK_ACTOR=should-not-be-used"}, "", "task", "next-status", blocked,
		"--status=development", "--force", "--reason", b117ForceReason, "--reason-doc", doc, "--json")
	require.Zero(t, result.code, result.out)
	require.Equal(t, true, p.decode(result)["transitioned"])
	require.Equal(t, "development", p.status(blocked))
	b117AssertForcedAudit(p, blocked)
	b117witness.Record(t, "C05.ForcedAuditAndSameTarget")
}

func b117AssertNoWrites(p *b091Project, key, status string) {
	p.t.Helper()
	require.Equal(p.t, status, p.status(key))
	require.Empty(p.t, p.history("task", key))
	require.Equal(p.t, b117State{Status: status, TaskHistory: 1, TaskCreated: 1}, b117WriteState(p, key))
}

// b117State counts every persisted effect a transition could leave on a task.
type b117State struct {
	Status                                  string
	TaskHistory, TaskCreated, EntityHistory int
	Notes                                   int
}

func b117WriteState(p *b091Project, key string) b117State {
	p.t.Helper()
	state := b117State{Status: p.status(key)}
	db := p.database()
	const task = "(SELECT id FROM tasks WHERE key = ?)"
	require.NoError(p.t, db.QueryRow("SELECT COUNT(*), COUNT(CASE WHEN old_status IS NULL AND notes = 'Task created' THEN 1 END) FROM task_history WHERE task_id = "+task, key).
		Scan(&state.TaskHistory, &state.TaskCreated))
	// Pre-E43-F02: entity_history counts non-creation transitions via from_status IS NOT NULL while state.TaskHistory counts all task_history rows (revisit in E43-F02).
	require.NoError(p.t, db.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = "+task+" AND from_status IS NOT NULL", key).Scan(&state.EntityHistory))
	require.NoError(p.t, db.QueryRow("SELECT COUNT(*) FROM entity_notes WHERE entity_type = 'task' AND entity_id = "+task, key).Scan(&state.Notes))
	return state
}

func b117AssertForcedAudit(p *b091Project, key string) {
	p.t.Helper()
	require.Equal(p.t, []b091History{{From: "draft", To: "development", Notes: b117ForceReason}}, p.history("task", key))
	db := p.database()
	var forced, count int
	// Pre-E43-F02: filter NULL-origin creation rows symmetrically with task_history old_status IS NOT NULL (revisit in E43-F02).
	require.NoError(p.t, db.QueryRow(`SELECT forced, COUNT(*) FROM entity_history WHERE entity_type='task'
		AND entity_id=(SELECT id FROM tasks WHERE key=?) AND from_status IS NOT NULL`, key).Scan(&forced, &count))
	require.Equal(p.t, 1, forced)
	require.Equal(p.t, 1, count)
	var reason string
	require.NoError(p.t, db.QueryRow(`SELECT rejection_reason, forced, COUNT(*) FROM task_history
		WHERE task_id=(SELECT id FROM tasks WHERE key=?) AND old_status IS NOT NULL`, key).Scan(&reason, &forced, &count))
	require.Equal(p.t, b117ForceReason, reason)
	require.Equal(p.t, 1, forced)
	require.Equal(p.t, 1, count)
	// The CLI constructor uses the task repository without an optional note creator.
	require.NoError(p.t, db.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND note_type='rejection'
		AND entity_id=(SELECT id FROM tasks WHERE key=?)`, key).Scan(&count))
	require.Zero(p.t, count)
}
