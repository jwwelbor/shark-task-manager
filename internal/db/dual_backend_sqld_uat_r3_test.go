//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R3_F1_MissingRejectionColumn(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "Always"
		if fast {
			name = "IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB, taskID := openFreshV37SQLD(t)
			checkR3F1MissingRejectionColumn(t, sqlDB, fast, taskID)
		})
	}
}

func TestSQLD_UATGuard_R3_F2_DistinctLegacyNotes(t *testing.T) {
	checkR3F2DistinctLegacyNotes(t, startEphemeralSQLD(t))
}

func TestSQLD_UATGuard_R3_F3_DeletedBackupNote(t *testing.T) {
	checkR3F3DeletedBackupNote(t, startEphemeralSQLD(t))
}

func TestSQLD_UATGuard_R3_F4_LegacyRelationships(t *testing.T) {
	for _, current := range []bool{false, true} {
		name := "v36_upgrade"
		if current {
			name = "v37_repair"
		}
		t.Run(name, func(t *testing.T) {
			checkR3F4LegacyRelationships(t, startEphemeralSQLD(t), current)
		})
	}
}

func TestSQLD_UATGuard_R3_F5_HistoryExactTail(t *testing.T) {
	sqlDB, taskID := openFreshV37SQLD(t)
	checkR3F5HistoryExactTail(t, sqlDB, taskID)
}
