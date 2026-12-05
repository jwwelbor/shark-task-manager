package integration_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type b110TaskSetup struct {
	requireReason, guard, creator bool
}

func b110CLI(t *testing.T, env *Env) {
	t.Helper()
	t.Chdir(env.Dir)
	t.Setenv("SHARK_DB_BACKEND", "local")
	t.Setenv("SHARK_DB_URL", env.DBPath)
	t.Setenv("SHARK_AUTH_TOKEN_FILE", "")
	oldConfig := cli.GlobalConfig.ConfigFile
	cli.GlobalConfig.ConfigFile = env.ConfigPath
	config.ClearWorkflowCache()
	cli.ResetServices()
	cli.ResetWorkflowService()
	cli.ResetDB()
	t.Cleanup(func() {
		cli.ResetServices()
		cli.ResetWorkflowService()
		cli.ResetDB()
		cli.GlobalConfig.ConfigFile = oldConfig
	})
	env.WorkflowSvc = cli.GetWorkflowService()
}

func b110TaskFixture(t *testing.T, setup b110TaskSetup) (*Env, *services.TaskService) {
	t.Helper()
	env := NewZeroConfigEnv(t)
	t.Cleanup(env.Cleanup)
	cfg := fmt.Sprintf(`{"require_rejection_reason":%t,"advance_guard":{"enabled":%t}}`, setup.requireReason, setup.guard)
	require.NoError(t, os.WriteFile(env.ConfigPath, []byte(cfg), 0600))
	if !setup.requireReason {
		shipped, err := sharkdata.ReadEmbedded("workflow/task.yaml")
		require.NoError(t, err)
		b110Workflow(t, env, "task", "require_rejection_reason: false\n"+string(shipped))
	}
	env.SeedTask(context.Background(), "IT-E01", "IT-E01-F01", b110TaskKey, "Implement feature", "development")
	b110CLI(t, env)
	if !setup.creator {
		return env, cli.GetTaskService()
	}
	// The CLI provides no creator. Exercise the same aggregate transition
	// dependencies with the repository's optional creator enabled.
	repo := repository.NewTaskRepository(env.DB)
	svc := services.NewTaskService(repo, cli.GetEntityService(), nil)
	svc.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(
		repository.NewProgressMutationRepository(), env.WorkflowSvc))
	return env, svc
}

func b110Workflow(t *testing.T, env *Env, level, yaml string) {
	t.Helper()
	rel := "shark-data/workflow/"
	dir := filepath.Join(env.Dir, rel)
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, level+".yaml"), []byte(yaml), 0600))
	require.NoError(t, patchConfigWorkflowRef(env.ConfigPath, rel))
}

func TestB110_TaskAggregateAudit(t *testing.T) {
	for _, tc := range []struct {
		name           string
		guard, creator bool
	}{
		{"unguarded_production", false, false}, {"guarded_production", true, false},
		{"unguarded_creator", false, true}, {"guarded_creator", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true, guard: tc.guard, creator: tc.creator})
			opts := services.TransitionOptions{Outcome: "fail", SynthesizeBackwardReason: "fail",
				FromStatus: "development", SessionID: "audit-session", GuardAdvance: tc.guard}
			result, err := svc.TransitionStatus(context.Background(), b110TaskKey, "draft", opts)
			require.NoError(t, err)
			b110Observe(t, "task.audit-result", b110Move{"development", "draft", failReason},
				b110Move{result.FromStatus, result.ToStatus, result.Reason})
			require.True(t, result.IsBackward && result.Transitioned)
			b110TaskStatus(t, env, "draft")
			b110TaskHistory(t, env, "task.audit-history", []b110Move{{"development", "draft", failReason}})
			if tc.creator {
				b110TaskNote(t, env, failReason)
			} else {
				b110Observe(t, "task.no-creator", 0, b110Count(t, env, "entity_notes"))
			}
			wantLedger := 0
			if tc.guard {
				wantLedger = 1
			}
			b110Observe(t, "task.audit-ledger", wantLedger, b110Count(t, env, "advance_guard_consumptions"))
		})
	}
}

