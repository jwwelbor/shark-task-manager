package runner

// B119 O5/O7: custom-named research and parking steps, automatic and cascade
// advances, and unselected callers, against the real transition service.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

// customFeatureWorkflow names its research step "discovery" and its parking
// step "shelved"; nothing in it matches a shipped name.
const customFeatureWorkflow = `version: "1.0"
start: intake
steps:
  intake:
    phase: planning
    outcomes: {pass: discovery, fail: intake, blocked: shelved}
  discovery:
    phase: research
    responsibility: agent
    action: spawn_agent
    agent: researcher
    provider: anthropic
    model: sonnet
    prompt: feature/research.md
    skills: [research]
    outcomes: {pass: design, fail: intake, blocked: shelved}
  design:
    phase: planning
    outcomes: {pass: finished, fail: discovery, blocked: shelved}
  shelved:
    phase: paused
    parking: true
  finished:
    phase: done
    terminal: true
`

func customRig(t *testing.T) *researchrig.Rig {
	t.Helper()
	return researchrig.NewWith(t, researchrig.Options{FeatureWorkflow: customFeatureWorkflow, Status: "discovery"})
}

func requireStatus(t *testing.T, r *researchrig.Rig, want string) {
	t.Helper()
	assert.Equal(t, want, r.Status())
}

// TC-O5-custom-legacy: a custom-named research step is gated by the same rule.
func TestB119O5CustomNamedStepLegacyDispatch(t *testing.T) {
	t.Run("worker_valid_parent_absent_advances", func(t *testing.T) {
		r := customRig(t)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		driveLegacy(t, r, "discovery", r.Linked, nil)
		requireStatus(t, r, "design")
	})
	t.Run("worker_invalid_parent_valid_does_not_advance", func(t *testing.T) {
		r := customRig(t)
		r.WriteReport(t, r.Parent, researchrig.ValidReport)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		driveLegacy(t, r, "discovery", r.Linked, nil)
		requireStatus(t, r, "discovery")
		r.RequireNoWrites(t)
	})
}

func parkedExit(t *testing.T, r *researchrig.Rig, target string, opts services.TransitionOptions) error {
	t.Helper()
	binding, err := checkout.Bind(context.Background(), r.Linked)
	require.NoError(t, err)
	opts.ResearchCheckout = &binding
	_, err = r.EntityTransitioner().TransitionStatus(context.Background(), researchrig.Key, target, opts)
	return err
}

// TC-O5-parked: legal exits of a custom-named parking step.
func TestB119O5CustomNamedParkedExits(t *testing.T) {
	park := func(t *testing.T) *researchrig.Rig {
		r := customRig(t)
		r.ParkAlong("intake", "discovery", "shelved")
		return r
	}
	t.Run("resume_to_origin_reads_no_report", func(t *testing.T) {
		r := park(t) // no report exists anywhere
		require.NoError(t, parkedExit(t, r, "discovery", services.TransitionOptions{}))
		requireStatus(t, r, "discovery")
	})
	t.Run("gated_exit_reads_bound_copy_valid", func(t *testing.T) {
		r := park(t)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		r.WriteReport(t, r.Parent, researchrig.InvalidReport)
		require.NoError(t, parkedExit(t, r, "design", services.TransitionOptions{}))
	})
	t.Run("gated_exit_reads_bound_copy_invalid", func(t *testing.T) {
		r := park(t)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		r.WriteReport(t, r.Parent, researchrig.ValidReport)
		require.Error(t, parkedExit(t, r, "design", services.TransitionOptions{}))
		requireStatus(t, r, "shelved")
		r.RequireNoWrites(t)
	})
	t.Run("force_needs_reason_and_reads_nothing", func(t *testing.T) {
		r := park(t)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		require.ErrorIs(t, parkedExit(t, r, "design", services.TransitionOptions{Force: true}), services.ErrForceReasonRequired)
		r.RequireNoWrites(t)
		require.NoError(t, parkedExit(t, r, "design", services.TransitionOptions{Force: true, Reason: "owner override"}))
		requireStatus(t, r, "design")
	})
	t.Run("illegal_exit_is_still_rejected", func(t *testing.T) {
		r := park(t)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		require.Error(t, parkedExit(t, r, "finished", services.TransitionOptions{}))
		requireStatus(t, r, "shelved")
		r.RequireNoWrites(t)
	})
}

