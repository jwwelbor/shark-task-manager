// The live fail-closed boundary for automatic exits from a parking step (B100).

package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// isParking reports whether status is a parking step of the entity's workflow.
// The workflow's step flag is the only source: no status name is assumed.
func (c *RunController) isParking(entityType, status string) bool {
	return status != "" && c.workflowSvc.ForLevel(entityType).IsParkingStatus(status)
}

// anyParking reports whether the dispatched status or any snapshot of the
// entity names a parking step.
func (c *RunController) anyParking(entityType, status string, snapshots ...*services.NextStatusInfo) bool {
	if c.isParking(entityType, status) {
		return true
	}
	for _, info := range snapshots {
		if info != nil && c.isParking(entityType, info.CurrentStatus) {
			return true
		}
	}
	return false
}

// parkingExitMessage explains why an automatic exit is refused. A parking
// step's return target is the step the entity was parked from, which only its
// history names; the sorted exit list never does.
func parkingExitMessage(status string) string {
	return fmt.Sprintf(
		"automatic exit from parking status %q is not supported: the return step is the one the entity was parked from, not the first permitted exit; resume it explicitly with `shark status set <key> <status> --reason \"<why>\"` (see `shark status history <key>`)",
		status)
}

// ParkingAutoExitMessage is the actionable refusal other automatic callers
// (keyed `shark next`) report for an automatic exit from a parking step.
func ParkingAutoExitMessage(status string) string { return parkingExitMessage(status) }

// failParkingAutoExit ends the run at a live automatic parking exit without a
// transition or further dispatch.
func (c *RunController) failParkingAutoExit(ctx context.Context, stage stageRun, phase string) stageOutcome {
	return stage.fail(ctx, phase, parkingExitMessage(stage.status))
}

// pauseParkingDryRun ends a dry run as unresolved at a parking auto-selection.
// It simulates no exit, because the origin comes from history that a dry run
// must not guess.
func pauseParkingDryRun(result *RunResult, status string, startTime time.Time) stageOutcome {
	result.Error = "dry run stopped: " + parkingExitMessage(status)
	return finishRun(result, status, "paused", startTime)
}
