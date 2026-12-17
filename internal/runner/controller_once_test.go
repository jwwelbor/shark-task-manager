package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func onceDirectActionSvc() *MockActionService {
	spawn := func(agent, instr string) *config.PopulatedAction {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: agent, Provider: "anthropic", Instruction: instr}
	}
	return &MockActionService{
		GetStatusActionFunc: func(_ context.Context, status string) (*config.OrchestratorAction, error) {
			switch status {
			case "blocked":
				return &config.OrchestratorAction{Action: config.ActionPause}, nil
			case "todo", "ready_for_dev":
				return &config.OrchestratorAction{Action: config.ActionAdvanceStatus}, nil
			default:
				return &config.OrchestratorAction{Action: config.ActionSpawnAgent}, nil
			}
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			switch status {
			case "todo", "ready_for_dev":
				return &config.PopulatedAction{Action: config.ActionAdvanceStatus}, nil
			case "in_development":
				return spawn("developer", "implement"), nil
			case "ready_for_review":
				return spawn("tech-lead", "review"), nil
			case "blocked":
				return &config.PopulatedAction{Action: config.ActionPause}, nil
			default:
				return &config.PopulatedAction{Action: config.ActionArchive}, nil
			}
		},
	}
}

func onceStatefulTransitioner(initial string, edges map[string][]string) *MockTransitioner {
	status := initial
	return &MockTransitioner{
		GetNextStatusFunc: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
			targets := edges[status]
			info := ctlNextInfo(status, targets...)
			info.EntityKey = key
			if len(targets) > 0 {
				info.Outcomes = map[string]string{"pass": targets[0]}
				if len(targets) > 1 {
					info.Outcomes["blocked"] = targets[1]
				}
			}
			if status == "completed" {
				info.IsTerminal = true
			}
			return info, nil
		},
		TransitionStatusFunc: func(_ context.Context, _ string, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
			status = target
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
}

func TestRunController_Once_DirectEntityStopsAfterOneWorkerDispatch(t *testing.T) {
	edges := map[string][]string{
		"in_development":   {"ready_for_review"},
		"ready_for_review": {"completed"},
	}
	var dispatched []string
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("in_development", edges),
		ActionSvc:    onceDirectActionSvc(),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"anthropic": &MockDispatcher{
			DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
				dispatched = append(dispatched, input.Status)
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			},
		}},
	})

	result := ctlRun(t, ctrl, "E01-F01-001", RunOptions{EntityType: "task", MaxDispatches: 1})
	require.Equal(t, []string{"in_development"}, dispatched)
	require.Equal(t, "completed", result.Outcome)
	require.Equal(t, "ready_for_review", result.FinalStatus)
	require.Equal(t, 1, result.StagesCompleted)
	require.Len(t, result.Stages, 1)
}

func TestRunController_Once_PermitsLeadingAdvanceStatusThenOneWorker(t *testing.T) {
	edges := map[string][]string{
		"todo":             {"ready_for_dev"},
		"ready_for_dev":    {"in_development"},
		"in_development":   {"ready_for_review"},
		"ready_for_review": {"completed"},
	}
	var dispatched []string
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("todo", edges),
		ActionSvc:    onceDirectActionSvc(),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"anthropic": &MockDispatcher{
			DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
				dispatched = append(dispatched, input.Status)
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			},
		}},
	})

	result := ctlRun(t, ctrl, "E01-F01-001", RunOptions{EntityType: "task", MaxDispatches: 1})
	require.Equal(t, []string{"in_development"}, dispatched)
	require.Equal(t, "completed", result.Outcome)
	require.Equal(t, "ready_for_review", result.FinalStatus)
	require.Equal(t, 3, result.StagesCompleted)
	require.Len(t, result.Stages, 3)
	require.Equal(t, config.ActionAdvanceStatus, result.Stages[0].Action)
	require.Equal(t, config.ActionAdvanceStatus, result.Stages[1].Action)
	require.Equal(t, config.ActionSpawnAgent, result.Stages[2].Action)
}

func TestRunController_Once_PreservesPausedOutcomeWhenFirstWorkerBlocks(t *testing.T) {
	edges := map[string][]string{
		"in_development": {"ready_for_review", "blocked"},
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("in_development", edges),
		ActionSvc:    onceDirectActionSvc(),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"anthropic": &MockDispatcher{
			DispatchFunc: func(_ context.Context, _ DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: blocked"}, nil
			},
		}},
	})

	result := ctlRun(t, ctrl, "E01-F01-001", RunOptions{EntityType: "task", MaxDispatches: 1})
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, "blocked", result.FinalStatus)
	require.Equal(t, 1, result.StagesCompleted)
}

