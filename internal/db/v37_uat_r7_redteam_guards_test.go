package db

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	r7HistoricEpicDDL = `CREATE TABLE epics (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		description TEXT,
		status TEXT NOT NULL,
		priority TEXT NOT NULL CHECK (priority IN ('high', 'medium', 'low')),
		business_value TEXT CHECK (business_value IN ('high', 'medium', 'low')),
		file_path TEXT,
		slug TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		context_data TEXT,
		size INTEGER NULL
	)`
	r7HistoricFeatureDDL = `CREATE TABLE features (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		epic_id INTEGER NOT NULL,
		key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		description TEXT,
		status TEXT NOT NULL,
		progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
		execution_order INTEGER NULL,
		file_path TEXT,
		slug TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		status_override BOOLEAN DEFAULT 0,
		context_data TEXT,
		size INTEGER NULL,
		FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
	)`
	r7HistoricTaskDDL = `CREATE TABLE tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		feature_id INTEGER NOT NULL,
		key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		description TEXT,
		status TEXT NOT NULL,
		agent_type TEXT,
		priority INTEGER NOT NULL DEFAULT 5 CHECK (priority >= 1 AND priority <= 10),
		depends_on TEXT,
		assigned_agent TEXT,
		file_path TEXT,
		blocked_reason TEXT,
		execution_order INTEGER NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP,
		completed_at TIMESTAMP,
		blocked_at TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		completed_by TEXT,
		completion_notes TEXT,
		files_changed TEXT,
		tests_passed BOOLEAN DEFAULT 0,
		verification_status TEXT CHECK(verification_status IN ('pending', 'verified', 'needs_rework')) DEFAULT 'pending',
		time_spent_minutes INTEGER,
		context_data TEXT,
		slug TEXT,
		size INTEGER NULL,
		FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
	)`
	r7HistoricTaskHistoryDDL = `CREATE TABLE task_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id INTEGER NOT NULL,
		old_status TEXT,
		new_status TEXT NOT NULL,
		agent TEXT,
		notes TEXT,
		forced BOOLEAN DEFAULT FALSE,
		timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		rejection_reason TEXT,
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	)`
	r7PreE07BugsDDL = `CREATE TABLE bugs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		description TEXT,
		status TEXT NOT NULL DEFAULT 'reported',
		severity TEXT NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'low')) DEFAULT 'medium',
		priority INTEGER CHECK (priority >= 1 AND priority <= 10) DEFAULT 5,
		reported_by TEXT,
		assigned_to TEXT,
		epic_id INTEGER REFERENCES epics(id),
		feature_id INTEGER REFERENCES features(id),
		related_task_id INTEGER REFERENCES tasks(id),
		steps_to_reproduce TEXT,
		expected_behavior TEXT,
		actual_behavior TEXT,
		environment TEXT,
		slug TEXT,
		file_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		linked_entity_type TEXT,
		linked_entity_key TEXT,
		context_data TEXT,
		size INTEGER NULL
	)`
)

func readR7HistoryRows(t *testing.T, d *sql.DB) []string {
	t.Helper()
	rows, err := d.Query(`SELECT json_array(id,task_id,old_status,new_status,agent,notes,forced,rejection_reason,CAST(timestamp AS TEXT)) FROM task_history ORDER BY id`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		out = append(out, s)
	}
	require.NoError(t, rows.Err())
	return out
}

