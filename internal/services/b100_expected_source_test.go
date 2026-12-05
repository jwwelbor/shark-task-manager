package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestB100ExpectedSourceFailsBeforeIdempotency(t *testing.T) {
	rig := newPreservationRig("development")
	svc := rig.service("task")
	_, err := svc.TransitionStatus(context.Background(), rig, models.EntityTypeTask, "KEY", "development", TransitionOptions{ExpectedSource: "draft"}, DefaultTransitionFeatures(), nil)
	require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
	rig.requireNoWrite(t)
}

func TestB100ExpectedSourceUsesConditionalWrite(t *testing.T) {
	rig := newPreservationRig("draft")
	rig.stale = true
	svc := rig.service("task")
	_, err := svc.TransitionStatus(context.Background(), rig, models.EntityTypeTask, "KEY", "development", TransitionOptions{ExpectedSource: "draft"}, DefaultTransitionFeatures(), nil)
	require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
	require.Equal(t, []string{"cas:draft>development"}, rig.updates)
	require.Empty(t, rig.history.rows)
	require.Empty(t, rig.notes.calls)
	require.Empty(t, rig.guard.recorded)
}

func TestB100ExpectedSourceGuardCompensatesFailedConditionalWrite(t *testing.T) {
	rig := newPreservationRig("draft")
	rig.stale = true
	svc := rig.guarded("task", false)
	opts := fullGuardOpts()
	opts.ExpectedSource = "draft"
	_, err := svc.TransitionStatus(context.Background(), rig, models.EntityTypeTask, "KEY", "development", opts, DefaultTransitionFeatures(), nil)
	require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
	require.Equal(t, []string{"cas:draft>development"}, rig.updates)
	require.Equal(t, []string{"s1|draft|pass"}, rig.guard.recorded)
	require.Equal(t, rig.guard.recorded, rig.guard.deleted)
	require.Empty(t, rig.history.rows)
	require.Empty(t, rig.notes.calls)
}

func TestB100ExpectedSourceGuardDoesNotRecordStaleRead(t *testing.T) {
	rig := newPreservationRig("development")
	svc := rig.guarded("task", false)
	opts := fullGuardOpts()
	opts.ExpectedSource = "draft"
	_, err := svc.TransitionStatus(context.Background(), rig, models.EntityTypeTask, "KEY", "development", opts, DefaultTransitionFeatures(), nil)
	require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
	rig.requireNoWrite(t)
	require.Empty(t, rig.guard.deleted)
}

func TestB100ExpectedSourceUsesRawAliasForConditionalWrite(t *testing.T) {
	wf := shippedWorkflowCopy("task")
	steps := make(map[string]*config.Step, len(wf.Steps))
	for key, step := range wf.Steps {
		steps[key] = step
	}
	development := *steps["development"]
	development.Aliases = []string{"old_development"}
	steps["development"] = &development
	wf.Steps = steps
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: wf})
	rig := newPreservationRig("old_development")
	svc := rig.wire(NewEntityService(root).ForLevel("task"))
	result, err := svc.TransitionStatus(context.Background(), rig, models.EntityTypeTask, "KEY", "completed", TransitionOptions{ExpectedSource: "development"}, DefaultTransitionFeatures(), nil)
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Equal(t, []string{"cas:old_development>completed"}, rig.updates)
	require.Len(t, rig.history.rows, 1)
	require.Equal(t, "old_development", *rig.history.rows[0].FromStatus)
}
