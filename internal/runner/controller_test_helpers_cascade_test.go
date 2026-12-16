package runner

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// Cascade and Question helpers extracted from controller_test.go so the
// RunController tests stay within the funlen/gocyclo limits.

// --- BlockedCandidatePausesBeforeDispatchWork_TC307_TC308 --------------------

// ctlBlockedCalls counts work a blocked candidate must never trigger.
type ctlBlockedCalls struct{ placeholder, action, dispatch int }

func (c *ctlBlockedCalls) requireNone(t *testing.T) {
	t.Helper()
	if c.placeholder != 0 || c.action != 0 || c.dispatch != 0 {
		t.Fatalf("blocked run placeholder/action/dispatch calls = %d/%d/%d, want 0/0/0", c.placeholder, c.action, c.dispatch)
	}
}

// ctlNewBlockedCandidateController wires a controller whose Question blocker
// reports a blocked feature and whose other collaborators count their calls.
func ctlNewBlockedCandidateController(t *testing.T) (*RunController, *ctlBlockedCalls) {
	t.Helper()
	calls := &ctlBlockedCalls{}
	controller := ctlNewRunController(t, RunControllerDeps{
		Transitioner: &MockTransitioner{GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return &services.NextStatusInfo{CurrentStatus: "active"}, nil
		}},
		Placeholders: &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
			calls.placeholder++
			return nil, errors.New("blocked run must not generate placeholders")
		}},
		ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
			calls.action++
			return nil, errors.New("blocked run must not resolve action")
		}},
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			calls.dispatch++
			return nil, errors.New("blocked run must not dispatch worker")
		}}},
		QuestionBlocker: mockQuestionBlocker{check: func(_ context.Context, entityType models.EntityType, key string) (*services.QuestionBlock, error) {
			if entityType != models.EntityTypeFeature || key != "E39-F03" {
				t.Fatalf("blocker candidate = %s %s, want feature E39-F03", entityType, key)
			}
			return &services.QuestionBlock{QuestionKey: "Q001", Summary: "Choose", ResolutionOwner: "owner", CurrentResponder: "alice"}, nil
		}},
	})
	return controller, calls
}

// --- Question response handoff ----------------------------------------------

const ctlQuestionResponseStdout = "QUESTION_RESPONSE_JSON: {\"summary\":\"approved\",\"evidence_pointer\":\"docs/spec.md\"}"

// ctlQuestionResponderDeps wires a responder dispatch whose worker returns a
// bounded Question response persisted via persister.
func ctlQuestionResponderDeps(transitioner EntityTransitioner, persister QuestionResponsePersister) RunControllerDeps {
	return RunControllerDeps{
		Transitioner: transitioner,
		Placeholders: &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
			return map[string]string{"current_responder": "alice"}, nil
		}},
		ActionSvc:   ctlActionSvc(config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "responder"}),
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 0, Stdout: ctlQuestionResponseStdout}, nil
		}}},
		QuestionResponses: persister,
	}
}

// ctlNewQuestionHandoffController wires the in-memory Question handoff flow:
// persisting alice's response moves *state to "answering".
func ctlNewQuestionHandoffController(t *testing.T, state *string, persisted *[]QuestionResponseHandoff, transitionCalls *int) *RunController {
	t.Helper()
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return ctlNextInfo(*state, "answering"), nil
		},
		TransitionStatusFunc: func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
			*transitionCalls++
			return &services.TransitionResult{ToStatus: "answering"}, nil
		},
	}
	persister := QuestionResponsePersisterFunc(func(_ context.Context, handoff QuestionResponseHandoff) error {
		*persisted = append(*persisted, handoff)
		*state = "answering" // Alice's committed response makes bob eligible after release.
		return nil
	})
	return ctlNewRunController(t, ctlQuestionResponderDeps(transitioner, persister))
}

