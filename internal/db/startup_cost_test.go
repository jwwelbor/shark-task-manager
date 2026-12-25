package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// B130: every command opens the database, and Turso bills for each row read.
// Opening a current database must never compare the history tables, even when
// task_history holds rows that a pre-v37 build wrote after the upgrade.
func TestB130_StartupNeverComparesHistory(t *testing.T) {
	for _, version := range []int{CurrentSchemaVersion, CurrentSchemaVersion + 1} {
		for _, repairDrift := range []bool{true, false} {
			t.Run(fmt.Sprintf("version_%d_repair_%t", version, repairDrift), func(t *testing.T) {
				want := 1
				if repairDrift && version == CurrentSchemaVersion {
					want = 2 // plus the structural check
				}
				queries := recordStartupQueries(t, version, repairDrift)
				assert.Len(t, queries, want)
				for _, q := range queries {
					assert.NotContains(t, q, "th_base", "startup ran the history comparison")
					assert.NotContains(t, strings.ToUpper(q), "FROM TASK_HISTORY")
					assert.NotContains(t, strings.ToUpper(q), "FROM ENTITY_HISTORY")
				}
			})
		}
	}
}

func recordStartupQueries(t *testing.T, version int, repairDrift bool) []string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "startup.db")
	seedDB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(seedDB, version))
	_, err = seedDB.Exec(`PRAGMA foreign_keys = OFF; INSERT INTO task_history (task_id, old_status, new_status) VALUES (1, 'todo', 'development')`)
	require.NoError(t, err)
	require.NoError(t, seedDB.Close())

	var queries []string
	db, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
		queries = append(queries, q)
		return nil
	})
	applied, err := applySchema(db, repairDrift)
	require.NoError(t, err)
	assert.False(t, applied)
	return queries
}

// Local databases repair themselves when opened. Only the choice of schema
// function in each opener provides that, so check it through the openers.
func TestB130_LocalOpenersRepairDrift(t *testing.T) {
	for name, open := range map[string]func(string) (*sql.DB, error){"InitDB": InitDB, "InitImmediateDB": InitImmediateDB} {
		t.Run(name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "drift.db")
			db, err := open(dbPath)
			require.NoError(t, err)
			_, err = db.Exec(`DROP VIEW task_display_data`)
			require.NoError(t, err)
			require.NoError(t, db.Close())

			db, err = open(dbPath)
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			var views int
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='view' AND name='task_display_data'`).Scan(&views))
			assert.Equal(t, 1, views)
		})
	}
}

// A pre-v37 build can append its own version after the upgrade. Reading only the
// newest row would then report v36 and run the v37 migration again.
func TestB130_VersionLookupIgnoresLaterLowerVersion(t *testing.T) {
	db := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(db))
	require.NoError(t, setSchemaVersion(db, CurrentSchemaVersion-1))
	version, found, err := lookupSchemaVersion(db)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, CurrentSchemaVersion, version)

	_, err = db.Exec(`DELETE FROM schema_version WHERE version = ?`, CurrentSchemaVersion)
	require.NoError(t, err)
	version, found, err = lookupSchemaVersion(db)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, CurrentSchemaVersion-1, version)
}
