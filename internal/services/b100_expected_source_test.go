package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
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
