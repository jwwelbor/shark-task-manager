package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// b099Shipped is one shipped step whose worker reply reaches legacy routing.
type b099Shipped struct {
	level, status string
	service       *workflow.Service
	step          *config.Step
}

// b099ShippedSteps derives, from the embedded workflows, every non-question
// worker step with outcomes and a legacy result contract.
func b099ShippedSteps(t *testing.T) []b099Shipped {
	t.Helper()
	root := workflow.NewService(t.TempDir())
	var shipped []b099Shipped
	for _, level := range config.KnownWorkflowLevels {
		if level == workflow.LevelQuestion {
			continue // question replies take the handoff path, never routing
		}
		service := root.ForLevel(level)
		before := len(shipped)
		for status, step := range service.GetWorkflow().Steps {
			dispatches := step.Action == config.ActionSpawnAgent || step.Action == config.ActionCheckOrResume
			if dispatches && len(step.Outcomes) > 0 && service.GetResultContract(status) == resultContractLegacy {
				shipped = append(shipped, b099Shipped{level: level, status: status, service: service, step: step})
			}
		}
		require.Greater(t, len(shipped), before, "level %s contributes no legacy worker step", level)
	}
	require.NotEmpty(t, shipped, "the sweep must cover the shipped legacy worker steps")
	return shipped
}

// reply runs one dispatch of the shipped step and returns the transitions.
func (s b099Shipped) reply(t *testing.T, stdout string) *b099Transitioner {
	t.Helper()
	read := b099Status(s.status)
	read.info.EntityKey = b099Key
	read.info.Outcomes = s.service.GetOutcomes(s.status)
	for _, transition := range s.service.GetTransitionInfo(s.status) {
		read.info.AvailableTransitions = append(read.info.AvailableTransitions, services.TransitionInfoWithAction{TransitionInfo: transition})
	}
	transitioner := &b099Transitioner{reads: []b099Read{read, read, b099Status("b099_stop")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{s.status: config.ActionSpawnAgent}))
	deps.WorkflowSvc = s.service
	deps.Dispatchers = b099Dispatch(&DispatchResult{ExitCode: 0, Stdout: stdout}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: s.level})
	require.NoError(t, err)
	require.Empty(t, result.Error)
	return transitioner
}

// A8: on every shipped step that reaches legacy routing, a missing or decorated
// line holds the entity at a resumable parking step.
func TestB099_A8_ShippedStepsHoldRepliesWithoutBareLine(t *testing.T) {
	for _, shipped := range b099ShippedSteps(t) {
		t.Run(shipped.level+"/"+shipped.status, func(t *testing.T) {
			blocked := shipped.step.Outcomes["blocked"]
			require.NotEmpty(t, blocked)
			assert.NotEqual(t, shipped.step.Outcomes["pass"], blocked)
			parking, ok := shipped.service.GetWorkflow().GetStep(blocked)
			require.True(t, ok, "blocked target %s is not a step", blocked)
			assert.True(t, parking.Parking, "blocked target %s must be a parking step", blocked)
			assert.Equal(t, config.ActionPause, parking.Action)
			backward, err := shipped.service.IsBackwardTransition(shipped.status, blocked)
			require.NoError(t, err)
			assert.False(t, backward, "a hold may not need a transition reason")

			for _, stdout := range []string{"no verdict", "**RECOMMENDED OUTCOME: blocked**"} {
				transitioner := shipped.reply(t, stdout)
				b110Witness(t, "prompts.shipped-destination", []string{blocked}, transitioner.targets)
				want := services.TransitionOptions{FromStatus: shipped.status, Outcome: "blocked", GuardAdvance: true}
				b110Witness(t, "prompts.shipped-hold", want, transitioner.options[0])
			}
		})
	}
}
