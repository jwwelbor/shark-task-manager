package commands

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type b116SessionTransitioner struct{ options []services.TransitionOptions }

func (*b116SessionTransitioner) GetNextStatus(context.Context, string) (*services.NextStatusInfo, error) {
	return &services.NextStatusInfo{CurrentStatus: "development", Outcomes: map[string]string{"blocked": "development", "pass": "completed"}, AvailableTransitions: []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "completed"}}}}, nil
}
func (s *b116SessionTransitioner) TransitionStatus(_ context.Context, _, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	s.options = append(s.options, opts)
	return &services.TransitionResult{ToStatus: target}, nil
}

type b116SessionDispatcher struct{ calls int }

func (d *b116SessionDispatcher) Dispatch(context.Context, runner.DispatchInput) (*runner.DispatchResult, error) {
	d.calls++
	return &runner.DispatchResult{Stdout: "RECOMMENDED OUTCOME: blocked"}, nil
}
func (*b116SessionDispatcher) Name() string { return "fixture" }
func (*b116SessionDispatcher) BuildCommand(runner.DispatchInput) (string, error) {
	return "fixture", nil
}

func TestB116CheckOrResumeRunsUnderItsOwnLease(t *testing.T) {
	for _, tc := range []struct {
		name, session string
		child         bool
	}{{"direct", "run-session-1", false}, {"child", "run-session-1", true}} {
		t.Run(tc.name, func(t *testing.T) {
			claims := &mockRunClaimService{}
			withRunClaimSvcOverride(t, claims)
			transitioner := &b116SessionTransitioner{}
			actions := &config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
				return &config.OrchestratorAction{Action: config.ActionCheckOrResume}, nil
			}, GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
				return &config.PopulatedAction{Action: config.ActionCheckOrResume, Provider: "fixture", Instruction: "work"}, nil
			}}
			opts := runner.RunOptions{EntityType: "task", SessionID: "parent-session", RunID: "b116-session"}
			var lease *activeRunLease
			var block *services.QuestionBlock
			var err error
			if tc.child {
				lease, block, _, err = acquireCascadeChildLease(context.Background(), transitioner, actions, nil, "task", "E01-F01-001", opts)
			} else {
				lease, block, _, err = acquireRunLeaseForRunnableAction(context.Background(), transitioner, actions, nil, "task", "E01-F01-001", false, services.HarnessIdentity{})
			}
			require.NoError(t, err)
			require.Nil(t, block)
			// B154: check_or_resume dispatches a worker, so it takes its own lease.
			require.NotNil(t, lease)
			require.Len(t, claims.claims, 1)
			dispatcher := &b116SessionDispatcher{}
			controller, err := runner.NewRunController(runner.RunControllerDeps{Transitioner: transitioner, ActionSvc: actions, WorkflowSvc: workflow.NewService(""), Dispatchers: map[string]runner.AgentDispatcher{"fixture": dispatcher}})
			require.NoError(t, err)
			var result *runner.RunResult
			if tc.child {
				result, err = runChildController(context.Background(), controller, lease, "task", "E01-F01-001", opts)
			} else {
				invocation := &runInvocation{entityType: "task", lease: lease, runID: "b116-session", rec: runner.NewLivenessRecorder(t.TempDir(), "b116-session", "E01-F01-001", true, time.Now())}
				directOpts, ctx := invocation.runOptions(context.Background(), t.TempDir(), "")
				result, err = controller.Run(ctx, "E01-F01-001", directOpts)
			}
			require.NoError(t, err)
			require.Equal(t, "paused", result.Outcome)
			require.Equal(t, 1, dispatcher.calls)
			require.Len(t, transitioner.options, 1)
			require.Equal(t, tc.session, transitioner.options[0].SessionID)
			require.Equal(t, "blocked", transitioner.options[0].Outcome)
			if !tc.child {
				require.NoError(t, lease.Release(result.Outcome))
			}
			require.Len(t, claims.releases, 1)
		})
	}
}