func TestB110_TaskAggregateAuditFailureRollsBack(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true, guard: true, creator: true})
	// The trigger rejects the second history insert after the first history,
	// status, guard tuple and note are visible in the same transaction.
	_, err := env.DB.Exec(`CREATE TRIGGER b110_reject_audit BEFORE INSERT ON entity_history
		WHEN NEW.entity_type='task' AND NEW.from_status='development' AND NEW.to_status='draft'
		AND EXISTS (SELECT 1 FROM tasks WHERE id=NEW.entity_id AND status='draft')
		AND EXISTS (SELECT 1 FROM task_history WHERE task_id=NEW.entity_id AND rejection_reason='release outcome: fail')
		AND EXISTS (SELECT 1 FROM entity_notes WHERE entity_type='task' AND entity_id=NEW.entity_id
			AND note_type='rejection' AND content='release outcome: fail')
		AND EXISTS (SELECT 1 FROM advance_guard_consumptions WHERE entity_type='task' AND entity_id=NEW.entity_id
			AND session_id='rollback-session' AND from_status='development' AND outcome='fail')
		BEGIN SELECT RAISE(ABORT, 'B110 audit sink rejected after pending writes'); END`)
	require.NoError(t, err)
	tr := &b110Transitioner{EntityTransitioner: svc}
	result := b110Run(t, context.Background(), env, tr, &b110Dispatcher{t: t, replies: []string{failReply}}, "rollback-session")
	require.Len(t, tr.attempts, 1)
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, tr.attempts[0].err, &sqliteErr)
	require.Equal(t, sqlite3.SQLITE_CONSTRAINT_TRIGGER, sqliteErr.Code())
	b110Observe(t, "task.audit-fails", b110Stop{"failed", "development", "transition to draft failed: " + tr.attempts[0].err.Error()}, b110Stopped(result))
	b110TaskStatus(t, env, "development")
	b110Observe(t, "task.rollback", [4]int{}, [4]int{
		b110Count(t, env, "task_history"), b110Count(t, env, "entity_history"),
		b110Count(t, env, "entity_notes"), b110Count(t, env, "advance_guard_consumptions"),
	})
}

func TestB110_TaskReasonPolicyOff(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{})
	ctx := context.Background()
	require.False(t, env.WorkflowSvc.ForLevel("task").GetWorkflow().RequireRejectionReason)
	result, err := svc.TransitionStatus(ctx, b110TaskKey, "draft", services.TransitionOptions{Outcome: "fail", SynthesizeBackwardReason: "fail"})
	require.NoError(t, err)
	require.Equal(t, failReason, result.Reason)
	_, err = svc.TransitionStatus(ctx, b110TaskKey, "development", services.TransitionOptions{})
	require.NoError(t, err)
	result, err = svc.TransitionStatus(ctx, b110TaskKey, "draft", services.TransitionOptions{})
	require.NoError(t, err)
	require.True(t, result.IsBackward && result.Transitioned)
	require.Empty(t, result.Reason)
	b110TaskStatus(t, env, "draft")
	b110TaskHistory(t, env, "task.policy-off", []b110Move{
		{"development", "draft", failReason}, {"draft", "development", ""}, {"development", "draft", ""},
	})
}

type b110Move struct{ from, to, reason string }

