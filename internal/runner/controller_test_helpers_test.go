package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// Helpers extracted from controller_test.go so the RunController tests stay
// within the funlen/gocyclo limits. They are pure setup/assert extractions.

// ctlNextInfo builds a non-terminal NextStatusInfo with one available
// transition per target.
func ctlNextInfo(status string, targets ...string) *services.NextStatusInfo {
	info := &services.NextStatusInfo{CurrentStatus: status}
	for _, tgt := range targets {
		info.AvailableTransitions = append(info.AvailableTransitions,
			services.TransitionInfoWithAction{TransitionInfo: workflow.TransitionInfo{TargetStatus: tgt}})
	}
	return info
}

// ctlTransitioner returns a MockTransitioner whose GetNextStatus yields next()
// and whose TransitionStatus succeeds with the requested target.
func ctlTransitioner(next func() *services.NextStatusInfo) *MockTransitioner {
	return &MockTransitioner{
		GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return next(), nil
		},
		TransitionStatusFunc: func(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
}

// ctlRecordTarget returns a TransitionStatus func that records the target.
func ctlRecordTarget(dst *string) func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
	return func(_ context.Context, _ string, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
		*dst = target
		return &services.TransitionResult{ToStatus: target}, nil
	}
}

// ctlActionSvc returns a MockActionService that always yields a copy of action.
func ctlActionSvc(action config.PopulatedAction) *MockActionService {
	return &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		a := action
		return &a, nil
	}}
}

// ctlFlagDispatcher returns a MockDispatcher that sets *flag on dispatch.
func ctlFlagDispatcher(flag *bool) *MockDispatcher {
	return &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
		*flag = true
		return &DispatchResult{ExitCode: 0}, nil
	}}
}

// ctlNewRunController builds a controller and fails the test on error.
func ctlNewRunController(t *testing.T, deps RunControllerDeps) *RunController {
	t.Helper()
	ctrl, err := NewRunController(deps)
	if err != nil {
		t.Fatalf("NewRunController() error = %v", err)
	}
	return ctrl
}

// ctlRunCtx runs the controller and fails the test on a Go-level error.
func ctlRunCtx(t *testing.T, ctx context.Context, ctrl *RunController, key string, opts RunOptions) *RunResult {
	t.Helper()
	result, err := ctrl.Run(ctx, key, opts)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}
	return result
}

// ctlRun is ctlRunCtx with a background context.
func ctlRun(t *testing.T, ctrl *RunController, key string, opts RunOptions) *RunResult {
	t.Helper()
	return ctlRunCtx(t, context.Background(), ctrl, key, opts)
}

// --- DispatchInputConstruction ----------------------------------------------

// ctlRequireDispatchInput asserts DispatchInput fields built from the action
// and entity context for TestRunController_DispatchInputConstruction.
func ctlRequireDispatchInput(t *testing.T, capturedInput DispatchInput) {
	t.Helper()
	if capturedInput.Instruction != "Implement the feature" {
		t.Errorf("Instruction: expected 'Implement the feature', got %q", capturedInput.Instruction)
	}
	if capturedInput.EntityKey != "E07-F01-001" {
		t.Errorf("EntityKey: expected E07-F01-001, got %q", capturedInput.EntityKey)
	}
	if capturedInput.EntityType != "task" {
		t.Errorf("EntityType: expected task, got %q", capturedInput.EntityType)
	}
	if capturedInput.Status != "in_development" {
		t.Errorf("Status: expected in_development, got %q", capturedInput.Status)
	}
	if capturedInput.AgentType != "developer" {
		t.Errorf("AgentType: expected developer, got %q", capturedInput.AgentType)
	}
	if capturedInput.Model != "claude-opus-4" {
		t.Errorf("Model: expected claude-opus-4, got %q", capturedInput.Model)
	}
	if capturedInput.WorkingDir != "/tmp/myproject" {
		t.Errorf("WorkingDir: expected /tmp/myproject, got %q", capturedInput.WorkingDir)
	}
}

// --- CheckOrResumeDispatchesAndTransitions -----------------------------------

// ctlCheckOrResumeActionSvc returns an action service that requires the
// in_progress status and yields a populated check_or_resume action.
func ctlCheckOrResumeActionSvc(t *testing.T) *MockActionService {
	return &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			if status != "in_progress" {
				t.Fatalf("GetStatusActionPopulated() status = %q, want in_progress", status)
			}
			return &config.PopulatedAction{
				Action:      config.ActionCheckOrResume,
				AgentType:   "developer",
				Provider:    "anthropic",
				Model:       "sonnet",
				Instruction: "Resolve the tech debt",
			}, nil
		},
	}
}

// --- SpawnAgentDispatchesAssembledPrompt ------------------------------------

// ctlAssembledPromptProbe captures what the controller handed to the prompt
// assembler and the dispatcher.
type ctlAssembledPromptProbe struct {
	dispatched   DispatchInput
	assembler    PromptAssemblyInput
	getNextCalls int
}

func ctlAssembledPromptActionSvc(t *testing.T) *MockActionService {
	return &MockActionService{
		GetStatusActionPopulatedFunc: func(ctx context.Context, status string, vars map[string]string) (*config.PopulatedAction, error) {
			if vars["task_id"] != "E07-F01-001" {
				t.Fatalf("expected augmented task_id alias before action rendering, got %q", vars["task_id"])
			}
			return &config.PopulatedAction{
				Action:      config.ActionSpawnAgent,
				AgentType:   "developer",
				Provider:    "anthropic",
				Model:       "sonnet",
				Instruction: "RAW ORCHESTRATOR INSTRUCTION",
			}, nil
		},
	}
}

