package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func healthQueryReportsUnmigrated(t *testing.T, sqlDB *sql.DB) bool {
	t.Helper()
	rows, err := sqlDB.Query(schemaHealthQuery)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		require.NoError(t, rows.Scan(&k, &v))
		if k == "unmigrated_task_history" {
			return true
		}
	}
	require.NoError(t, rows.Err())
	return false
}

func TestTC007_SchemaHealthDetectorMatchesCTE(t *testing.T) {
	cases := append(tc007TransitionCases(), tc007BVAWindowCases()...)
	cases = append(cases, tc007EdgeCases()...)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sqlDB, taskID := openReconcileTestDB(t)
			if tc.taskStatus != "" {
				_, err := sqlDB.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, tc.taskStatus, taskID)
				require.NoError(t, err)
			}
			seedEH(t, sqlDB, taskID, tc.eh)
			seedTH(t, sqlDB, taskID, tc.th)

			wantDrift := tc.wantUnmatched > 0
			assert.Equal(t, wantDrift, healthQueryReportsUnmigrated(t, sqlDB), "schemaHealthQuery detector disagrees with CTE")
			needs, err := needsSchemaRepair(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, wantDrift, needs, "needsSchemaRepair disagrees with CTE")
		})
	}
}

func TestSchemaHealthAndReconciliation_AllDriftModes(t *testing.T) {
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
			applied, err := ApplySchemaIfNeeded(sqlDB)
			require.NoError(t, err)
			assert.True(t, applied)
			appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
			require.NoError(t, err)
			assert.False(t, appliedAgain)
		})
	}
	t.Run("history_and_partial_drift", testHistoryAndPartialDriftModes)
}

func testHistoryAndPartialDriftModes(t *testing.T) {
	t.Run("history_drift_ApplySchemaIfNeeded", func(t *testing.T) {
		sqlDB, taskID := openReconcileTestDB(t)
		seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 04:00:00"}})
		applied, err := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
		assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
		assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
	})
	t.Run("history_drift_ApplySchemaAndMigrations", func(t *testing.T) {
		sqlDB, taskID := openReconcileTestDB(t)
		seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 04:01:00"}})
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
		assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
	})
	for _, missingTable := range []string{"task_history", "entity_history", "tasks"} {
		t.Run("partial_missing_"+missingTable, func(t *testing.T) {
			sqlDB, _ := openReconcileTestDB(t)
			_, err := sqlDB.Exec(`DROP TABLE ` + missingTable)
			require.NoError(t, err)
			applied, err := ApplySchemaIfNeeded(sqlDB)
			require.NoError(t, err)
			assert.True(t, applied)
			exists, err := tableExists(sqlDB, missingTable)
			require.NoError(t, err)
			assert.True(t, exists)
		})
	}
	t.Run("uninitialized_empty_db", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		applied, err := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
		var maxVer int
		require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
		assert.Equal(t, 37, maxVer)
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
		if inject && strings.Contains(query, "unmigrated_task_history") {
			return context.DeadlineExceeded
		}
		return nil
	})
	inject = true
	applied, err := ApplySchemaIfNeeded(faultDB)
	assert.False(t, applied)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.DeadlineExceeded))
	assert.Contains(t, err.Error(), "failed to read schema health")

	inject = false
	applied, err = ApplySchemaIfNeeded(faultDB)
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
	assert.Equal(t, 37, maxVer)
}

func testBackfillFailureRollsBackAndRecovers(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 05:00:00"}})
	_, err := sqlDB.Exec(`CREATE TRIGGER abort_bf BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'bf-boom'); END`)
	require.NoError(t, err)

	err = ApplySchemaAndMigrations(sqlDB)
	require.Error(t, err)
	assert.Equal(t, 0, countEntityHistoryTasks(t, sqlDB))

	_, err = sqlDB.Exec(`DROP TRIGGER abort_bf`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
}

func TestIsMissingReconcileTableError_ExactBoundaries(t *testing.T) {
	assert.False(t, isMissingReconcileTableError(nil))
	assert.True(t, isMissingReconcileTableError(errors.New("SQL logic error: no such table: task_history")))
	assert.True(t, isMissingReconcileTableError(errors.New("no such table: main.entity_history")))
	assert.True(t, isMissingReconcileTableError(errors.New("no such table: tasks (1)")))
	assert.False(t, isMissingReconcileTableError(errors.New("no such table: tasks_old")))
	assert.False(t, isMissingReconcileTableError(errors.New("no such table: task_history_backup")))
	assert.False(t, isMissingReconcileTableError(errors.New("no such table: main.entity_history_archive")))
	assert.False(t, isMissingReconcileTableError(errors.New("no such table: widgets")))
}
