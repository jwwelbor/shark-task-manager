package gatepersist

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

type b115FailedRework struct{ cause error }

func (b b115FailedRework) SupportsReviewReworkTarget(models.EntityType) bool { return true }

func (b b115FailedRework) TransitionReviewRework(context.Context, models.EntityType, string, string, string, string, string, services.ParentLeaseAuthority) (string, bool, error) {
	return "", false, b.cause
}

func TestB115KickbackPreservesTypedHoldSelectionError(t *testing.T) {
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	child := "T-E34-F05-100"
	world.setStatus(models.EntityTypeTask, child, "todo")
	coordinator := newTestCoordinator(world, defaultValidator())
	diagnostic := "task workflow blocked phase is ambiguous; set primary: true"
	cause := &models.DependencyHoldSelectionError{Cause: errors.New(diagnostic)}
	coordinator.RoutedRework = b115FailedRework{cause: cause}
	request := baseRequest(t, newTestRunDir(t))
	_, err := coordinator.Persist(context.Background(), request)
	var hold *models.DependencyHoldSelectionError
	require.ErrorAs(t, err, &hold)
	require.Contains(t, err.Error(), "apply kickback")
	require.Contains(t, err.Error(), diagnostic)
	require.Equal(t, "todo", world.statuses[historyKey(models.EntityTypeTask, child)])
	require.Equal(t, "in_review", world.statuses[historyKey(models.EntityTypeTask, mainEntityKey)])
	require.Empty(t, world.transitionCalls)
}
