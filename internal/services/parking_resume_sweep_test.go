package services

import (
	"context"
	"sort"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sweepStore is an in-memory entity repository and entity history.
type sweepStore struct {
	noopEntityRepo
	status string
	rows   []*models.EntityHistory
}

func (s *sweepStore) GetByKey(_ context.Context, key string) (models.Entity, error) {
	return &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: key}, Status: models.TaskStatus(s.status)}, nil
}

func (s *sweepStore) UpdateStatus(_ context.Context, _ int64, status string) error {
	s.status = status
	return nil
}

func (s *sweepStore) UpdateStatusIfCurrent(ctx context.Context, id int64, _, status string) (bool, error) {
	return true, s.UpdateStatus(ctx, id, status)
}

func (s *sweepStore) Create(_ context.Context, history *models.EntityHistory) error {
	history.ID = int64(len(s.rows) + 1)
	s.rows = append(s.rows, history)
	return nil
}

func (s *sweepStore) ListByEntity(context.Context, models.EntityType, int64) ([]*models.EntityHistory, error) {
	return s.rows, nil
}

var sweepLevels = []string{
	workflow.LevelEpic, workflow.LevelFeature, workflow.LevelTask, workflow.LevelSprint,
	workflow.LevelBug, workflow.LevelChange, workflow.LevelTechDebt,
}

// sweepSteps splits a shipped workflow into parking and workable steps.
func sweepSteps(wf *workflow.Service) (parking, workable []string) {
	for name, step := range wf.GetWorkflow().Steps {
		switch {
		case step.Parking:
			parking = append(parking, name)
		case !step.Terminal:
			workable = append(workable, name)
		}
	}
	sort.Strings(parking)
	sort.Strings(workable)
	return parking, workable
}

// parkAndResume parks an entity from origin through each step of route using the
// production transition service, then asks the resolver for the default target.
func parkAndResume(t *testing.T, root *workflow.Service, level, origin string, route ...string) string {
	t.Helper()
	ctx, entityType := context.Background(), models.EntityType(level)
	store := &sweepStore{status: origin}
	transitions := NewEntityService(root).ForLevel(level)
	transitions.SetHistoryRepo(store)
	for _, target := range route {
		opts := TransitionOptions{
			Force:  !root.ForLevel(level).IsValidTransition(store.status, target),
			Reason: "park",
		}
		_, err := transitions.TransitionStatus(ctx, store, entityType, "KEY", target, opts, DefaultTransitionFeatures(), nil)
		require.NoError(t, err, "%s: %s -> %s", level, store.status, target)
	}
	info, err := transitions.GetNextStatus(ctx, store, entityType, "KEY", nil)
	require.NoError(t, err)
	registry := NewEntityRegistry()
	registry.Register(entityType, store)
	got, err := NewParkingResumeService(root, registry, store).DefaultAdvanceTarget(ctx, info)
	require.NoError(t, err, "%s: parked %s via %v", level, origin, route)
	return got
}

// A5: every shipped parking step resumes every workable origin, including
// chained parks, and keeps the shape the excluded runner paths depend on.
func TestParkingResume_A5_ShippedWorkflowSweep(t *testing.T) {
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{})
	total := 0
	for _, level := range sweepLevels {
		wf := root.ForLevel(level)
		parking, workable := sweepSteps(wf)
		require.NotEmpty(t, parking, level)
		total += len(parking)
		for _, park := range parking {
			assert.Equal(t, action.ActionPause, wf.GetWorkflow().Steps[park].Action, "%s.%s", level, park)
			assert.GreaterOrEqual(t, len(wf.GetValidTransitions(park)), 2, "%s.%s", level, park)
		}
		for _, origin := range workable {
			t.Run(level+"/"+origin, func(t *testing.T) { sweepOrigin(t, root, level, origin, parking) })
		}
	}
	assert.Equal(t, 12, total, "shipped parking steps")
}

func sweepOrigin(t *testing.T, root *workflow.Service, level, origin string, parking []string) {
	t.Helper()
	for _, first := range parking {
		assert.Equal(t, origin, parkAndResume(t, root, level, origin, first), "parked at %s", first)
		for _, second := range parking {
			if second != first {
				assert.Equal(t, origin, parkAndResume(t, root, level, origin, first, second), "%s then %s", first, second)
			}
		}
	}
}