// ctlRequireAliceHandoff asserts exactly one persisted handoff from alice.
func ctlRequireAliceHandoff(t *testing.T, persisted []QuestionResponseHandoff) {
	t.Helper()
	if len(persisted) != 1 {
		t.Fatalf("persisted handoffs = %d, want 1", len(persisted))
	}
	if got := persisted[0]; got.Key != "Q001" || got.SessionID != "session-alice" || got.Responder != "alice" || got.Summary != "approved" || got.EvidencePointer != "docs/spec.md" {
		t.Fatalf("handoff = %+v", got)
	}
}

// ctlQuestionLifecycleEnv is a real Question/claim/SQLite environment with a
// question claimed by alice.
type ctlQuestionLifecycleEnv struct {
	questionSvc *services.QuestionService
	claimSvc    *services.ClaimService
	key         string
	sessionID   string
}

func ctlSeedQuestionLifecycle(t *testing.T, ctx context.Context) *ctlQuestionLifecycleEnv {
	t.Helper()
	sqlDB, err := db.InitDB(filepath.Join(t.TempDir(), "question-runner.db"))
	if err != nil {
		t.Fatalf("InitDB() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	repoDB := repository.NewDB(sqlDB)
	questionSvc, err := services.NewQuestionService(repository.NewQuestionRepository(repoDB))
	if err != nil {
		t.Fatalf("NewQuestionService() error = %v", err)
	}
	question, err := questionSvc.CreateQuestion(ctx, services.CreateQuestionInput{Title: "Runner response", Summary: "Route one responder", Requester: "test"})
	if err != nil {
		t.Fatalf("CreateQuestion() error = %v", err)
	}
	if _, err := questionSvc.ConfigureWorkflow(ctx, services.ConfigureWorkflowInput{Key: question.Key, ResolutionOwner: "owner", Responders: []string{"alice", "bob"}}); err != nil {
		t.Fatalf("ConfigureWorkflow() error = %v", err)
	}
	claimSvc := services.NewClaimService(claimrepo.NewRepository(repoDB), nil)
	questionSvc.SetClaimReader(claimSvc)
	claim, err := claimSvc.Claim(ctx, services.ClaimInput{EntityType: string(models.EntityTypeQuestion), EntityKey: question.Key, ClaimedBy: "alice"})
	if err != nil {
		t.Fatalf("Claim(alice) error = %v", err)
	}
	return &ctlQuestionLifecycleEnv{questionSvc: questionSvc, claimSvc: claimSvc, key: question.Key, sessionID: claim.SessionID}
}

// persister records the handoff through the real Question service.
func (e *ctlQuestionLifecycleEnv) persister() QuestionResponsePersister {
	return QuestionResponsePersisterFunc(func(ctx context.Context, handoff QuestionResponseHandoff) error {
		_, err := e.questionSvc.RecordResponse(ctx, services.RecordQuestionResponseInput{Key: handoff.Key, SessionID: handoff.SessionID, Responder: handoff.Responder, Summary: handoff.Summary, EvidencePointer: handoff.EvidencePointer})
		return err
	})
}

// requireBobRoutedAfterAlice asserts alice's response is persisted and bob is
// the sole current responder once alice's lease has been released.
func (e *ctlQuestionLifecycleEnv) requireBobRoutedAfterAlice(t *testing.T, ctx context.Context) {
	t.Helper()
	persisted, err := e.questionSvc.GetQuestion(ctx, e.key)
	if err != nil {
		t.Fatalf("GetQuestion() error = %v", err)
	}
	state, err := models.DecodeQuestionState(persisted.ContextData)
	if err != nil || state == nil {
		t.Fatalf("DecodeQuestionState() = %#v, %v", state, err)
	}
	if state.CurrentResponder() != "bob" || len(state.Responses) != 1 || state.Responses[0].Responder != "alice" {
		t.Fatalf("persisted Question state = %#v, want alice response and bob current", state)
	}
	next, err := e.questionSvc.GetNextStatus(ctx, e.key)
	if err != nil {
		t.Fatalf("GetNextStatus() error = %v", err)
	}
	if next.IsClaimed || next.CurrentStatus != "answering" {
		t.Fatalf("next after alice release = %#v, want unclaimed answering for bob", next)
	}
}

// --- Progress reporting -----------------------------------------------------

func ctlRequireIterationUpdate(t *testing.T, got RunProgress) {
	t.Helper()
	if got.Phase != "iteration" || got.Iteration != 1 || got.Status != "in_triage" || got.EntityKey != "E07-F01" {
		t.Errorf("iteration update = %#v", got)
	}
}

func ctlRequireActionUpdate(t *testing.T, got RunProgress) {
	t.Helper()
	if got.Phase != "action" || got.Action != config.ActionWaitForTriage || got.AgentType != "scrum" || got.Provider != "codex" {
		t.Errorf("action update = %#v", got)
	}
}

// --- CascadeAction_RunsDispatchableChildrenAndAutoAdvancesParent -------------

// ctlAutoAdvanceRunChild stubs RunChild, verifying the child is a task.
func ctlAutoAdvanceRunChild(t *testing.T, called *bool) CascadeChildRunner {
	return func(ctx context.Context, childType, key string, opts RunOptions) (*RunResult, error) {
		*called = true
		if childType != "task" {
			t.Fatalf("runChild childType=%s, want task", childType)
		}
		if key != "E07-F01-T01" {
			t.Fatalf("runChild key=%s, want E07-F01-T01", key)
		}
		if opts.EntityType != "task" {
			t.Fatalf("runChild opts.EntityType=%s, want task", opts.EntityType)
		}
		return &RunResult{
			EntityKey:   key,
			FinalStatus: "done",
			Outcome:     "completed",
			Stages: []StageLog{{
				Status:   "active",
				Action:   config.ActionSpawnAgent,
				Duration: time.Millisecond,
			}},
			StagesCompleted: 1,
		}, nil
	}
}

// ctlNewCascadeAutoAdvanceController wires a cascade parent with one task
// child that is terminal once *called is set.
func ctlNewCascadeAutoAdvanceController(t *testing.T, called *bool) *RunController {
	t.Helper()
	cascadeSvc := &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(ctx context.Context, entityType, key string) (services.CascadeChildrenState, error) {
			if *called {
				return services.CascadeChildrenState{
					TotalChildren:       1,
					NonTerminalChildren: 0,
				}, nil
			}
			return services.CascadeChildrenState{
				Children:            []services.CascadeChild{{Key: "E07-F01-T01", EntityType: "task"}},
				TotalChildren:       1,
				NonTerminalChildren: 1,
			}, nil
		},
	}
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: ctlTransitioner(func() *services.NextStatusInfo { return ctlNextInfo("active", "completed") }),
		Placeholders: &MockPlaceholderGen{},
		ActionSvc:    ctlActionSvc(config.PopulatedAction{Action: config.ActionCascade, Instruction: "Cascade to ready children"}),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"": &MockDispatcher{}},
		ChildrenSvc:  cascadeSvc,
		RunChild:     ctlAutoAdvanceRunChild(t, called),
	})
	if err != nil {
		t.Fatalf("makeController: NewRunController failed: %v", err)
	}
	return ctrl
}

