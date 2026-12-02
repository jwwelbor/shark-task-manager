package integration_test

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// scriptedDispatcher replies with the next canned stdout on each launch and
// records the number of launches.
type scriptedDispatcher struct {
	replies  []string
	launches int
}

func (s *scriptedDispatcher) Name() string { return "scripted" }
func (s *scriptedDispatcher) BuildCommand(runner.DispatchInput) (string, error) {
	return "scripted", nil
}
func (s *scriptedDispatcher) Dispatch(context.Context, runner.DispatchInput) (*runner.DispatchResult, error) {
	reply := s.replies[len(s.replies)-1]
	if s.launches < len(s.replies) {
		reply = s.replies[s.launches]
	}
	s.launches++
	return &runner.DispatchResult{ExitCode: 0, Stdout: reply}, nil
}

// TestB110_RunLoop_ExplicitFailBackwardRouteRecordsReason drives the shipped
// task workflow (development --fail--> draft) through Run and the real
// TaskService: an explicit `fail` outcome carries no caller reason, so before
// B110 the backward guard rejected it and the task never moved. It must move,
// continue (draft -> development), and record the synthesized reason in both
// task_history and entity_history; the continuation then passes to completed.
func TestB110_RunLoop_ExplicitFailBackwardRouteRecordsReason(t *testing.T) {
	env := NewZeroConfigEnv(t)
	defer env.Cleanup()
	ctx := context.Background()
	env.SeedTask(ctx, "IT-E01", "IT-E01-F01", "IT-E01-F01-001", "Implement feature", "development")

	disp := &scriptedDispatcher{replies: []string{"RECOMMENDED OUTCOME: fail", "RECOMMENDED OUTCOME: pass"}}
	env.Dispatchers["anthropic"] = disp

	// Production wiring records the polymorphic entity_history row too.
	entitySvc := env.NewEntityService()
	entitySvc.SetNoteRepo(repository.NewEntityNoteRepository(env.DB))
	entitySvc.SetHistoryRepo(repository.NewEntityHistoryRepository(env.DB))
	taskSvc := services.NewTaskService(repository.NewTaskRepository(env.DB), entitySvc, nil)
	ctrl, err := runner.NewRunController(runner.RunControllerDeps{
		Transitioner: &taskTransitioner{svc: taskSvc},
		Placeholders: &noopPlaceholders{},
		ActionSvc:    env.NewActionService(),
		WorkflowSvc:  env.WorkflowSvc,
		Dispatchers:  env.Dispatchers,
	})
	if err != nil {
		t.Fatalf("NewRunController: %v", err)
	}
	result, err := ctrl.Run(ctx, "IT-E01-F01-001", runner.RunOptions{})
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if result.Outcome != "completed" || result.FinalStatus != "completed" {
		t.Fatalf("outcome=%q final=%q error=%q, want completed/completed", result.Outcome, result.FinalStatus, result.Error)
	}
	if disp.launches != 2 {
		t.Fatalf("launches = %d, want 2 (fail then pass after the continuation)", disp.launches)
	}

	const want = "release outcome: fail"
	for _, table := range []string{"task_history", "entity_history"} {
		var n int
		q := `SELECT COUNT(*) FROM ` + table + ` WHERE rejection_reason = ?`
		if table == "task_history" {
			q += ` AND old_status = 'development' AND new_status = 'draft'`
		} else {
			q += ` AND from_status = 'development' AND to_status = 'draft'`
		}
		if err := env.DB.QueryRowContext(ctx, q, want).Scan(&n); err != nil {
			t.Fatalf("%s query: %v", table, err)
		}
		if n != 1 {
			t.Errorf("%s rows for development->draft with reason %q = %d, want 1", table, want, n)
		}
	}
}
