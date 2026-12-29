//go:build sqld

package db

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLD_UATGuard_F1_FTSRepairRebuildsSearchIndex(t *testing.T) {
	for _, ver := range []int{36, CurrentSchemaVersion} {
		for _, fast := range []bool{true, false} {
			if fast && ver == CurrentSchemaVersion {
				continue // ApplySchemaIfNeeded does not repair a current database
			}
			name := "current"
			if ver == 36 {
				name = "v36"
			}
			if fast {
				name += "_IfNeeded"
			} else {
				name += "_Always"
			}
			t.Run(name, func(t *testing.T) {
				sqlDB := startEphemeralSQLD(t)
				checkFTSRepairRoundTrip(t, sqlDB, fast, ver)
			})
		}
	}
}

func TestSQLD_UATGuard_F3_AtomicRollbackOnFailure(t *testing.T) {
	sqlDB := startEphemeralSQLD(t)
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`CREATE TRIGGER abort_v37_sqld BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'injected sqld failure'); END`)
	require.NoError(t, err)

	err = ApplySchemaAndMigrations(sqlDB)
	require.Error(t, err)
	assertRollbackStatePreserved(t, sqlDB)

	_, err = sqlDB.Exec(`DROP TRIGGER abort_v37_sqld`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var maxVer int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	require.Equal(t, CurrentSchemaVersion, maxVer)
	assertIntegrityAndFKClean(t, sqlDB)
}

func TestSQLD_UATGuard_F4_ExactIntegerMillisecondWindow(t *testing.T) {
	sqlDB := startEphemeralSQLD(t)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	taskID := seedSQLDTask(t, sqlDB)
	checkExactMillisecondWindow(t, sqlDB, taskID)
}

func TestSQLD_UATGuard_F5_LegacyV16AndV0Parity(t *testing.T) {
	freshDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "fresh.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = freshDB.Close() })
	freshMaster := readSQLiteMasterEntries(t, freshDB)

	for _, startVer := range []int{0, 16} {
		name := "v0"
		if startVer == 16 {
			name = "v16"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB := startEphemeralSQLD(t)
			require.NoError(t, createLegacyPreQuestionBaseSchema(sqlDB))
			if startVer > 0 {
				require.NoError(t, runVersionedMigrationsUpTo(sqlDB, 0, startVer))
			}
			require.NoError(t, setSchemaVersion(sqlDB, startVer))
			if startVer == 16 {
				exists, tErr := tableExists(sqlDB, "sprints")
				require.NoError(t, tErr)
				require.False(t, exists, "pre-v18 sqld DB must not have sprints table")
			}
			assertPredecessorParity(t, sqlDB, freshDB, freshMaster)
			assertSprintUpdatedAtTriggerFires(t, sqlDB)
		})
	}
}