// ctlRequireCascadeAutoAdvanced asserts the child stage plus the parent
// advance_status stage were recorded and the parent completed.
func ctlRequireCascadeAutoAdvanced(t *testing.T, result *RunResult) {
	t.Helper()
	if result.Outcome != "completed" {
		t.Errorf("expected Outcome=completed, got %s", result.Outcome)
	}
	if result.FinalStatus != "completed" {
		t.Errorf("expected FinalStatus=completed, got %s", result.FinalStatus)
	}
	if result.StagesCompleted != 2 {
		t.Fatalf("expected 2 stages completed, got %d", result.StagesCompleted)
	}
	if len(result.Stages) != 2 {
		t.Fatalf("expected 2 recorded stages, got %d", len(result.Stages))
	}
	if result.Stages[0].Action != config.ActionSpawnAgent {
		t.Errorf("expected first stage action=%s, got %s", config.ActionSpawnAgent, result.Stages[0].Action)
	}
	if result.Stages[1].Action != config.ActionAdvanceStatus {
		t.Errorf("expected second stage action=%s, got %s", config.ActionAdvanceStatus, result.Stages[1].Action)
	}
}

// --- CascadeStagesCarryEntityKey --------------------------------------------

// ctlEchoDispatchers returns an anthropic dispatcher that echoes the entity key.
func ctlEchoDispatchers() map[string]AgentDispatcher {
	return map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(ctx context.Context, input DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{
				ExitCode: 0,
				Stdout:   "output for " + input.EntityKey,
				Duration: time.Millisecond,
				Command:  "claude -p " + input.EntityKey,
			}, nil
		},
	}}
}

