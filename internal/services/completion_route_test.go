package services

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// B105: completing a feature or epic must not skip its review and approval
// steps. --force stays the explicit override.
func TestB105_FeatureCompletionFollowsTheWorkflow(t *testing.T) {
	for _, tc := range []struct {
		status string
		force  bool
		ok     bool
	}{
		{"development", false, false},
		{"development", true, true},
		{"on_hold", false, false},
		{"approval", false, true},
		{"completed", false, true},
	} {
		written := false
		repo := &mockFeatureRepo{
			getByKeyFn: func(_ context.Context, key string) (*models.Feature, error) {
				return &models.Feature{BaseEntity: models.BaseEntity{ID: 1, Key: key}, Status: models.FeatureStatus(tc.status)}, nil
			},
			updateFn: func(context.Context, *models.Feature) error { written = true; return nil },
		}
		svc := NewFeatureService(repo, NewEntityService(workflow.NewService("")), featureRepoAsEntityRepo(repo), nil, nil)

		_, err := svc.CompleteFeature(context.Background(), "E07-F01", tc.force)

		if tc.ok {
			require.NoError(t, err, "%+v", tc)
			continue
		}
		requireCompletionRejected(t, err, tc.status)
		require.False(t, written, "a rejected completion must not write")
	}
}

func TestB105_EpicCompletionFollowsEveryWorkflow(t *testing.T) {
	svc := NewEpicService(&mockEpicRepo{}, NewEntityService(workflow.NewService("")), epicRepoAsEntityRepo(&mockEpicRepo{}), nil, nil)
	epic := func(status string) *models.Epic {
		return &models.Epic{BaseEntity: models.BaseEntity{Key: "E07"}, Status: models.EpicStatus(status)}
	}
	features := func(statuses ...string) []*models.Feature {
		var out []*models.Feature
		for _, status := range statuses {
			out = append(out, &models.Feature{BaseEntity: models.BaseEntity{Key: "E07-F01"}, Status: models.FeatureStatus(status)})
		}
		return out
	}

	requireCompletionRejected(t, svc.requireEpicCompletionRoutes(epic("active"), features("completed"), false), "active")
	requireCompletionRejected(t, svc.requireEpicCompletionRoutes(epic("integration_review"), features("completed", "code_review"), false), "code_review")
	requireCompletionRejected(t, svc.requireEpicCompletionRoutes(epic("blocked"), features("completed"), false), "blocked")
	requireCompletionRejected(t, svc.requireEpicCompletionRoutes(epic("integration_review"), features("on_hold"), false), "on_hold")
	require.NoError(t, svc.requireEpicCompletionRoutes(epic("integration_review"), features("completed", "cancelled", "approval"), false))
	require.NoError(t, svc.requireEpicCompletionRoutes(epic("active"), features("code_review"), true))
}

func requireCompletionRejected(t *testing.T, err error, status string) {
	t.Helper()
	var rejected *TransitionRejectedError
	require.True(t, errors.As(err, &rejected), "got %v", err)
	require.Contains(t, rejected.ClientMessage, status)
}
