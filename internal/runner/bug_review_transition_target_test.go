package runner

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// A bound reason, run and digest do not show which transition happened. Credit
// and history evidence must come from the configured destination only.
var tc001WrongDestinations = []string{"qa", "code_review", "research"}

func TestTC001FailedPredecessorRejectsWrongDestination(t *testing.T) {
	for _, target := range tc001WrongDestinations {
		t.Run(target, func(t *testing.T) {
			f := tc002Fixture(t)
			packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
			require.NoError(t, f.check(packet, f.credit(0)))
			f.history.items[0].ToStatus = target
			require.ErrorContains(t, f.check(packet, f.credit(0)), "unavailable")
		})
	}
}

func TestTC001ReviewHistoryEventRejectsWrongDestination(t *testing.T) {
	f := tc002Fixture(t)
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", RunDir: filepath.Join(f.root, ".shark", "runs", "current")}
	_, err := f.credit(0).activeReviewBoundEvent(context.Background(), req, f.history.items[0], f.notes.items)
	require.NoError(t, err)
	f.history.items[0].ToStatus = "qa"
	_, err = f.credit(0).activeReviewBoundEvent(context.Background(), req, f.history.items[0], f.notes.items)
	require.ErrorContains(t, err, "destination")
}