// ctlRealChildRunner mirrors production wiring (internal/cli/commands/run.go):
// it constructs a real child RunController per child and calls its Run().
func ctlRealChildRunner(t *testing.T, dispatchers map[string]AgentDispatcher) CascadeChildRunner {
	childTransitioner := ctlTransitioner(func() *services.NextStatusInfo { return ctlNextInfo("active", "completed") })
	childActionSvc := ctlActionSvc(config.PopulatedAction{
		Action:      config.ActionSpawnAgent,
		AgentType:   "developer",
		Provider:    "anthropic",
		Instruction: "do work",
	})
	return func(ctx context.Context, childType, key string, childOpts RunOptions) (*RunResult, error) {
		childCtrl, err := NewRunController(RunControllerDeps{
			Transitioner: childTransitioner,
			Placeholders: &MockPlaceholderGen{},
			ActionSvc:    childActionSvc,
			WorkflowSvc:  defaultWorkflowSvc(),
			Dispatchers:  dispatchers,
		})
		if err != nil {
			t.Fatalf("build child controller for %s: %v", key, err)
		}
		childOpts.EntityType = childType
		return childCtrl.Run(ctx, key, childOpts)
	}
}

// ctlNewCascadeParent wires a cascade parent whose children run through real
// child controllers sharing dispatchers.
func ctlNewCascadeParent(t *testing.T, dispatchers map[string]AgentDispatcher, childKeys []string) *RunController {
	t.Helper()
	cascadeSvc := &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(ctx context.Context, entityType, key string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{
				Children: []services.CascadeChild{
					{Key: childKeys[0], EntityType: "task"},
					{Key: childKeys[1], EntityType: "task"},
				},
				TotalChildren:       2,
				NonTerminalChildren: 2,
			}, nil
		},
	}
	parentTransitioner := &MockTransitioner{
		GetNextStatusFunc: func(ctx context.Context, key string) (*services.NextStatusInfo, error) {
			return &services.NextStatusInfo{CurrentStatus: "active", IsTerminal: false}, nil
		},
	}
	return ctlNewRunController(t, RunControllerDeps{
		Transitioner: parentTransitioner,
		Placeholders: &MockPlaceholderGen{},
		ActionSvc:    ctlActionSvc(config.PopulatedAction{Action: config.ActionCascade}),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		ChildrenSvc:  cascadeSvc,
		RunChild:     ctlRealChildRunner(t, dispatchers),
	})
}

// ctlRequireStagesTaggedByChild asserts each child's flattened spawn_agent
// stage is tagged with that child's own entity key (never empty, never the
// other child's, never the parent's).
func ctlRequireStagesTaggedByChild(t *testing.T, result *RunResult, childKeys []string) {
	t.Helper()
	byKey := map[string]int{}
	for _, stage := range result.Stages {
		if stage.Action != config.ActionSpawnAgent {
			continue
		}
		byKey[stage.EntityKey]++
	}
	for _, key := range childKeys {
		if byKey[key] != 1 {
			t.Errorf("expected exactly 1 spawn_agent stage tagged EntityKey=%s, got %d (all stages: %#v)", key, byKey[key], result.Stages)
		}
	}
	if got := byKey[""]; got != 0 {
		t.Errorf("expected 0 stages with empty EntityKey, got %d (all stages: %#v)", got, result.Stages)
	}
}

