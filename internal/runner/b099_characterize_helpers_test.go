// B099 characterization tests (rows P1 to P8 of the repair plan). They pin the
// behavior of the controller paths the quality-limits refactor extracts.
package runner

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

const b099Key = "E01-F01-001"

var errB099 = errors.New("b099 injected failure")

// b099Read is one scripted GetNextStatus reply.
type b099Read struct {
	info *services.NextStatusInfo
	err  error
}

// b099Transitioner replays scripted reads, repeating the last one, and records
// every transition request.
type b099Transitioner struct {
	reads         []b099Read
	targets       []string
	options       []services.TransitionOptions
	transitionErr error
}

func (s *b099Transitioner) GetNextStatus(context.Context, string) (*services.NextStatusInfo, error) {
	read := s.reads[0]
	if len(s.reads) > 1 {
		s.reads = s.reads[1:]
	}
	return read.info, read.err
}

func (s *b099Transitioner) TransitionStatus(_ context.Context, _, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	s.targets = append(s.targets, target)
	s.options = append(s.options, opts)
	if s.transitionErr != nil {
		return nil, s.transitionErr
	}
	return &services.TransitionResult{ToStatus: target}, nil
}

// b099Status is a read of a status offering the given forward targets.
func b099Status(status string, targets ...string) b099Read {
	info := &services.NextStatusInfo{CurrentStatus: status}
	for _, target := range targets {
		info.AvailableTransitions = append(info.AvailableTransitions,
			services.TransitionInfoWithAction{TransitionInfo: workflow.TransitionInfo{TargetStatus: target}})
	}
	return b099Read{info: info}
}

// b099Actions maps a status to its action type; other statuses have no action.
func b099Actions(byStatus map[string]string) *MockActionService {
	return &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			action, ok := byStatus[status]
			if !ok {
				return nil, nil
			}
			return &config.PopulatedAction{Action: action, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
		},
	}
}

func b099Dispatch(result *DispatchResult, err error) map[string]AgentDispatcher {
	return map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) { return result, err },
	}}
}

// b099Deps fills the dependencies every case needs and leaves the rest to it.
func b099Deps(transitioner EntityTransitioner, actions config.ActionService) RunControllerDeps {
	return RunControllerDeps{
		Transitioner: transitioner,
		ActionSvc:    actions,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  b099Dispatch(&DispatchResult{ExitCode: 0, Command: "mock-cmd"}, nil),
	}
}

// b099Want is the observable result of one run.
type b099Want struct {
	outcome, final, errText, phase string
	completed, stages              int
	targets                        []string
}

// b099Run drives Run and asserts the result, the failure phase and the
// transitions requested.
func b099Run(t *testing.T, deps RunControllerDeps, opts RunOptions, want b099Want) *RunResult {
	t.Helper()
	buf := captureSlog(t)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	opts.Observability = obsEnabled(0)
	result, err := ctrl.Run(context.Background(), b099Key, opts)
	require.NoError(t, err)
	assert.Equal(t, want.outcome, result.Outcome, "outcome (error: %s)", result.Error)
	assert.Equal(t, want.final, result.FinalStatus, "final status")
	assert.Equal(t, want.completed, result.StagesCompleted, "stages completed")
	assert.Len(t, result.Stages, want.stages, "stage log")
	if want.errText == "" {
		assert.Empty(t, result.Error)
	} else {
		assert.Contains(t, result.Error, want.errText)
	}
	var phases []string
	for _, event := range eventsByMsg(parseEvents(t, buf), "run.stage.error") {
		phase, _ := event["phase"].(string)
		phases = append(phases, phase)
	}
	if want.phase == "" {
		assert.Empty(t, phases)
	} else {
		assert.Equal(t, []string{want.phase}, phases)
	}
	if s, ok := deps.Transitioner.(*b099Transitioner); ok {
		assert.Equal(t, want.targets, s.targets, "TransitionStatus calls")
	}
	return result
}
