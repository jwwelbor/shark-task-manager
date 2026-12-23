//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R5_F1_F2_HistoricalPredecessors(t *testing.T) {
	for _, fast := range []bool{true, false} {
		mode := "full"
		if fast {
			mode = "fast"
		}
		t.Run("historical_64a1d240_"+mode, func(t *testing.T) {
			d := startEphemeralSQLD(t)
			runR5HistoricalUpgradeCase(t, d, r5Historical64a1d240Stmts, fast)
		})
	}
}

func TestSQLD_UATGuard_R5_F3_FeatureNumericAliasMigrationAndCascade(t *testing.T) {
	d := startEphemeralSQLD(t)
	checkR5FeatureNumericAliasMigrationAndCascade(t, d)
}

func TestSQLD_UATGuard_R6_StaleOldParentAndSessionFKs(t *testing.T) {
	for _, fast := range []bool{true, false} {
		mode := "full"
		if fast {
			mode = "fast"
		}
		t.Run("v36_stale_parent_and_session_fks_"+mode, func(t *testing.T) {
			d := startEphemeralSQLD(t)
			checkR6StaleV36ParentAndSessionFKs(t, d, fast)
		})
	}
}