// --- CascadeFallsThroughBlockedChild_TC308 ----------------------------------

// ctlBlockedFirstChildRunner parks E39-F03 behind a Question and completes
// E39-F04, flagging *secondChildRan.
func ctlBlockedFirstChildRunner(t *testing.T, secondChildRan *bool) CascadeChildRunner {
	return func(_ context.Context, _ string, key string, _ RunOptions) (*RunResult, error) {
		switch key {
		case "E39-F03":
			return &RunResult{EntityKey: key, Outcome: "paused", QuestionBlock: &services.QuestionBlock{QuestionKey: "Q001", Summary: "Gate", ResolutionOwner: "owner", CurrentResponder: "alice"}}, nil
		case "E39-F04":
			*secondChildRan = true
			return &RunResult{EntityKey: key, FinalStatus: "completed", Outcome: "completed"}, nil
		default:
			t.Fatalf("unexpected cascade child %q", key)
			return nil, nil
		}
	}
}

// ctlNewBlockedFirstChildController wires an epic cascade over two features
// where the first is Question-blocked.
func ctlNewBlockedFirstChildController(t *testing.T, secondChildRan *bool) *RunController {
	t.Helper()
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			if *secondChildRan {
				return &services.NextStatusInfo{CurrentStatus: "in_review"}, nil
			}
			return &services.NextStatusInfo{CurrentStatus: "active"}, nil
		},
	}
	return ctlNewRunController(t, RunControllerDeps{
		Transitioner: transitioner,
		Placeholders: &MockPlaceholderGen{},
		ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			if status == "in_review" {
				return &config.PopulatedAction{Action: config.ActionPause}, nil
			}
			return &config.PopulatedAction{Action: config.ActionCascade}, nil
		}},
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"": &MockDispatcher{},
		},
		ChildrenSvc: &MockCascadeChildrenService{DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{Children: []services.CascadeChild{
				{Key: "E39-F03", EntityType: models.EntityTypeFeature},
				{Key: "E39-F04", EntityType: models.EntityTypeFeature},
			}, TotalChildren: 2, NonTerminalChildren: 2}, nil
		}},
		RunChild: ctlBlockedFirstChildRunner(t, secondChildRan),
	})
}

// --- CascadeAction_PropagatesChildFailure -----------------------------------

// ctlNewFailingChildCascadeController wires a cascade parent whose only child
// fails; *parentTransitioned flags any parent status transition.
func ctlNewFailingChildCascadeController(t *testing.T, parentTransitioned *bool) *RunController {
	t.Helper()
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(ctx context.Context, key string) (*services.NextStatusInfo, error) {
			return ctlNextInfo("active", "completed"), nil
		},
		// transitioner for this flow should never transition parent if child fails.
		TransitionStatusFunc: func(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
			*parentTransitioned = true
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
	cascadeSvc := &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(ctx context.Context, entityType, key string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{
				Children:            []services.CascadeChild{{Key: "E07-F01-T01", EntityType: "task"}},
				TotalChildren:       1,
				NonTerminalChildren: 1,
			}, nil
		},
	}
	runChild := func(ctx context.Context, childType, key string, opts RunOptions) (*RunResult, error) {
		return &RunResult{
			EntityKey:       key,
			FinalStatus:     "blocked",
			Outcome:         "failed",
			Error:           "child dispatch failed",
			StagesCompleted: 0,
		}, nil
	}
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: transitioner,
		Placeholders: &MockPlaceholderGen{},
		ActionSvc:    ctlActionSvc(config.PopulatedAction{Action: config.ActionCascade, Instruction: "Cascade to ready children"}),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"": &MockDispatcher{}},
		ChildrenSvc:  cascadeSvc,
		RunChild:     runChild,
	})
	if err != nil {
		t.Fatalf("makeController: NewRunController failed: %v", err)
	}
	return ctrl
}
