package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestB100PreviewValidationDoesNotWrite(t *testing.T) {
	rig := newPreservationRig("draft")
	svc := rig.service("task")
	err := svc.ValidatePreviewTransition(context.Background(), rig, models.EntityTypeTask, "KEY", "draft", "development", TransitionOptions{}, DefaultTransitionFeatures())
	require.NoError(t, err)
	rig.requireNoWrite(t)
	err = svc.ValidatePreviewTransition(context.Background(), rig, models.EntityTypeTask, "KEY", "draft", "not-a-status", TransitionOptions{}, DefaultTransitionFeatures())
	require.Error(t, err)
	rig.requireNoWrite(t)
}

func TestB100PreviewValidationEnforcesBugAdmissionAtProjectedSource(t *testing.T) {
	rig := newPreservationRig("draft")
	svc := rig.service("bug")
	err := svc.ValidatePreviewTransition(context.Background(), rig, models.EntityTypeBug, "B001", "development", "code_review", TransitionOptions{}, DefaultTransitionFeatures())
	require.ErrorContains(t, err, "a validated gate result is required")
	rig.requireNoWrite(t)
}
