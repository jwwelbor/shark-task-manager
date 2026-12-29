package db

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaHealth_AllDriftModes(t *testing.T) {
	structuralCases := []struct {
		name  string
		drift string
	}{
		{"dropped_task_display_data", `DROP VIEW IF EXISTS task_display_data`},
		{"dropped_entity_search_fts", `DROP TABLE IF EXISTS entity_search_fts`},
		{"dropped_advance_guard_consumptions", `DROP TABLE IF EXISTS advance_guard_consumptions`},
		{"stray_task_relationships", `CREATE TABLE task_relationships (id INTEGER PRIMARY KEY)`},
	}
	for _, tc := range structuralCases {
		t.Run("structural_"+tc.name, func(t *testing.T) {
			sqlDB, _ := openReconcileTestDB(t)
			_, err := sqlDB.Exec(tc.drift)
			require.NoError(t, err)
			applied, err := applySchema(sqlDB, true)
			require.NoError(t, err)
			assert.True(t, applied)
			appliedAgain, err := applySchema(sqlDB, true)
			require.NoError(t, err)
			assert.False(t, appliedAgain)
		})
	}
	t.Run("partial_drift", testPartialDriftModes)
}

func testPartialDriftModes(t *testing.T) {
	for _, missingTable := range []string{"task_history", "entity_history", "tasks"} {
		t.Run("partial_missing_"+missingTable, func(t *testing.T) {
			sqlDB, _ := openReconcileTestDB(t)
			_, err := sqlDB.Exec(`DROP TABLE ` + missingTable)
			require.NoError(t, err)
			applied, err := applySchema(sqlDB, true)
			require.NoError(t, err)
			assert.True(t, applied)
			exists, err := tableExists(sqlDB, missingTable)
			require.NoError(t, err)
			assert.True(t, exists)
		})
	}
	t.Run("uninitialized_empty_db", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		applied, err := applySchema(sqlDB, true)
		require.NoError(t, err)
		assert.True(t, applied)
		var maxVer int
		require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
		assert.Equal(t, CurrentSchemaVersion, maxVer)
	})
}

func TestMigration_ErrorPropagationRollbackAndRecovery(t *testing.T) {
	t.Run("transient_health_error_propagates", testTransientHealthErrorPropagates)
	t.Run("v37_failure_rolls_back_and_recovers", testV37FailureRollsBackAndRecovers)
	t.Run("backfill_failure_rolls_back_and_recovers", testBackfillFailureRollsBackAndRecovers)
}

func testTransientHealthErrorPropagates(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "transient.db")
	seedDB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	require.NoError(t, seedDB.Close())

	var inject bool
	faultDB, _ := openInterceptedSQLite(t, dbPath, func(query string) error {
		if inject && strings.Contains(query, "history_table_exists") {
			return context.DeadlineExceeded
		}
		return nil
	})
	inject = true
	applied, err := applySchema(faultDB, true)
	assert.False(t, applied)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.DeadlineExceeded))
	assert.Contains(t, err.Error(), "failed to read schema health")

	inject = false
	applied, err = applySchema(faultDB, true)
	require.NoError(t, err)
	assert.False(t, applied)
}

func testV37FailureRollsBackAndRecovers(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`CREATE TRIGGER abort_v37 BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	require.NoError(t, err)

	err = ApplySchemaAndMigrations(sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migration v37")
	assertRollbackStatePreserved(t, sqlDB)

	_, err = sqlDB.Exec(`DROP TRIGGER abort_v37`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var maxVer int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	assert.Equal(t, CurrentSchemaVersion, maxVer)
}

func testBackfillFailureRollsBackAndRecovers(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 05:00:00"}})
	_, err := sqlDB.Exec(`CREATE TRIGGER abort_bf BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'bf-boom'); END`)
	require.NoError(t, err)

	_, err = BackfillTaskHistoryToEntityHistory(sqlDB)
	require.Error(t, err)
	assert.Equal(t, 0, countEntityHistoryTasks(t, sqlDB))

	_, err = sqlDB.Exec(`DROP TRIGGER abort_bf`)
	require.NoError(t, err)
	_, err = BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
}
