package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// b099Children scripts successive child lookups, repeating the last one. A nil
// entry is a lookup failure.
func b099Children(states ...*services.CascadeChildrenState) *MockCascadeChildrenService {
	return &MockCascadeChildrenService{DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
		state := states[0]
		if len(states) > 1 {
			states = states[1:]
		}
		if state == nil {
			return services.CascadeChildrenState{}, errB099
		}
		return *state, nil
	}}
}

func b099ChildRunner(result *RunResult, err error) CascadeChildRunner {
	return func(context.Context, string, string, RunOptions) (*RunResult, error) { return result, err }
}

var (
	b099OneChild = &services.CascadeChildrenState{
		Children:      []services.CascadeChild{{EntityType: models.EntityType("task"), Key: "E01-F01-002"}},
		TotalChildren: 1, NonTerminalChildren: 1,
	}
	b099AllTerminal = &services.CascadeChildrenState{TotalChildren: 1}
	b099Parent      = b099Status("in_progress", "ready_for_review")
	b099Done        = &RunResult{Outcome: "completed", FinalStatus: "completed"}
)

type b099CascadeCase struct {
	name     string
	reads    []b099Read
	children CascadeChildrenService
	runner   CascadeChildRunner
	dry      bool
	failMove bool
	want     b099Want
}

func (tc b099CascadeCase) run(t *testing.T) {
	t.Helper()
	transitioner := &b099Transitioner{reads: tc.reads}
	if tc.failMove {
		transitioner.transitionErr = errB099
	}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionCascade}))
	deps.ChildrenSvc = tc.children
	deps.RunChild = tc.runner
	b099Run(t, deps, RunOptions{EntityType: "feature", DryRun: tc.dry}, tc.want)
}

// b099CascadeFailure is the result of a cascade stage that fails in phase.
func b099CascadeFailure(phase, errText string, targets ...string) b099Want {
	return b099Want{outcome: "failed", final: "in_progress", phase: phase, errText: errText, targets: targets}
}

// P2: every cascade failure phase leaves the parent where it was.
func TestB099_P2_CascadeFailures(t *testing.T) {
	for _, tc := range []b099CascadeCase{
		{
			name: "no child runner", reads: []b099Read{b099Parent},
			want: b099CascadeFailure("cascade", "no child runner/dependency was injected"),
		},
		{
			name: "children lookup", reads: []b099Read{b099Parent}, children: b099Children(nil), runner: b099ChildRunner(b099Done, nil),
			want: b099CascadeFailure("cascade_children_lookup", "failed to list dispatchable children"),
		},
		{
			name: "child run", reads: []b099Read{b099Parent}, children: b099Children(b099OneChild), runner: b099ChildRunner(nil, errB099),
			want: b099CascadeFailure("cascade_child_run", "failed to run cascade child task E01-F01-002"),
		},
		{
			name: "parent status", reads: []b099Read{b099Parent, {err: errB099}}, children: b099Children(b099OneChild), runner: b099ChildRunner(b099Done, nil),
			want: b099CascadeFailure("cascade_parent_status", "failed to refresh parent status"),
		},
		{
			name: "children refresh", reads: []b099Read{b099Parent}, children: b099Children(b099OneChild, nil), runner: b099ChildRunner(b099Done, nil),
			want: b099CascadeFailure("cascade_children_refresh", "failed to refresh cascade children"),
		},
	} {
		t.Run(tc.name, tc.run)
	}
}

// P2: where the cascade goes after its children, including the hand-off to
// auto-advance from both branches.
func TestB099_P2_CascadeContinuations(t *testing.T) {
	advanced := b099Want{outcome: "no_action", final: "ready_for_review", completed: 1, stages: 1, targets: []string{"ready_for_review"}}
	paused := b099Want{outcome: "paused", final: "in_progress"}
	for _, tc := range []b099CascadeCase{
		{
			name: "progressed and now all terminal", reads: []b099Read{b099Parent, b099Parent, b099Status("ready_for_review")},
			children: b099Children(b099OneChild, b099AllTerminal), runner: b099ChildRunner(b099Done, nil), want: advanced,
		},
		{
			name: "progressed with work left", reads: []b099Read{b099Parent},
			children: b099Children(b099OneChild), runner: b099ChildRunner(b099Done, nil), want: paused,
		},
		{
			name: "parent moved", reads: []b099Read{b099Parent, b099Status("ready_for_review")},
			children: b099Children(b099OneChild), runner: b099ChildRunner(b099Done, nil),
			want: b099Want{outcome: "no_action", final: "ready_for_review"},
		},
		{
			name: "nothing ran and all terminal", reads: []b099Read{b099Parent, b099Status("ready_for_review")},
			children: b099Children(b099AllTerminal), runner: b099ChildRunner(b099Done, nil), want: advanced,
		},
	} {
		t.Run(tc.name, tc.run)
	}
}

// P3: auto-advance of a parent whose children are all terminal.
func TestB099_P3_CascadeAutoAdvance(t *testing.T) {
	for _, tc := range []b099CascadeCase{
		{
			name: "no transition pauses", reads: []b099Read{b099Status("in_progress")},
			want: b099Want{outcome: "paused", final: "in_progress", errText: "has no forward transition to auto-advance to"},
		},
		{
			name: "dry run", dry: true, reads: []b099Read{b099Parent},
			want: b099Want{outcome: "no_action", final: "ready_for_review", stages: 1},
		},
		{
			name: "dry run status read failure", dry: true, reads: []b099Read{b099Parent, {err: errB099}},
			want: b099Want{outcome: "failed", final: "in_progress", phase: "cascade", errText: errB099.Error(), stages: 1},
		},
		{
			name: "transition failure", failMove: true, reads: []b099Read{b099Parent},
			want: b099CascadeFailure("cascade_auto_advance", "auto-advance from in_progress to ready_for_review failed", "ready_for_review"),
		},
		{
			name: "terminal result completes", reads: []b099Read{b099Status("in_progress", "completed")},
			want: b099Want{outcome: "completed", final: "completed", completed: 1, stages: 1, targets: []string{"completed"}},
		},
		{
			name: "non-terminal result continues", reads: []b099Read{b099Parent, b099Status("ready_for_review")},
			want: b099Want{outcome: "no_action", final: "ready_for_review", completed: 1, stages: 1, targets: []string{"ready_for_review"}},
		},
	} {
		tc.children, tc.runner = b099Children(b099AllTerminal), b099ChildRunner(b099Done, nil)
		t.Run(tc.name, tc.run)
	}
}
