package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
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

func TestB100PreviewValidationEnforcesResearchEvidence(t *testing.T) {
	root := b104Root(t, "  research: {phase: research, outcomes: "+b104Routes+"}\n")
	f := newParkedFixture(root, "feature", "research")
	err := f.svc.ValidatePreviewTransition(context.Background(), f.rig, models.EntityTypeFeature, "KEY", "research", "spec", TransitionOptions{}, DefaultTransitionFeatures())
	require.ErrorContains(t, err, "cannot advance feature KEY from research")
	f.rig.requireNoWrite(t)
}

func TestB100PreviewResearchValidReportContinuesWithoutWrites(t *testing.T) {
	f := newB119Fixture(t)
	rig := newPreservationRig("research")
	repo := &b119FeatureRepo{preservationRig: rig, feature: f.feature}
	svc := rig.wire(NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelFeature))
	err := svc.ValidatePreviewTransition(context.Background(), repo, models.EntityTypeFeature, f.feature.Key, "research", "specification", TransitionOptions{}, DefaultTransitionFeatures())
	require.ErrorContains(t, err, "cannot advance feature")
	rig.requireNoWrite(t)
	f.write(t, f.parent, b119ValidReport)
	err = svc.ValidatePreviewTransition(context.Background(), repo, models.EntityTypeFeature, f.feature.Key, "research", "specification", TransitionOptions{}, DefaultTransitionFeatures())
	require.NoError(t, err)
	rig.requireNoWrite(t)
}

func TestB100PreviewBackwardUsesProjectedSourceAndReason(t *testing.T) {
	rig := newPreservationRig("draft")
	svc := rig.wire(NewEntityService(newTestEpicWorkflowServiceForBackward(t)).ForLevel("epic"))
	err := svc.ValidatePreviewTransition(context.Background(), rig, models.EntityTypeEpic, "E16", "active", "draft", TransitionOptions{}, DefaultTransitionFeatures())
	require.ErrorIs(t, err, ErrReasonRequired)
	require.ErrorContains(t, err, "backward transition from 'active' to 'draft' requires --reason flag")
	rig.requireNoWrite(t)
	err = svc.ValidatePreviewTransition(context.Background(), rig, models.EntityTypeEpic, "E16", "active", "draft", TransitionOptions{Reason: "cascade completion: all child work terminal"}, DefaultTransitionFeatures())
	require.NoError(t, err)
	rig.requireNoWrite(t)
}
