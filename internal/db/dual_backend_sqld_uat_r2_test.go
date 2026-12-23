//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R2_F1_CombinedMultiplicityAndTailIdempotence(t *testing.T) {
	sqlDB, taskID := openFreshV37SQLD(t)
	checkR2F1ReconciliationIdempotence(t, sqlDB, taskID)
}

func TestSQLD_UATGuard_R2_F2_TransitiveViewChainsAcrossRebuilds(t *testing.T) {
	checkR2F2TransitiveViews(t, startEphemeralSQLD(t))
}

func TestSQLD_UATGuard_R2_F3_AtomicStartupRepairAndUpgradePrecreation(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "v37_repair_Always"
		if fast {
			name = "v37_repair_IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB, taskID := openFreshV37SQLD(t)
			checkR2F3CombinedRepairRollback(t, sqlDB, taskID, fast)
		})
	}
	t.Run("v36_upgrade_precreation_rollback", func(t *testing.T) {
		checkR2F3UpgradePrecreationRollback(t, startEphemeralSQLD(t))
	})
}

func TestSQLD_UATGuard_R2_F4_AutoincrementSequenceHighWaterMarkPreserved(t *testing.T) {
	checkR2F4SequencePreservation(t, startEphemeralSQLD(t))
	t.Run("deleted_all_change_cards_empty_table", func(t *testing.T) {
		checkR2F4EmptyTableSequence(t, startEphemeralSQLD(t))
	})
}

func TestSQLD_UATGuard_R2_F5_PreexistingDestinationTaskNotesReconcilesOnUpgrade(t *testing.T) {
	checkR2F5PreexistingNotesReconcile(t, startEphemeralSQLD(t))
}

func TestSQLD_UATGuard_R4_MixedCaseViewTriggerAndBackupMultiplicity(t *testing.T) {
	t.Run("mixed_case_view_trigger", func(t *testing.T) {
		checkR4MixedCaseViewTrigger(t, startEphemeralSQLD(t))
	})
	t.Run("task_notes_backup_multiplicity", func(t *testing.T) {
		checkR4TaskNotesBackupAndDupMultiplicity(t, startEphemeralSQLD(t))
	})
}
