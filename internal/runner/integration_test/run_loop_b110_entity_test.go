package integration_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

const b110ReviewRoute = `version: "1.0"
require_rejection_reason: true
start: planning
steps:
  planning:
    phase: planning
    action: pause
    parking: true
  review:
    phase: review
    action: spawn_agent
    agent: developer
    provider: anthropic
    prompt: "Review the change."
    outcomes:
      fail: planning
      pass: completed
  completed:
    phase: done
    action: archive
    terminal: true
`

func TestB110_BackwardFailAcrossEntityServices(t *testing.T) {
	for _, level := range []string{"feature", "epic", "sprint", "sprint_missing_direction"} {
		t.Run(level, func(t *testing.T) {
			env := NewZeroConfigEnv(t)
			t.Cleanup(env.Cleanup)
			entityLevel := level
			if level == "sprint_missing_direction" {
				entityLevel = "sprint"
			}
			b110Workflow(t, env, entityLevel, b110ReviewRoute)
			tr, key := b110ReviewEntity(t, env, entityLevel)
			backward, err := env.WorkflowSvc.ForLevel(entityLevel).IsBackwardTransition("review", "planning")
			require.NoError(t, err)
			require.True(t, backward, "fixture must exercise a backward route")
			if level == "sprint_missing_direction" {
				wf := env.WorkflowSvc.ForLevel(entityLevel).GetWorkflow()
				_, reviewFound := wf.StatusMetadata["review"]
				_, planningFound := wf.StatusMetadata["planning"]
				require.True(t, reviewFound && planningFound)
				delete(wf.StatusMetadata, "review")
				_, reviewFound = wf.StatusMetadata["review"]
				require.False(t, reviewFound)
				_, err := wf.IsBackwardTransition("review", "planning")
				require.Error(t, err)
			}
			disp := &b110Dispatcher{t: t, replies: []string{failReply}}
			ctrl := newB110Controller(t, env, tr, disp, entityLevel)
			ctx := context.Background()
			result, err := ctrl.Run(ctx, key, runner.RunOptions{EntityType: entityLevel, SessionID: "review-session"})
			require.NoError(t, err)
			b110Observe(t, "entity.backward-stop", b110Stop{"paused", "planning", ""}, b110Stopped(result))
			info, err := tr.GetNextStatus(ctx, key)
			require.NoError(t, err)
			b110Observe(t, "entity.backward-status", "planning", info.CurrentStatus)
			b110ReviewHistory(t, env, entityLevel, key)
		})
	}
}

func b110ReviewEntity(t *testing.T, env *Env, level string) (runner.EntityTransitioner, string) {
	t.Helper()
	const epic, feature, sprint = "IT-E01", "IT-E01-F01", "S001"
	env.SeedTask(context.Background(), epic, feature, b110TaskKey, "Child task", "development")
	b110CLI(t, env)
	switch level {
	case "feature":
		_, err := env.DB.Exec("UPDATE features SET status='review' WHERE key=?", feature)
		require.NoError(t, err)
		return cli.GetFeatureService(), feature
	case "epic":
		_, err := env.DB.Exec("UPDATE epics SET status='review' WHERE key=?", epic)
		require.NoError(t, err)
		return cli.GetEpicService(), epic
	default:
		_, err := env.DB.Exec(`INSERT INTO sprints(key,name,goal,start_date,end_date,status,slug,file_path)
			VALUES (?, 'Test sprint', 'Test goal', '2026-01-01', '2026-01-02', 'review', 'test-sprint', '')`, sprint)
		require.NoError(t, err)
		return cli.GetSprintService(), sprint
	}
}

