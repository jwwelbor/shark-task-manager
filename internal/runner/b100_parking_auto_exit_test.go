// B100: an automatic exit from a parking step never takes the first sorted
// target. The live runner stops at a fail-closed boundary (plan item 4) and a
// dry run stops as unresolved (item 6). Every case drives Run.
package runner

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// b100Parked is a read of the parking status "blocked" whose sorted-first exit
// ("alpha") differs from any plausible origin ("working").
func b100Parked() b099Read {
	read := b099Status("blocked", "alpha", "working")
	read.info.EntityKey = b099Key
	return read
}

type b100Children struct{ state services.CascadeChildrenState }

func (c b100Children) DescribeDispatchableChildren(context.Context, string, string) (services.CascadeChildrenState, error) {
	return c.state, nil
}

func b100Run(t *testing.T, action string, opts RunOptions, mutate func(*RunControllerDeps), reads ...b099Read) (*RunResult, *b099Transitioner, int) {
	t.Helper()
	transitioner := &b099Transitioner{reads: reads}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"blocked": action}))
	dispatches := 0
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			dispatches++
			return &DispatchResult{ExitCode: 0, Stdout: "worker said nothing useful"}, nil
		},
	}}
	if mutate != nil {
		mutate(&deps)
	}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	opts.EntityType = "task"
	if opts.SessionID == "" {
		opts.SessionID = "sess-b100"
	}
	result, err := ctrl.Run(context.Background(), b099Key, opts)
	require.NoError(t, err)
	return result, transitioner, dispatches
}

// TC-B100-C2: a legacy worker reply without an outcome, dispatched from a
// parking step, must not take the sorted-first exit.
func TestB100_C2_LegacyParkingFallbackFailsClosed(t *testing.T) {
	for _, action := range []string{config.ActionCheckOrResume, config.ActionSpawnAgent} {
		t.Run(action, func(t *testing.T) {
			result, transitioner, dispatches := b100Run(t, action, RunOptions{}, nil, b100Parked(), b100Parked(), b100Parked())

			assert.Empty(t, transitioner.targets, "no automatic transition from a parking step")
			assert.Equal(t, 1, dispatches, "exactly one dispatch")
			assert.Equal(t, "failed", result.Outcome)
			assert.Equal(t, "blocked", result.FinalStatus)
			assert.Contains(t, result.Error, "parking")
		})
	}
}

// TC-B100-C2: a parking status refreshed after dispatch is also refused.
func TestB100_C2_RefreshedParkingStatusFailsClosed(t *testing.T) {
	dev := b099Step("development", nil, "alpha", "working")
	result, transitioner, _ := b100Run(t, config.ActionSpawnAgent, RunOptions{}, func(d *RunControllerDeps) {
		d.ActionSvc = b099Actions(map[string]string{"development": config.ActionSpawnAgent})
	}, dev, b100Parked())

	assert.Empty(t, transitioner.targets)
	assert.Equal(t, "failed", result.Outcome)
}

// TC-B100-C2: nonparking empty-outcomes fallback keeps the pass-first contract.
func TestB100_C2_NonParkingPassFirstUnchanged(t *testing.T) {
	dev := b099Step("development", nil, "alpha", "working")
	_, transitioner, _ := b100Run(t, config.ActionSpawnAgent, RunOptions{}, func(d *RunControllerDeps) {
		d.ActionSvc = b099Actions(map[string]string{"development": config.ActionSpawnAgent})
	}, dev, dev, b099Status("alpha"))

	assert.Equal(t, []string{"alpha"}, transitioner.targets)
	require.Len(t, transitioner.options, 1)
	assert.Equal(t, "development", transitioner.options[0].ExpectedSource)
}

// TC-B100-C4: advance_status on a parking step (validator bypassed) is refused.
func TestB100_C4_AdvanceStatusFromParkingFailsClosed(t *testing.T) {
	result, transitioner, dispatches := b100Run(t, config.ActionAdvanceStatus, RunOptions{}, nil, b100Parked(), b100Parked(), b100Parked())

	assert.Empty(t, transitioner.targets)
	assert.Zero(t, dispatches)
	assert.Equal(t, "failed", result.Outcome)
	assert.Equal(t, "blocked", result.FinalStatus)
	assert.Contains(t, result.Error, "parking")
}

// TC-B100-C4: a nonparking advance_status keeps pass-first.
func TestB100_C4_NonParkingAdvanceUnchanged(t *testing.T) {
	dev := b099Step("development", nil, "alpha", "working")
	_, transitioner, _ := b100Run(t, config.ActionAdvanceStatus, RunOptions{}, func(d *RunControllerDeps) {
		d.ActionSvc = b099Actions(map[string]string{"development": config.ActionAdvanceStatus})
	}, dev, dev, b099Status("alpha"))

	assert.Equal(t, []string{"alpha"}, transitioner.targets)
}

