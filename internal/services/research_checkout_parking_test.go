package services

// B119 O5: a selected-checkout research gate keeps the parking-exit, resume and
// force semantics of the service; only the report location changes.

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// parkedExit drives an unforced exit from a feature parked at "blocked" after
// "research", with the fixture's checkout bound.
func (f *b119Fixture) parkedExit(t *testing.T, target string, opts TransitionOptions) (*preservationRig, *parkedReader, error) {
	t.Helper()
	rig := newPreservationRig("blocked")
	reader := &parkedReader{preservationHistory: rig.history, past: parkedPath("research", "blocked")}
	svc := NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelFeature)
	svc.SetHistoryRepo(reader)
	svc.SetNoteRepo(rig.notes)
	opts.ResearchCheckout = &f.binding
	parked := *f.feature
	parked.Status = "blocked"
	_, err := svc.TransitionStatus(context.Background(), &b119FeatureRepo{preservationRig: rig, feature: &parked},
		models.EntityTypeFeature, f.feature.Key, target, opts, DefaultTransitionFeatures(), nil)
	return rig, reader, err
}

func TestB119O5_ResumeToOriginReadsNoReport(t *testing.T) {
	f := newB119Fixture(t) // no report exists anywhere
	rig, _, err := f.parkedExit(t, "research", TransitionOptions{})
	require.NoError(t, err)
	require.Len(t, rig.history.rows, 1)
	require.Equal(t, []string{"set:research"}, rig.updates)
}

func TestB119O5_GatedParkedExitReadsTheBoundReport(t *testing.T) {
	t.Run("worker_valid_parent_absent_advances", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.wt, b119ValidReport)
		rig, _, err := f.parkedExit(t, "specification", TransitionOptions{})
		require.NoError(t, err)
		require.Len(t, rig.history.rows, 1)
	})
	t.Run("worker_invalid_parent_valid_fails", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.parent, b119ValidReport)
		f.write(t, f.wt, "invalid report")
		rig, _, err := f.parkedExit(t, "specification", TransitionOptions{})
		require.Error(t, err)
		rig.requireNoWrite(t)
	})
}

func TestB119O5_ForceRequiresReasonAndSkipsReport(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.parent, b119ValidReport)
	f.write(t, f.wt, "invalid report")
	rig, _, err := f.parkedExit(t, "specification", TransitionOptions{Force: true})
	require.ErrorIs(t, err, ErrForceReasonRequired)
	rig.requireNoWrite(t)
	rig, _, err = f.parkedExit(t, "specification", TransitionOptions{Force: true, Reason: "owner override"})
	require.NoError(t, err)
	require.Len(t, rig.history.rows, 1)
}
