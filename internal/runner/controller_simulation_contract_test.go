package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func TestArchiveStageSimulationMatchesRunMode(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "dry_run"}[dryRun], func(t *testing.T) {
			transitioner := &MockTransitioner{GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
				return &services.NextStatusInfo{CurrentStatus: "cancelled"}, nil
			}}
			actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
				return &config.PopulatedAction{Action: config.ActionArchive}, nil
			}}
			controller := makeController(t, transitioner, actions, map[string]AgentDispatcher{"": &MockDispatcher{}})
			result, err := controller.Run(context.Background(), "E07-F01-001", RunOptions{DryRun: dryRun})
			if err != nil {
				t.Fatalf("Run returned error: %v", err)
			}
			if len(result.Stages) != 1 {
				t.Fatalf("stages=%d, want one", len(result.Stages))
			}
			stage := result.Stages[0]
			if stage.Simulated != dryRun {
				t.Fatalf("simulated=%v, want %v", stage.Simulated, dryRun)
			}
			if dryRun && stage.ExitCode != nil {
				t.Fatalf("dry-run exit code=%v, want null", *stage.ExitCode)
			}
			if !dryRun && (stage.ExitCode == nil || *stage.ExitCode != 0) {
				t.Fatalf("live exit code=%v, want zero", stage.ExitCode)
			}
		})
	}
}

func TestControlStageExitCodeJSONMatchesRunMode(t *testing.T) {
	for _, action := range []string{config.ActionAdvanceStatus, config.ActionCascade} {
		for _, dryRun := range []bool{false, true} {
			t.Run(action+map[bool]string{false: "/live", true: "/dry_run"}[dryRun], func(t *testing.T) {
				got := controlStageExitCodeJSON(t, action, dryRun)
				want := "0"
				if dryRun {
					want = "null"
				}
				if got != want {
					t.Fatalf("%s dry_run=%v exit_code JSON=%s, want %s", action, dryRun, got, want)
				}
			})
		}
	}
}

func controlStageExitCodeJSON(t *testing.T, action string, dryRun bool) string {
	t.Helper()
	controller := newControlStageController(t, action)
	result, err := controller.Run(context.Background(), "E07-F01", RunOptions{EntityType: "feature", DryRun: dryRun})
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if len(result.Stages) == 0 {
		t.Fatal("Run() recorded no control stages")
	}
	return firstStageExitCodeJSON(t, result)
}

func newControlStageController(t *testing.T, action string) *RunController {
	t.Helper()
	transitioner := &MockTransitioner{
		GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return &services.NextStatusInfo{
				CurrentStatus: "active",
				AvailableTransitions: []services.TransitionInfoWithAction{{
					TransitionInfo: workflow.TransitionInfo{TargetStatus: "completed"},
				}},
			}, nil
		},
		TransitionStatusFunc: func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
			return &services.TransitionResult{ToStatus: "completed"}, nil
		},
	}
	actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: action}, nil
	}}
	deps := RunControllerDeps{
		Transitioner: transitioner,
		ActionSvc:    actions,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"": &MockDispatcher{}},
	}
	if action == config.ActionCascade {
		deps.ChildrenSvc = &MockCascadeChildrenService{DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{TotalChildren: 1}, nil
		}}
		deps.RunChild = func(context.Context, string, string, RunOptions) (*RunResult, error) {
			t.Fatal("RunChild called without dispatchable children")
			return nil, nil
		}
	}
	controller, err := NewRunController(deps)
	if err != nil {
		t.Fatalf("NewRunController() error: %v", err)
	}
	return controller
}

func firstStageExitCodeJSON(t *testing.T, result *RunResult) string {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("Marshal(RunResult) error: %v", err)
	}
	var wire struct {
		Stages []map[string]json.RawMessage `json:"stages"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatalf("Unmarshal(RunResult) error: %v", err)
	}
	return string(wire.Stages[0]["exit_code"])
}