// driveAdvance runs the automatic (no-agent) research step of a custom workflow.
func driveAdvance(t *testing.T, r *researchrig.Rig, workdir string) {
	t.Helper()
	deps := b099Deps(r.EntityTransitioner(), b099Actions(map[string]string{"discovery": config.ActionAdvanceStatus}))
	deps.WorkflowSvc = r.Workflow()
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	_, err = ctrl.Run(context.Background(), researchrig.Key, RunOptions{
		EntityType: "feature", SessionID: "s", RunID: "run-auto", ProjectRoot: r.Parent, WorkingDir: workdir,
		Observability: obsEnabled(0),
	})
	require.NoError(t, err)
}

// TC-O7-auto: an automatic research advance reads the bound copy when selected
// and the parent when not.
func TestB119O7AutomaticAdvanceReadsSelectedOrParent(t *testing.T) {
	cases := []struct {
		name, workdirOf, worker, parent, want string
	}{
		{"selected_worker_valid", "linked", researchrig.ValidReport, researchrig.InvalidReport, "design"},
		{"selected_worker_invalid", "linked", researchrig.InvalidReport, researchrig.ValidReport, "discovery"},
		{"unselected_parent_valid", "", researchrig.InvalidReport, researchrig.ValidReport, "design"},
		{"unselected_parent_invalid", "", researchrig.ValidReport, researchrig.InvalidReport, "discovery"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := customRig(t)
			r.WriteReport(t, r.Linked, c.worker)
			r.WriteReport(t, r.Parent, c.parent)
			workdir := ""
			if c.workdirOf == "linked" {
				workdir = r.Linked
			}
			driveAdvance(t, r, workdir)
			requireStatus(t, r, c.want)
		})
	}
}

// TC-O7-cascade: a cascade parent's completion auto-advance carries the binding.
func TestB119O7CascadeParentAdvanceReadsBoundCopy(t *testing.T) {
	for _, c := range []struct {
		name, worker, parent, want string
	}{
		{"worker_valid_parent_invalid", researchrig.ValidReport, researchrig.InvalidReport, "design"},
		{"worker_invalid_parent_valid", researchrig.InvalidReport, researchrig.ValidReport, "discovery"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := customRig(t)
			r.WriteReport(t, r.Linked, c.worker)
			r.WriteReport(t, r.Parent, c.parent)
			binding, err := checkout.Bind(context.Background(), r.Linked)
			require.NoError(t, err)
			tr := r.EntityTransitioner()
			info, err := tr.GetNextStatus(context.Background(), researchrig.Key)
			require.NoError(t, err)
			deps := b099Deps(tr, b099Actions(nil))
			deps.WorkflowSvc = r.Workflow()
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			ctrl.autoAdvanceCascadeParent(context.Background(), researchrig.Key, "discovery", info,
				RunOptions{EntityType: "feature", SessionID: "s", ProjectRoot: r.Parent, ResearchCheckout: &binding},
				&RunResult{}, time.Now(), time.Now())
			requireStatus(t, r, c.want)
		})
	}
}

// TC-O7-parent-only: a caller that supplies no selection (sprint start passes
// zero TransitionOptions) reads the parent even when a worker copy exists.
func TestB119O7UnselectedTransitionReadsParentDespiteWorkerCopy(t *testing.T) {
	r := customRig(t)
	r.WriteReport(t, r.Linked, researchrig.InvalidReport)
	r.WriteReport(t, r.Parent, researchrig.ValidReport)
	_, err := r.EntityTransitioner().TransitionStatus(context.Background(), researchrig.Key, "design", services.TransitionOptions{})
	require.NoError(t, err)
	requireStatus(t, r, "design")
}
