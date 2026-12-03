package services

// B110: an explicit legacy runner outcome on a backward route carries no
// caller reason, so the shared flow synthesizes "release outcome: <outcome>".

import (
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB110_ExplicitBackwardOutcomeSynthesizesReason(t *testing.T) {
	rig := newPreservationRig("development")
	m := backwardTask(TransitionOptions{Outcome: "fail", SynthesizeBackwardReason: "fail"})
	result, err := rig.move(m)
	require.NoError(t, err)
	assert.True(t, result.IsBackward)
	assert.Equal(t, "release outcome: fail", result.Reason)
	require.Len(t, rig.history.rows, 1)
	assert.Equal(t, []string{"development>draft:release outcome: fail"}, rig.notes.calls)
	assert.Equal(t, []string{"set:draft"}, rig.updates)
}

func TestB110_SynthesisKeepsExplicitReason(t *testing.T) {
	rig := newPreservationRig("development")
	result, err := rig.move(backwardTask(TransitionOptions{Reason: "mine", SynthesizeBackwardReason: "fail"}))
	require.NoError(t, err)
	assert.Equal(t, "mine", result.Reason)
}

func TestB110_SynthesisNotAppliedToForwardOrForce(t *testing.T) {
	rig := newPreservationRig("draft")
	result, err := rig.move(preservationMove{level: workflow.LevelTask, target: "development",
		opts: TransitionOptions{SynthesizeBackwardReason: "pass"}, features: DefaultTransitionFeatures()})
	require.NoError(t, err)
	assert.Empty(t, result.Reason)

	rig = newPreservationRig("development")
	_, err = rig.move(backwardTask(TransitionOptions{Force: true, SynthesizeBackwardReason: "fail"}))
	require.ErrorIs(t, err, ErrForceReasonRequired)
	rig.requireNoWrite(t)
}

func TestB110_SimpleFeaturesIgnoreSynthesis(t *testing.T) {
	rig := newPreservationRig("development")
	m := backwardTask(TransitionOptions{SynthesizeBackwardReason: "fail"})
	m.features = SimpleTransitionFeatures()
	result, err := rig.move(m)
	require.NoError(t, err)
	assert.Empty(t, result.Reason)
	assert.Empty(t, rig.notes.calls)
}

func TestB110_ManualBackwardWithoutReasonStillFails(t *testing.T) {
	rig := newPreservationRig("development")
	_, err := rig.move(backwardTask(TransitionOptions{}))
	var backward *BackwardReasonError
	require.ErrorAs(t, err, &backward)
	rig.requireNoWrite(t)
}

func TestB110_SynthesisRequestNotDecodableFromJSON(t *testing.T) {
	var opts TransitionOptions
	require.NoError(t, json.Unmarshal([]byte(`{"SynthesizeBackwardReason":"fail","synthesize_backward_reason":"fail"}`), &opts))
	require.Empty(t, opts.SynthesizeBackwardReason)
	t.Log("B110_WITNESS manual.json-field-unset")
	rig := newPreservationRig("development")
	_, err := rig.move(backwardTask(opts))
	var backward *BackwardReasonError
	require.ErrorAs(t, err, &backward)
	require.Equal(t, [4]int{}, [4]int{len(rig.updates), len(rig.history.rows), len(rig.notes.calls), len(rig.guard.recorded)})
	t.Log("B110_WITNESS manual.json-no-write")
}

// The task adapter captured the caller's (empty) reason at construction; the
// shared flow must hand it the synthesized reason so the task_history write and
// repository rejection note carry it too.
func TestB110_TaskAdapterReceivesSynthesizedReason(t *testing.T) {
	adapter := &taskEntityRepoAdapter{opts: &statusTransitionOpts{}}
	rig := newPreservationRig("development")
	t.Run("sink_set", func(t *testing.T) {
		svc := rig.service(workflow.LevelTask)
		tr := &transition{repo: adapter, source: "development", target: "draft",
			opts: TransitionOptions{SynthesizeBackwardReason: "fail"}}
		svc.synthesizeOutcomeReason(tr, DefaultTransitionFeatures(), true)
		require.NotNil(t, adapter.opts.reason)
		assert.Equal(t, "release outcome: fail", *adapter.opts.reason)
	})
	t.Run("forward_leaves_adapter_untouched", func(t *testing.T) {
		fresh := &taskEntityRepoAdapter{opts: &statusTransitionOpts{}}
		svc := rig.service(workflow.LevelTask)
		tr := &transition{repo: fresh, source: "draft", target: "development",
			opts: TransitionOptions{SynthesizeBackwardReason: "pass"}}
		svc.synthesizeOutcomeReason(tr, DefaultTransitionFeatures(), false)
		assert.Nil(t, fresh.opts.reason)
	})
}

func TestB110_SynthesisHelperExcludesForce(t *testing.T) {
	rig := newPreservationRig("development")
	adapter := &taskEntityRepoAdapter{opts: &statusTransitionOpts{}}
	tr := &transition{repo: adapter, opts: TransitionOptions{Force: true, SynthesizeBackwardReason: "fail"}}
	rig.service(workflow.LevelTask).synthesizeOutcomeReason(tr, DefaultTransitionFeatures(), true)
	require.Empty(t, tr.opts.Reason)
	require.Nil(t, adapter.opts.reason)
}
