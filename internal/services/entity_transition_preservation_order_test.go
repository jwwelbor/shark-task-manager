package services

// B096 preservation inventory (plan assertion A1), row Q7: the order of the
// checks is route validity, evidence, force reason, backward reason, guard,
// update. Each case makes two adjacent checks fail where that is possible.

import (
	"maps"
	"slices"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shippedWorkflowCopy returns a copy of one shipped level workflow with a
// private status flow, so a test can change it.
func shippedWorkflowCopy(level string) *config.WorkflowConfig {
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{})
	wf := *root.ForLevel(level).GetWorkflow()
	flow := make(map[string][]string, len(wf.StatusFlow))
	for status, targets := range wf.StatusFlow {
		flow[status] = slices.Clone(targets)
	}
	wf.StatusFlow = flow
	return &wf
}

func TestB096Preservation_Q7_RouteBeforeEvidence(t *testing.T) {
	// The research pass target is removed from the flow, so both the route
	// check and the research gate would fail.
	wf := shippedWorkflowCopy(workflow.LevelBug)
	wf.StatusFlow["research"] = []string{"blocked"}
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: wf})
	rig := newPreservationRig("research")
	_, err := rig.apply(rig.wire(NewEntityService(root).ForLevel(workflow.LevelBug)),
		preservationMove{level: workflow.LevelBug, target: "repair_plan"})
	require.ErrorContains(t, err, "invalid transition from 'research' to 'repair_plan'")
	assert.NotContains(t, err.Error(), "from research")
	b110AssertOrderNoWrite(t, rig)
}

// A bug success target placed in an earlier phase is both unadmitted and
// backward without a reason; the evidence check reports first. A research phase
// has no phase order, so the research gate cannot meet the backward check.
func TestB096Preservation_Q7_EvidenceBeforeBackwardReason(t *testing.T) {
	wf := shippedWorkflowCopy(workflow.LevelBug)
	meta := maps.Clone(wf.StatusMetadata)
	target := meta["code_review"]
	target.Phase = "planning"
	meta["code_review"] = target
	wf.StatusMetadata, wf.RequireRejectionReason = meta, true
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: wf})
	svc := NewEntityService(root).ForLevel(workflow.LevelBug)
	var backward *BackwardReasonError
	_, err := svc.DetectBackward("development", "code_review", false, "")
	require.ErrorAs(t, err, &backward, "fixture must be backward")

	rig := newPreservationRig("development")
	_, err = rig.apply(rig.wire(svc), preservationMove{level: workflow.LevelBug, target: "code_review",
		features: DefaultTransitionFeatures()})
	require.ErrorContains(t, err, "validated gate result is required")
	b110AssertOrderNoWrite(t, rig)
}

// The force-reason check cannot fail together with the evidence check or the
// backward-reason check: force skips both. These two cases pin that.
func TestB096Preservation_Q7_ForceReasonExcludesEvidenceAndBackwardReason(t *testing.T) {
	moves := map[string]struct {
		status string
		move   preservationMove
	}{
		"research_pass": {status: "research", move: preservationMove{level: workflow.LevelFeature, target: "specification",
			opts: TransitionOptions{Force: true}, features: DefaultTransitionFeatures()}},
		"backward": {status: "development", move: backwardTask(TransitionOptions{Force: true})},
	}
	for name, tc := range moves {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig(tc.status)
			_, err := rig.move(tc.move)
			require.ErrorIs(t, err, ErrForceReasonRequired)
			b110AssertOrderNoWrite(t, rig)
		})
	}
}

func TestB096Preservation_Q7_ForceReasonBeforeGuard(t *testing.T) {
	rig := newPreservationRig("draft")
	svc := rig.guarded(workflow.LevelTask, false)
	_, err := rig.apply(svc, preservationMove{level: workflow.LevelTask, target: "development",
		opts: TransitionOptions{Force: true, GuardAdvance: true}})
	require.ErrorIs(t, err, ErrForceReasonRequired)
	b110AssertOrderNoWrite(t, rig)
}

func TestB096Preservation_Q7_BackwardReasonBeforeGuard(t *testing.T) {
	wf := shippedWorkflowCopy(workflow.LevelTask)
	wf.RequireRejectionReason = true
	rig := newPreservationRig("development")
	svc := rig.guarded(workflow.LevelTask, false)
	svc.workflowSvc = workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: wf}).ForLevel(workflow.LevelTask)
	_, err := rig.apply(svc, backwardTask(TransitionOptions{GuardAdvance: true}))
	var backward *BackwardReasonError
	require.ErrorAs(t, err, &backward)
	b110AssertOrderNoWrite(t, rig)
}

func TestB096Preservation_Q7_GuardBeforeUpdate(t *testing.T) {
	rig := newPreservationRig("draft")
	rig.updateErr = errPreservationBoom
	svc := rig.guarded(workflow.LevelTask, false)
	_, err := rig.apply(svc, preservationMove{level: workflow.LevelTask, target: "development",
		opts: TransitionOptions{GuardAdvance: true}})
	require.ErrorIs(t, err, ErrAdvanceGuardSessionRequired)
	b110AssertOrderNoWrite(t, rig)
}

// Q7: the evidence check runs against the resolved source, before the update.
func TestB096Preservation_Q7_EvidenceBeforeUpdate(t *testing.T) {
	rig := newPreservationRig("development")
	rig.updateErr = errPreservationBoom
	_, err := rig.move(preservationMove{level: workflow.LevelBug, target: "code_review"})
	require.ErrorContains(t, err, "validated gate result is required")
	require.NotErrorIs(t, err, errPreservationBoom)
	b110AssertOrderNoWrite(t, rig)
}

func b110AssertOrderNoWrite(t *testing.T, rig *preservationRig) {
	t.Helper()
	require.Equal(t, [4]int{}, [4]int{len(rig.updates), len(rig.history.rows), len(rig.notes.calls), len(rig.guard.recorded)})
	t.Log("B110_WITNESS manual.order-no-write")
}