func b110ReviewHistory(t *testing.T, env *Env, level, key string) {
	t.Helper()
	reason := failReason
	wantNotes := 1
	if level == "sprint" {
		reason = ""
		wantNotes = 0
	}
	query := fmt.Sprintf(`SELECT h.from_status, h.to_status, COALESCE(h.rejection_reason, '')
		FROM entity_history h JOIN %ss e ON h.entity_id=e.id WHERE h.entity_type='%s' AND e.key=? ORDER BY h.id`, level, level)
	b110History(t, env, "entity.backward-audit", query, key, []b110Move{{"review", "planning", reason}})
	b110Observe(t, "entity.backward-note-count", wantNotes, b110Count(t, env, "entity_notes"))
	var historyNotes int
	require.NoError(t, env.DB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type=? AND COALESCE(notes, '') <> ''`, level).Scan(&historyNotes))
	b110Observe(t, "entity.history-notes", 0, historyNotes)
	if wantNotes == 1 {
		var reason string
		require.NoError(t, env.DB.QueryRow("SELECT content FROM entity_notes WHERE entity_type=? AND note_type='rejection'", level).Scan(&reason))
		b110Observe(t, "entity.rejection-note", failReason, reason)
	}
}

const b110SharedRoutes = `version: "1.0"
require_rejection_reason: true
start: draft
steps:
  development:
    phase: development
    action: spawn_agent
    agent: developer
    provider: anthropic
    prompt: "Implement the change."
    outcomes:
      fail: draft
      revise: draft
      pass: completed
  draft:
    phase: planning
    action: pause
    parking: true
  completed:
    phase: done
    action: archive
    terminal: true
`

func TestB110_SharedBackwardDestination(t *testing.T) {
	for _, key := range []string{"fail", "revise"} {
		t.Run(key, func(t *testing.T) {
			env := NewZeroConfigEnv(t)
			t.Cleanup(env.Cleanup)
			b110Workflow(t, env, "task", b110SharedRoutes)
			ctx := context.Background()
			env.SeedTask(ctx, "IT-E01", "IT-E01-F01", b110TaskKey, "Shared route", "development")
			b110CLI(t, env)
			svc := cli.GetTaskService()
			var history []b110Move
			for i := 0; i < 24; i++ {
				_, err := env.DB.Exec("UPDATE tasks SET status='development' WHERE key=?", b110TaskKey)
				require.NoError(t, err)
				tr := &b110Transitioner{EntityTransitioner: svc}
				disp := &b110Dispatcher{t: t, replies: []string{"RECOMMENDED OUTCOME: " + key}}
				result := b110Run(t, ctx, env, tr, disp, "shared-session")
				require.Equal(t, b110Stop{"paused", "draft", ""}, b110Stopped(result))
				require.Len(t, tr.attempts, 1)
				b110Observe(t, "identity.guard-outcome", key, tr.attempts[0].opts.Outcome)
				history = append(history, b110Move{"development", "draft", "release outcome: " + key})
			}
			b110TaskHistory(t, env, "identity.history", history)
		})
	}
}

func TestB110_BackwardDefaultHoldDoesNotSynthesize(t *testing.T) {
	env := NewZeroConfigEnv(t)
	t.Cleanup(env.Cleanup)
	b110Workflow(t, env, "task", strings.Replace(b110SharedRoutes, "revise: draft", "blocked: draft", 1))
	env.SeedTask(context.Background(), "IT-E01", "IT-E01-F01", b110TaskKey, "Backward hold", "development")
	b110CLI(t, env)
	tr := &b110Transitioner{EntityTransitioner: cli.GetTaskService()}
	result := b110Run(t, context.Background(), env, tr, &b110Dispatcher{t: t, replies: []string{"Waiting for evidence."}}, "hold-session")
	require.Len(t, tr.attempts, 1)
	require.ErrorAs(t, tr.attempts[0].err, new(*services.BackwardReasonError))
	b110Observe(t, "hold.backward-options", services.TransitionOptions{
		SessionID: "hold-session", FromStatus: "development", Outcome: "blocked", GuardAdvance: true,
	}, tr.attempts[0].opts)
	b110Observe(t, "hold.backward-failed", "failed", result.Outcome)
	b110Observe(t, "hold.backward-target", "draft", tr.attempts[0].to)
	b110TaskStatus(t, env, "development")
	b110TaskHistory(t, env, "hold.backward-history", nil)
	b110Observe(t, "hold.backward-no-notes", 0, b110Count(t, env, "entity_notes"))
}

func TestB110_ExplicitBackwardBlocked(t *testing.T) {
	env := NewZeroConfigEnv(t)
	t.Cleanup(env.Cleanup)
	b110Workflow(t, env, "task", strings.Replace(b110SharedRoutes, "revise: draft", "blocked: draft", 1))
	env.SeedTask(context.Background(), "IT-E01", "IT-E01-F01", b110TaskKey, "Backward blocked", "development")
	b110CLI(t, env)
	tr := &b110Transitioner{EntityTransitioner: cli.GetTaskService()}
	result := b110Run(t, context.Background(), env, tr, &b110Dispatcher{t: t, replies: []string{"RECOMMENDED OUTCOME: blocked"}}, "blocked-session")
	require.Equal(t, b110Stop{"paused", "draft", ""}, b110Stopped(result))
	require.Len(t, tr.attempts, 1)
	b110Observe(t, "blocked.explicit-outcome", "blocked", tr.attempts[0].opts.Outcome)
	b110TaskHistory(t, env, "blocked.history", []b110Move{{"development", "draft", "release outcome: blocked"}})
}