func newOnceCascadeParent(t *testing.T, transitioner EntityTransitioner, actionSvc config.ActionService, dispatchers map[string]AgentDispatcher, cascadeSvc CascadeChildrenService, childCtrl *RunController, childCalls *[]string) *RunController {
	t.Helper()
	return ctlNewRunController(t, RunControllerDeps{
		Transitioner: transitioner,
		ActionSvc:    actionSvc,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		ChildrenSvc:  cascadeSvc,
		RunChild: func(ctx context.Context, childType, key string, opts RunOptions) (*RunResult, error) {
			if childCalls != nil {
				*childCalls = append(*childCalls, key)
			}
			opts.EntityType = childType
			return childCtrl.Run(ctx, key, opts)
		},
	})
}

func TestRunController_Once_CascadeDoesNotFanOutToSecondSibling(t *testing.T) {
	var childrenDispatched, childCalls []string
	dispatchers := map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
			childrenDispatched = append(childrenDispatched, input.EntityKey)
			return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		},
	}}
	childCtrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("in_development", map[string][]string{
			"in_development":   {"ready_for_review"},
			"ready_for_review": {"completed"},
		}),
		ActionSvc:   onceDirectActionSvc(),
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: dispatchers,
	})
	cascadeSvc := &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{
				Children: []services.CascadeChild{
					{Key: "E01-F01-001", EntityType: "task"},
					{Key: "E01-F01-002", EntityType: "task"},
				},
				TotalChildren:       2,
				NonTerminalChildren: 2,
			}, nil
		},
	}
	parent := newOnceCascadeParent(t,
		&MockTransitioner{GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return &services.NextStatusInfo{CurrentStatus: "active"}, nil
		}},
		ctlActionSvc(config.PopulatedAction{Action: config.ActionCascade}),
		dispatchers, cascadeSvc, childCtrl, &childCalls,
	)

	result := ctlRun(t, parent, "E01-F01", RunOptions{EntityType: "feature", MaxDispatches: 1})
	require.Equal(t, []string{"E01-F01-001"}, childCalls)
	require.Equal(t, []string{"E01-F01-001"}, childrenDispatched)
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, "active", result.FinalStatus)
	require.Equal(t, 1, result.StagesCompleted)
}

func onceAutoAdvanceParentActionSvc() *MockActionService {
	return &MockActionService{
		GetStatusActionFunc: func(_ context.Context, status string) (*config.OrchestratorAction, error) {
			if status == "active" {
				return &config.OrchestratorAction{Action: config.ActionCascade}, nil
			}
			return &config.OrchestratorAction{Action: config.ActionSpawnAgent}, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			if status == "active" {
				return &config.PopulatedAction{Action: config.ActionCascade}, nil
			}
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "tech-lead", Provider: "anthropic", Instruction: "review parent"}, nil
		},
	}
}

func onceAutoAdvanceChildCtrl(t *testing.T, dispatchers map[string]AgentDispatcher, childDone *bool) *RunController {
	t.Helper()
	return ctlNewRunController(t, RunControllerDeps{
		Transitioner: &MockTransitioner{
			GetNextStatusFunc: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
				info := ctlNextInfo("in_development", "completed")
				info.EntityKey = key
				info.Outcomes = map[string]string{"pass": "completed"}
				return info, nil
			},
			TransitionStatusFunc: func(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
				if target == "completed" {
					*childDone = true
				}
				return &services.TransitionResult{ToStatus: target}, nil
			},
		},
		ActionSvc:   onceDirectActionSvc(),
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: dispatchers,
	})
}

func TestRunController_Once_CascadePermitsAutoAdvanceParentWithoutSpawningParentWorker(t *testing.T) {
	var dispatched []string
	dispatchers := map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
			dispatched = append(dispatched, input.EntityKey+"@"+input.Status)
			return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		},
	}}
	childDone := false
	childCtrl := onceAutoAdvanceChildCtrl(t, dispatchers, &childDone)
	cascadeSvc := &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
			if childDone {
				return services.CascadeChildrenState{TotalChildren: 1, NonTerminalChildren: 0}, nil
			}
			return services.CascadeChildrenState{
				Children:            []services.CascadeChild{{Key: "E01-F01-001", EntityType: "task"}},
				TotalChildren:       1,
				NonTerminalChildren: 1,
			}, nil
		},
	}
	parent := newOnceCascadeParent(t,
		onceStatefulTransitioner("active", map[string][]string{"active": {"ready_for_review"}, "ready_for_review": {"completed"}}),
		onceAutoAdvanceParentActionSvc(), dispatchers, cascadeSvc, childCtrl, nil,
	)

	result := ctlRun(t, parent, "E01-F01", RunOptions{EntityType: "feature", MaxDispatches: 1})
	require.Equal(t, []string{"E01-F01-001@in_development"}, dispatched)
	require.Equal(t, "completed", result.Outcome)
	require.Equal(t, "ready_for_review", result.FinalStatus)
	require.Equal(t, 2, result.StagesCompleted)
	require.Len(t, result.Stages, 2)
	require.Equal(t, config.ActionSpawnAgent, result.Stages[0].Action)
	require.Equal(t, config.ActionAdvanceStatus, result.Stages[1].Action)
}
