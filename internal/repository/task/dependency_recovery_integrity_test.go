package task

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestDependencyRecoveryKeepsHoldsWithMissingPrerequisites(t *testing.T) {
	for _, source := range []string{"relationship", "legacy"} {
		t.Run(source, func(t *testing.T) {
			ctx := context.Background()
			fixture := newSplitFixture(t, nil)
			root := fixture.task(t, "T-E91-F01-001", "root", "active", 5, nil)
			held := dependencySelectionTask(t, fixture, "002", "dependency_hold", root)
			eligible := dependencySelectionTask(t, fixture, "003", "dependency_hold", root)
			setSelectionReason(t, fixture, held, stringPointer("Auto-blocked: waiting"))
			setSelectionReason(t, fixture, eligible, stringPointer("Auto-blocked: waiting"))
			if source == "relationship" {
				linkDependency(t, fixture, held.ID, 999999)
			} else {
				_, err := fixture.db.Exec(`UPDATE tasks SET depends_on=? WHERE id=?`, `["T-E91-F01-001","T-E91-F01-999"]`, held.ID)
				require.NoError(t, err)
			}
			before := selectionSnapshots(t, fixture, held)
			result, err := fixture.repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped", TerminalStatuses: []string{"shipped"}, BlockedStatuses: []string{"dependency_hold"}, BlockedPhaseConfigured: true, UnblockedStatus: "queued"})
			require.NoError(t, err)
			require.Equal(t, []string{eligible.Key}, result)
			require.Equal(t, before, selectionSnapshots(t, fixture, held))
			requireNoSelectionHistory(t, fixture, held)
			requireSelectedReleases(t, fixture, result, []*models.Task{eligible}, "queued")
		})
	}
}
