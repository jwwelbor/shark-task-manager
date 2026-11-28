package services

// B096 plan assertion A6: every shipped parking step against every workable
// origin and target.

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingStore is the sweep store with a history read counter.
type countingStore struct {
	sweepStore
	reads int
}

func (s *countingStore) ListByEntity(ctx context.Context, entityType models.EntityType, id int64) ([]*models.EntityHistory, error) {
	s.reads++
	return s.sweepStore.ListByEntity(ctx, entityType, id)
}

type parkingSweep struct {
	root          *workflow.Service
	level, origin string
}

func (p parkingSweep) service(store *countingStore) *EntityService {
	svc := NewEntityService(p.root).ForLevel(p.level)
	svc.SetHistoryRepo(store)
	return svc
}

func (p parkingSweep) move(svc *EntityService, store *countingStore, target string, force bool) error {
	_, err := svc.TransitionStatus(context.Background(), store, models.EntityType(p.level), "KEY", target,
		TransitionOptions{Force: force, Reason: "sweep"}, DefaultTransitionFeatures(), nil)
	return err
}

// direct is the unforced transition from the origin.
func (p parkingSweep) direct(target string) error {
	store := &countingStore{sweepStore: sweepStore{status: p.origin}}
	return p.move(p.service(store), store, target, false)
}

// parked parks from the origin, then exits unforced.
func (p parkingSweep) parked(t *testing.T, park, target string) (*countingStore, error) {
	t.Helper()
	store := &countingStore{sweepStore: sweepStore{status: p.origin}}
	svc := p.service(store)
	force := !p.root.ForLevel(p.level).IsValidTransition(p.origin, park)
	require.NoError(t, p.move(svc, store, park, force))
	require.Zero(t, store.reads, "parking reads no history")
	return store, p.move(svc, store, target, false)
}

// resultClass names the evidence gate that rejected a transition.
func resultClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case strings.Contains(err.Error(), "from research"):
		return "research"
	case strings.Contains(err.Error(), "validated gate result is required"):
		return "admission"
	}
	return err.Error()
}

// checkExit asserts one exit and reports whether history was read.
func (p parkingSweep) checkExit(t *testing.T, gated bool, park, target string) {
	t.Helper()
	store, err := p.parked(t, park, target)
	name := p.level + ": " + p.origin + " -> " + park + " -> " + target
	if !gated {
		assert.NoError(t, err, name)
		assert.Zero(t, store.reads, name)
		return
	}
	switch wf := p.root.ForLevel(p.level); {
	case target == p.origin:
		assert.NoError(t, err, name)
	case wf.IsValidTransition(p.origin, target):
		assert.Equal(t, resultClass(p.direct(target)), resultClass(err), name)
	default:
		assert.ErrorIs(t, err, ErrParkingExitNotAllowed, name)
		assert.Equal(t, park, store.status, name)
	}
}

// sweepExits runs every origin, parking step and target of one level.
func sweepExits(t *testing.T, root *workflow.Service, level string, gated bool) {
	t.Helper()
	parking, workable := sweepSteps(root.ForLevel(level))
	require.NotEmpty(t, parking)
	require.NotEmpty(t, workable)
	for _, origin := range workable {
		sweep := parkingSweep{root: root, level: level, origin: origin}
		for _, park := range parking {
			for _, target := range workable {
				sweep.checkExit(t, gated, park, target)
			}
		}
	}
}

func TestB096_A6_ShippedWorkflowExitSweep(t *testing.T) {
	root := shippedRoot()
	gated := []string{
		workflow.LevelBug, workflow.LevelChange, workflow.LevelEpic, workflow.LevelFeature, workflow.LevelTechDebt,
	}
	for _, level := range sweepLevels {
		t.Run(level, func(t *testing.T) { sweepExits(t, root, level, slices.Contains(gated, level)) })
	}
}