func runR7HistoricalSchemaParityMatrix(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	fresh := open(t)
	require.NoError(t, ApplySchemaAndMigrations(fresh))
	fm := readSQLiteMasterEntries(t, fresh)

	for _, fast := range []bool{false, true} {
		t.Run(fmt.Sprintf("historical_fast_%t", fast), func(t *testing.T) {
			d := open(t)
			for _, ddl := range []string{r7HistoricEpicDDL, r7HistoricFeatureDDL, r7HistoricTaskDDL, r7HistoricTaskHistoryDDL, r7PreE07BugsDDL} {
				_, err := d.Exec(ddl)
				require.NoError(t, err)
			}
			_, err := d.Exec(`CREATE INDEX idx_bugs_epic_id ON bugs(epic_id)`)
			require.NoError(t, err)
			seedPopulatedV36Fixture(t, d)
			_, err = d.Exec(`UPDATE bugs SET priority = 5, epic_id = 1, linked_entity_type = NULL, linked_entity_key = NULL WHERE id = 1`)
			require.NoError(t, err)
			beforeTH := readR7HistoryRows(t, d)

			if fast {
				applied, runErr := ApplySchemaIfNeeded(d)
				require.NoError(t, runErr)
				assert.True(t, applied)
			} else {
				require.NoError(t, ApplySchemaAndMigrations(d))
			}

			assert.Equal(t, beforeTH, readR7HistoryRows(t, d))
			var wantEpicKey string
			require.NoError(t, d.QueryRow(`SELECT key FROM epics WHERE id = 1`).Scan(&wantEpicKey))
			var linkedType, linkedKey string
			require.NoError(t, d.QueryRow(`SELECT linked_entity_type, linked_entity_key FROM bugs WHERE id = 1`).Scan(&linkedType, &linkedKey))
			assert.Equal(t, "epic", linkedType)
			assert.Equal(t, wantEpicKey, linkedKey)
			assertIntegrityAndFKClean(t, d)

			warmApplied, err := ApplySchemaIfNeeded(d)
			require.NoError(t, err)
			assert.False(t, warmApplied)
			assertMasterMapsIdentical(t, fm, readSQLiteMasterEntries(t, d))
		})
	}
}

func TestUATGuard_R7_HistoricalSchemaParity(t *testing.T) {
	runR7HistoricalSchemaParityMatrix(t, openRawTempSQLite)
}

func TestUATGuard_R7_WarmDriftRepairAndUnknownColGuard(t *testing.T) {
	t.Run("v37_warm_health_repairs_drifted_table_ddl", checkR7WarmDriftRepair)
	t.Run("unknown_custom_column_fails_closed", checkR7UnknownCustomColumn)
	t.Run("non_default_retired_bug_priority_fails_closed", checkR7NonDefaultBugPriority)
	t.Run("dangling_retired_bug_fk_fails_closed", checkR7DanglingBugFKFailsClosed)
	t.Run("drifted_fts_tokenizer_converges_to_canonical", checkR7DriftedFTSTokenizer)
	t.Run("future_v38_schema_skips_strict_shape_repair", checkR7FutureV38SkipsStrictRepair)
}