// TC-B100-C3: a cascade whose children are all terminal does not auto-advance
// a parking parent to its sorted-first exit.
func TestB100_C3_CascadeFromParkingFailsClosed(t *testing.T) {
	result, transitioner, _ := b100Run(t, config.ActionCascade, RunOptions{}, func(d *RunControllerDeps) {
		d.ChildrenSvc = b100Children{state: services.CascadeChildrenState{TotalChildren: 1}}
		d.RunChild = func(context.Context, string, string, RunOptions) (*RunResult, error) { return nil, nil }
	}, b100Parked(), b100Parked(), b100Parked())

	assert.Empty(t, transitioner.targets)
	assert.Equal(t, "failed", result.Outcome)
	assert.Contains(t, result.Error, "parking")
}

// TC-B100-C5: dry run stops as unresolved at a parking auto-selection instead
// of simulating the sorted-first exit.
func TestB100_C5_DryRunParkingStopsUnresolved(t *testing.T) {
	result, transitioner, dispatches := b100Run(t, config.ActionAdvanceStatus, RunOptions{DryRun: true}, nil, b100Parked(), b100Parked())

	assert.Empty(t, transitioner.targets)
	assert.Zero(t, dispatches)
	assert.Equal(t, "paused", result.Outcome)
	assert.Equal(t, "blocked", result.FinalStatus)
	assert.Contains(t, result.Error, "parking")
	for _, stage := range result.Stages {
		assert.NotEqual(t, "alpha", stage.Status, "no simulated stage from the sorted-first exit")
	}
}

func TestB100AdvanceStopsWhenStatusChangesBeforeSelection(t *testing.T) {
	for _, refreshed := range []b099Read{b099Status("code_review", "completed"), b099Status("code_review")} {
		t.Run(fmt.Sprintf("choices=%d", len(refreshed.info.AvailableTransitions)), func(t *testing.T) {
			initial := b099Status("development", "code_review")
			result, transitioner, dispatches := b100Run(t, config.ActionAdvanceStatus, RunOptions{}, func(d *RunControllerDeps) {
				d.ActionSvc = b099Actions(map[string]string{"development": config.ActionAdvanceStatus})
			}, initial, refreshed)
			require.Equal(t, "failed", result.Outcome)
			require.Contains(t, result.Error, services.ErrAdvanceGuardStaleFromStatus.Error())
			require.Empty(t, transitioner.targets)
			require.Zero(t, dispatches)
		})
	}
}

func TestB100AdvanceStopsWhenParkingChangesAtRefresh(t *testing.T) {
	for _, tc := range []struct {
		name      string
		initial   b099Read
		refreshed b099Read
	}{
		{"parking to active", b100Parked(), b099Status("development", "completed")},
		{"parking to active without choices", b100Parked(), b099Status("development")},
		{"active to parking", b099Status("development", "completed"), b100Parked()},
		{"active to parking without choices", b099Status("development", "completed"), b099Status("blocked")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, transitioner, dispatches := b100Run(t, config.ActionAdvanceStatus, RunOptions{}, func(d *RunControllerDeps) {
				d.ActionSvc = b099Actions(map[string]string{"blocked": config.ActionAdvanceStatus, "development": config.ActionAdvanceStatus})
			}, tc.initial, tc.refreshed)
			require.Equal(t, "failed", result.Outcome)
			require.Contains(t, result.Error, "parking")
			require.Empty(t, transitioner.targets)
			require.Zero(t, dispatches)
		})
	}
}

func TestB100DryRunStopsAtSyntheticParkingStep(t *testing.T) {
	wf := workflow.NewService(b117WorkflowRoot(t, false))
	initial := b099Status("development", "on_hold")
	result, transitioner, dispatches := b100Run(t, config.ActionAdvanceStatus, RunOptions{DryRun: true}, func(d *RunControllerDeps) {
		d.WorkflowSvc = wf
		d.ActionSvc = b099Actions(map[string]string{"development": config.ActionAdvanceStatus, "on_hold": config.ActionAdvanceStatus})
	}, initial)
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, "on_hold", result.FinalStatus)
	require.Contains(t, result.Error, "dry run stopped")
	require.Empty(t, transitioner.targets)
	require.Zero(t, dispatches)
	require.Equal(t, 1, result.StagesCompleted)
	require.Len(t, result.Stages, 1)
	require.Equal(t, "development", result.Stages[0].Status)
}
