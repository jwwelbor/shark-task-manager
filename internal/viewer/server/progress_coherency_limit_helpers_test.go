package server

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type featureStatusMutation struct {
	name   string
	mutate func(context.Context, *ServiceContainer) error
}

func featureStatusMutations() []featureStatusMutation {
	return []featureStatusMutation{
		{
			name: "transition",
			mutate: func(ctx context.Context, container *ServiceContainer) error {
				_, err := container.FeatureService.TransitionStatus(ctx, "E01-F01", "completed", services.TransitionOptions{})
				return err
			},
		},
		{
			name: "explicit update",
			mutate: func(ctx context.Context, container *ServiceContainer) error {
				status := models.FeatureStatusCompleted
				_, err := container.FeatureService.UpdateFeature(ctx, "E01-F01", services.FeatureUpdates{Status: &status})
				return err
			},
		},
		{
			name: "conditional update",
			mutate: func(ctx context.Context, container *ServiceContainer) error {
				updated, err := container.FeatureService.UpdateFeatureStatusIfNotOverridden(ctx, "E01-F01", models.FeatureStatusCompleted)
				if err == nil && !updated {
					return errors.New("conditional feature update was unexpectedly skipped")
				}
				return err
			},
		},
	}
}

type featureCascadeMutation struct {
	name       string
	taskStatus string
	mutate     func(context.Context, *ServiceContainer, int64) error
}

func featureCascadeMutations() []featureCascadeMutation {
	return []featureCascadeMutation{
		{
			name:       "task cascade",
			taskStatus: "todo",
			mutate: func(ctx context.Context, container *ServiceContainer, _ int64) error {
				return container.FeatureService.CascadeFeatureStatusToTasks(ctx, "E01-F01", models.TaskStatus("completed"))
			},
		},
		{
			name:       "progress recalculation",
			taskStatus: "completed",
			mutate: func(ctx context.Context, container *ServiceContainer, featureID int64) error {
				return container.FeatureService.RecalculateAndSetProgress(ctx, featureID)
			},
		},
		{
			name:       "progress recalculation by key",
			taskStatus: "completed",
			mutate: func(ctx context.Context, container *ServiceContainer, _ int64) error {
				return container.FeatureService.RecalculateAndSetProgressByKey(ctx, "E01-F01")
			},
		},
	}
}

func assertFeatureCreateOutcome(t *testing.T, fixture *progressCoherencyFixture, input services.CreateFeatureInput, wantEpicStatus string, wantHistory int) {
	t.Helper()
	feature, err := fixture.services.FeatureService.CreateFeature(context.Background(), input)
	require.NoError(t, err)
	require.NotNil(t, feature)
	assert.Equal(t, wantEpicStatus, entityStatus(t, fixture.db, "epics", fixture.epicID))
	assert.Equal(t, wantHistory, rowCount(t, fixture.db, "entity_history", "entity_type = 'epic'"))
}

func assertTaskAuxTransitionRollback(t *testing.T, opts services.TransitionOptions, table, where string) {
	t.Helper()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	fixture.injectAggregateFailure(failFeatureRead)

	_, err := fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "completed", opts)

	require.ErrorIs(t, err, errInjectedAggregateFailure)
	assert.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", taskID))
	assert.Equal(t, 0, rowCount(t, fixture.db, table, where))
}