func checkR7WarmDriftRepair(t *testing.T) {
	fresh := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(fresh))
	fm := readSQLiteMasterEntries(t, fresh)

	d := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	require.NoError(t, withDisabledFKTx(d, true, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DROP TABLE task_history`,
			r7HistoricTaskHistoryDDL,
			`DROP TABLE epics`,
			r7HistoricEpicDDL,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}))
	applied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.True(t, applied)
	assertIntegrityAndFKClean(t, d)
	assertMasterMapsIdentical(t, fm, readSQLiteMasterEntries(t, d))

	warmApplied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, warmApplied)
}

func checkR7UnknownCustomColumn(t *testing.T) {
	d := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, d)
	_, err := d.Exec(`ALTER TABLE epics ADD COLUMN unexpected_user_col TEXT`)
	require.NoError(t, err)
	err = ApplySchemaAndMigrations(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unexpected_user_col")
	exists, colErr := columnExists(d, "epics", "unexpected_user_col")
	require.NoError(t, colErr)
	assert.True(t, exists, "source table must remain intact on unexpected column failure")
}

func checkR7NonDefaultBugPriority(t *testing.T) {
	d := openRawTempSQLite(t)
	_, err := d.Exec(r7PreE07BugsDDL)
	require.NoError(t, err)
	seedPopulatedV36Fixture(t, d)
	_, err = d.Exec(`UPDATE bugs SET priority = 2 WHERE id = 1`)
	require.NoError(t, err)
	err = ApplySchemaAndMigrations(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bugs.priority")
}

func checkR7DanglingBugFKFailsClosed(t *testing.T) {
	d := openRawTempSQLite(t)
	_, err := d.Exec(r7PreE07BugsDDL)
	require.NoError(t, err)
	seedPopulatedV36Fixture(t, d)
	_, err = d.Exec(`PRAGMA foreign_keys = OFF; UPDATE bugs SET epic_id = 999999 WHERE id = 1; PRAGMA foreign_keys = ON;`)
	require.NoError(t, err)
	err = ApplySchemaAndMigrations(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bugs.epic_id")
	hasCol, colErr := columnExists(d, "bugs", "epic_id")
	require.NoError(t, colErr)
	assert.True(t, hasCol, "bugs.epic_id must remain intact after rollback")
}

func checkR7DriftedFTSTokenizer(t *testing.T) {
	fresh := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(fresh))
	fm := readSQLiteMasterEntries(t, fresh)

	d := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, d)
	_, err := d.Exec(`DROP TABLE entity_search_fts`)
	require.NoError(t, err)
	_, err = d.Exec(`CREATE VIRTUAL TABLE entity_search_fts USING fts5(entity_type UNINDEXED, entity_id UNINDEXED, key, title, body, note_text, metadata_text, status UNINDEXED, severity UNINDEXED, tokenize='unicode61')`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(d))
	assertMasterMapsIdentical(t, fm, readSQLiteMasterEntries(t, d))
}

func assertR7FutureV38EvolutionPreserved(t *testing.T, d *sql.DB) {
	t.Helper()
	hasCol, err := columnExists(d, "epics", "future_v38_col")
	require.NoError(t, err)
	assert.True(t, hasCol)
	var idxCount, viewCount int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_epics_v38'`).Scan(&idxCount))
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='view' AND name='epic_display_data'`).Scan(&viewCount))
	assert.Equal(t, 1, idxCount)
	assert.Equal(t, 0, viewCount)
}

func checkR7FutureV38SkipsStrictRepair(t *testing.T) {
	d := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	for _, q := range []string{
		`ALTER TABLE epics ADD COLUMN future_v38_col TEXT`,
		`CREATE INDEX idx_epics_v38 ON epics(key, status)`,
		`DROP VIEW epic_display_data`,
		`INSERT INTO epics (key, title, status, priority) VALUES ('E38', 'Future Epic', 'active', 'medium')`,
		`INSERT INTO features (epic_id, key, title, status) VALUES (1, 'E38-F01', 'Future Feat', 'active')`,
		`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, 'T-E38-F01-001', 'Future Task', 'todo')`,
	} {
		_, err := d.Exec(q)
		require.NoError(t, err)
	}
	require.NoError(t, setSchemaVersion(d, CurrentSchemaVersion+1))

	applied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, applied)
	require.NoError(t, ApplySchemaAndMigrations(d))
	assertR7FutureV38EvolutionPreserved(t, d)

	_, err = d.Exec(`INSERT INTO task_history (task_id, old_status, new_status, agent, notes) VALUES (1, NULL, 'todo', 'n-1', 'legacy write')`)
	require.NoError(t, err)
	applied, err = ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.True(t, applied)
	var ehCount int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=1 AND notes='legacy write'`).Scan(&ehCount))
	assert.Equal(t, 1, ehCount)
	assertR7FutureV38EvolutionPreserved(t, d)

	applied, err = ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, applied)

	_, err = d.Exec(`DROP TABLE task_history`)
	require.NoError(t, err)
	applied, err = ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, applied)
	require.NoError(t, ApplySchemaAndMigrations(d))
	hasTH, err := tableExists(d, "task_history")
	require.NoError(t, err)
	assert.False(t, hasTH)
}