func b110TaskHistory(t *testing.T, env *Env, clause string, moves []b110Move) {
	t.Helper()
	b110History(t, env, clause+".task", `SELECT h.old_status, h.new_status, COALESCE(h.rejection_reason, '')
		FROM task_history h JOIN tasks t ON h.task_id=t.id WHERE t.key=? ORDER BY h.id`, b110TaskKey, moves)
	b110History(t, env, clause+".entity", `SELECT h.from_status, h.to_status, COALESCE(h.rejection_reason, '')
		FROM entity_history h JOIN tasks t ON h.entity_id=t.id WHERE h.entity_type='task' AND t.key=? ORDER BY h.id`, b110TaskKey, moves)
	var nonempty int
	require.NoError(t, env.DB.QueryRow(`SELECT COUNT(*) FROM entity_history h JOIN tasks t ON h.entity_id=t.id WHERE h.entity_type='task' AND t.key=? AND COALESCE(h.notes, '') <> ''`, b110TaskKey).Scan(&nonempty))
	b110Observe(t, clause+".entity-notes", 0, nonempty)
}

func b110History(t *testing.T, env *Env, clause, query, key string, want []b110Move) {
	t.Helper()
	rows, err := env.DB.Query(query, key)
	require.NoError(t, err)
	defer rows.Close()
	var got []b110Move
	for rows.Next() {
		var move b110Move
		require.NoError(t, rows.Scan(&move.from, &move.to, &move.reason))
		got = append(got, move)
	}
	require.NoError(t, rows.Err())
	b110Observe(t, clause, want, got)
}

func b110TaskStatus(t *testing.T, env *Env, want string) {
	t.Helper()
	var status string
	require.NoError(t, env.DB.QueryRow("SELECT status FROM tasks WHERE key=?", b110TaskKey).Scan(&status))
	b110Observe(t, "task.stored-status", want, status)
}

func b110Count(t *testing.T, env *Env, table string) int {
	t.Helper()
	var count int
	require.NoError(t, env.DB.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
	return count
}

func b110TaskNote(t *testing.T, env *Env, reason string) {
	t.Helper()
	var taskID, historyID int64
	require.NoError(t, env.DB.QueryRow(`SELECT t.id,h.id FROM task_history h JOIN tasks t ON h.task_id=t.id
		WHERE t.key=? AND h.old_status='development' AND h.new_status='draft'`, b110TaskKey).Scan(&taskID, &historyID))
	rejections, err := repository.NewEntityNoteRepository(env.DB).GetRejectionHistory(context.Background(), "task", taskID)
	require.NoError(t, err)
	b110Observe(t, "task.single-note", 1, b110Count(t, env, "entity_notes"))
	require.Len(t, rejections, 1)
	b110Observe(t, "task.note-link", historyID, rejections[0].HistoryID)
	b110Observe(t, "task.note-content", b110Move{"development", "draft", reason},
		b110Move{rejections[0].FromStatus, rejections[0].ToStatus, rejections[0].Reason})
}

func TestB110_TaskManualReasonPolicy(t *testing.T) {
	env, svc := b110TaskFixture(t, b110TaskSetup{requireReason: true})
	ctx := context.Background()
	_, err := svc.TransitionStatus(ctx, b110TaskKey, "draft", services.TransitionOptions{})
	require.ErrorAs(t, err, new(*services.BackwardReasonError))
	_, err = svc.TransitionStatus(ctx, b110TaskKey, "draft", services.TransitionOptions{Force: true})
	require.ErrorIs(t, err, services.ErrForceReasonRequired)
	b110TaskStatus(t, env, "development")
	b110TaskHistory(t, env, "manual.rejected", nil)
	b110Observe(t, "manual.no-audit-side-effects", [2]int{}, [2]int{
		b110Count(t, env, "entity_notes"), b110Count(t, env, "advance_guard_consumptions"),
	})

	result, err := svc.TransitionStatus(ctx, b110TaskKey, "draft", services.TransitionOptions{
		Reason: "mine", Outcome: "fail", SynthesizeBackwardReason: "fail",
	})
	require.NoError(t, err)
	b110Observe(t, "manual.explicit-reason", "mine", result.Reason)
	b110TaskStatus(t, env, "draft")
	b110TaskHistory(t, env, "manual.accepted", []b110Move{{"development", "draft", "mine"}})
}