// ctlNewAssembledPromptController wires a controller with a prompt assembler
// and returns the probe recording its inputs.
func ctlNewAssembledPromptController(t *testing.T) (*RunController, *ctlAssembledPromptProbe) {
	t.Helper()
	probe := &ctlAssembledPromptProbe{}
	transitioner := ctlTransitioner(func() *services.NextStatusInfo {
		probe.getNextCalls++
		return ctlNextInfo("in_development", "completed")
	})
	placeholders := &MockPlaceholderGen{
		GenerateFunc: func(ctx context.Context, key string) (map[string]string, error) {
			return map[string]string{"task_key": key}, nil
		},
	}
	dispatchers := map[string]AgentDispatcher{
		"anthropic": &MockDispatcher{
			DispatchFunc: func(ctx context.Context, input DispatchInput) (*DispatchResult, error) {
				probe.dispatched = input
				return &DispatchResult{ExitCode: 0, Command: "mock-cmd"}, nil
			},
		},
	}
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: transitioner,
		Placeholders: placeholders,
		ActionSvc:    ctlAssembledPromptActionSvc(t),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		PromptAssembler: PromptAssemblerFunc(func(ctx context.Context, input PromptAssemblyInput) (string, error) {
			probe.assembler = input
			return "SELF-CONTAINED PROMPT\n\n" + input.Instruction, nil
		}),
	})
	if err != nil {
		t.Fatalf("NewRunController() returned unexpected error: %v", err)
	}
	return ctrl, probe
}

// --- AdvanceStatusAction / DryRun --------------------------------------------

// ctlAdvanceStatusTransitioner serves the GetNextStatus call sequence used by
// TestRunController_AdvanceStatusAction and flags TransitionStatus calls.
func ctlAdvanceStatusTransitioner(transitionCalled *bool) *MockTransitioner {
	// GetNextStatus call sequence:
	//   call 0 (pre-loop): in_development, non-terminal
	//   call 1 (inside advance_status): in_development, non-terminal, next=completed
	//   After TransitionStatus("completed"), workflowSvc.IsTerminalStatus("completed")=true → return
	callIdx := 0
	getNextResponses := []struct {
		status      string
		isTerminal  bool
		nextTargets []string
	}{
		{"in_development", false, nil},                   // pre-loop
		{"in_development", false, []string{"completed"}}, // inside advance_status handler
	}
	return &MockTransitioner{
		GetNextStatusFunc: func(ctx context.Context, key string) (*services.NextStatusInfo, error) {
			r := getNextResponses[callIdx]
			callIdx++
			info := ctlNextInfo(r.status, r.nextTargets...)
			info.IsTerminal = r.isTerminal
			return info, nil
		},
		TransitionStatusFunc: func(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
			*transitionCalled = true
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
}

// ctlDryRunTransitioner serves the GetNextStatus call sequence used by
// TestRunController_DryRun and flags TransitionStatus calls.
func ctlDryRunTransitioner(transitionCalled *bool) *MockTransitioner {
	// GetNextStatus call sequence:
	//   call 0 (pre-loop): in_development, non-terminal (loop starts)
	//   call 1 (dry-run simulation): in_development, IsTerminal=true → completed
	callIdx := 0
	getNextResponses := []struct {
		status     string
		isTerminal bool
		hasTrans   bool
	}{
		{"in_development", false, true}, // pre-loop: non-terminal, has transitions
		{"in_development", true, false}, // dry-run simulation: treat as terminal → exit
	}
	return &MockTransitioner{
		GetNextStatusFunc: func(ctx context.Context, key string) (*services.NextStatusInfo, error) {
			r := getNextResponses[callIdx]
			callIdx++
			info := &services.NextStatusInfo{
				CurrentStatus: r.status,
				IsTerminal:    r.isTerminal,
			}
			if r.hasTrans {
				info.AvailableTransitions = ctlNextInfo(r.status, "completed").AvailableTransitions
			}
			return info, nil
		},
		TransitionStatusFunc: func(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
			*transitionCalled = true
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
}

// ctlNewDryRunSimulatedController wires mocks that fail the test if a dry run
// dispatches or transitions live status.
func ctlNewDryRunSimulatedController(t *testing.T) *RunController {
	t.Helper()
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(ctx context.Context, key string) (*services.NextStatusInfo, error) {
			return ctlNextInfo("development", "ready_for_review"), nil
		},
		TransitionStatusFunc: func(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
			t.Fatal("dry-run must not transition live status")
			return nil, nil
		},
	}
	actionSvc := &MockActionService{
		GetStatusActionPopulatedFunc: func(ctx context.Context, status string, vars map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{
				Action:      config.ActionSpawnAgent,
				AgentType:   "developer",
				Provider:    "",
				Instruction: "do work for " + status,
			}, nil
		},
	}
	dispatchers := map[string]AgentDispatcher{
		"": &MockDispatcher{
			DispatchFunc: func(ctx context.Context, input DispatchInput) (*DispatchResult, error) {
				t.Fatal("dry-run must not dispatch")
				return nil, nil
			},
		},
	}
	return makeController(t, transitioner, actionSvc, dispatchers)
}
