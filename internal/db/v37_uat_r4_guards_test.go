package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUATGuard_R4_NullAndUnparseableTimestamps(t *testing.T) {
	t.Run("unparseable_eh_does_not_poison_valid_partition", func(t *testing.T) {
		sqlDB, taskID := openReconcileTestDB(t)
		seedEH(t, sqlDB, taskID, []ehSeed{
			{fromStatus: ns("todo"), toStatus: "development", changedAt: ""},
			{fromStatus: ns("todo"), toStatus: "development", changedAt: "2026-12-22 00:00:01.100+00:00"},
			{fromStatus: ns("todo"), toStatus: "development", changedAt: "2026-12-22 00:00:05.100+00:00"},
		})
		seedTH(t, sqlDB, taskID, []thSeed{
			{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
			{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 00:00:05"},
		})
		assertBackfillIdempotent(t, sqlDB, 0, 3)
	})
	t.Run("nullable_legacy_timestamp_reconciles_once_without_loop", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		_, err := sqlDB.Exec(`CREATE TABLE epics (id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT, title TEXT, status TEXT, priority TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE features (id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER, key TEXT, title TEXT, status TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE tasks (id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER, key TEXT, title TEXT, status TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE entity_history (id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT, entity_id INTEGER, from_status TEXT, to_status TEXT, changed_by TEXT, notes TEXT, forced INTEGER NOT NULL DEFAULT 0, rejection_reason TEXT, changed_at DATETIME)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE task_history (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER, old_status TEXT, new_status TEXT, agent TEXT, notes TEXT, forced BOOLEAN, rejection_reason TEXT, timestamp TIMESTAMP)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO tasks (id, feature_id, key, title, status) VALUES (1, 1, 'T1', 'Task', 'development')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', 1, 'todo', 'development', '2026-12-22 00:00:01.100+00:00')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (1, 'todo', 'development', NULL)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (1, 'todo', 'development', '2026-12-22 00:00:01')`)
		require.NoError(t, err)

		assert.Equal(t, int64(1), countUnmatchedTH(t, sqlDB))
		n1, err := BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Equal(t, int64(1), n1)
		assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
		n2, err := BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Equal(t, int64(0), n2)
		assert.Equal(t, 2, countEntityHistoryTasks(t, sqlDB))
	})
}

func checkR4MixedCaseViewTrigger(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`CREATE VIEW MyCaseView AS SELECT id, key FROM change_cards`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`CREATE TRIGGER trg_mycaseview INSTEAD OF INSERT ON mycaseview BEGIN INSERT INTO change_cards (key, title) VALUES (NEW.key, NEW.key); END`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var cnt int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND lower(name)='trg_mycaseview'`).Scan(&cnt))
	assert.Equal(t, 1, cnt, "mixed-case view INSTEAD OF trigger must survive rebuild")

	_, err = sqlDB.Exec(`INSERT INTO MyCaseView (key) VALUES ('CC-VIA-VIEW')`)
	require.NoError(t, err)
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM change_cards WHERE key='CC-VIA-VIEW'`).Scan(&cnt))
	assert.Equal(t, 1, cnt, "restored INSTEAD OF trigger must fire on INSERT")
}

func TestUATGuard_R4_MixedCaseViewTriggerAndDanglingViews(t *testing.T) {
	t.Run("mixed_case_view_and_trigger_preserved_and_fires", func(t *testing.T) {
		checkR4MixedCaseViewTrigger(t, openRawTempSQLite(t))
	})
	t.Run("drop_custom_folder_path_tolerates_dangling_view", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		_, err := sqlDB.Exec(`CREATE TABLE epics (id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT, custom_folder_path TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE features (id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT, custom_folder_path TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE VIEW dangling_old_view AS SELECT * FROM missing_legacy_table`)
		require.NoError(t, err)
		require.NoError(t, migrateDropCustomFolderPath(sqlDB))
		hasCol, err := columnExists(sqlDB, "epics", "custom_folder_path")
		require.NoError(t, err)
		assert.False(t, hasCol)
	})
}

func TestUATGuard_R4_Pre12UpgradeFailurePreservesMigratedDocuments(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pre12.db")
	sqlDB := openRawTempSQLiteAtPath(t, dbPath)
	require.NoError(t, createLegacyPreQuestionBaseSchema(sqlDB))
	// Simulate a pre-v12 DB that has task_documents and NO entity_documents/entity_history.
	_, err := sqlDB.Exec(`DROP TABLE entity_documents`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DROP TABLE entity_history`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`CREATE TABLE task_documents (task_id INTEGER NOT NULL, document_id INTEGER NOT NULL, link_type TEXT DEFAULT 'general', created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feat', 'active')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO tasks (id, feature_id, key, title, status) VALUES (1, 1, 'T1', 'Task', 'todo')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO documents (id, title, file_path) VALUES (1, 'Doc', 'doc.md')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_documents (task_id, document_id, link_type) VALUES (1, 1, 'spec')`)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(sqlDB, 11))
	_, err = sqlDB.Exec(`INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (1, 'todo', 'dev', '2026-12-22 00:00:01')`)
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	inject := true
	faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
		// Fail specifically on v37's history backfill (after v12 committed entity_documents).
		if inject && strings.Contains(q, "UnmatchedTaskHistoryQuery") || (inject && strings.Contains(q, "th_base AS MATERIALIZED")) {
			return context.DeadlineExceeded
		}
		return nil
	})
	err = ApplySchemaAndMigrations(faultDB)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	var docCount int
	require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM entity_documents WHERE entity_type='task' AND entity_id=1 AND document_id=1`).Scan(&docCount))
	assert.Equal(t, 1, docCount, "committed v12 entity_documents rows must survive downstream v37 failure")

	inject = false
	require.NoError(t, ApplySchemaAndMigrations(faultDB))
	require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM entity_documents WHERE entity_type='task' AND entity_id=1 AND document_id=1`).Scan(&docCount))
	assert.Equal(t, 1, docCount)
}

func TestUATGuard_R4_MidwayPrecreationCleanup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "midway.db")
	sqlDB := openRawTempSQLiteAtPath(t, dbPath)
	require.NoError(t, createLegacyPreQuestionBaseSchema(sqlDB))
	_, err := sqlDB.Exec(`DROP TABLE entity_documents`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DROP TABLE entity_history`)
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
		if strings.Contains(q, "CREATE TABLE IF NOT EXISTS entity_history") {
			return context.DeadlineExceeded
		}
		return nil
	})
	err = ApplySchemaAndMigrations(faultDB)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	var edExists int
	require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='entity_documents'`).Scan(&edExists))
	assert.Equal(t, 0, edExists, "midway ensureUpgradeBaseTables failure must drop tables it created before failing")
}

func TestUATGuard_R4_WithDisabledFKTxPinsConnection(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "fk.db")
	sqlDB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	err = withDisabledFKTx(sqlDB, true, func(tx *sql.Tx) error {
		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)
	var fk int
	require.NoError(t, sqlDB.QueryRow(`PRAGMA foreign_keys`).Scan(&fk))
	assert.Equal(t, 1, fk)
}

func checkR4TaskNotesBackupAndDupMultiplicity(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`DELETE FROM entity_notes`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DROP TABLE task_notes`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DROP TABLE task_notes_backup`)
	require.NoError(t, err)
	// No PRIMARY KEY so duplicate non-NULL id and NULL id can coexist; uppercase column names.
	_, err = sqlDB.Exec(`CREATE TABLE task_notes_backup (ID INTEGER, TASK_ID INTEGER, NOTE_TYPE TEXT, CONTENT TEXT)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content) VALUES (1, 'epic', 1, 'comment', 'epic owner')`)
	require.NoError(t, err)
	// Partial ID collision + identical content multiplicity (2 rows).
	_, err = sqlDB.Exec(`INSERT INTO task_notes_backup VALUES (1, 1, 'comment', 'dup-multiplicity')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes_backup VALUES (2, 1, 'comment', 'dup-multiplicity')`)
	require.NoError(t, err)
	// Duplicate non-NULL id + NULL id sibling with same content (2 rows).
	_, err = sqlDB.Exec(`INSERT INTO task_notes_backup VALUES (10, 1, 'comment', 'dup-id-and-null')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes_backup VALUES (10, 1, 'comment', 'dup-id-and-null')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes_backup VALUES (NULL, 1, 'comment', 'dup-id-and-null')`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var dupMult, dupIDNull, epicOwner, backupExists int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='dup-multiplicity'`).Scan(&dupMult))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='dup-id-and-null'`).Scan(&dupIDNull))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE id=1 AND entity_type='epic' AND content='epic owner'`).Scan(&epicOwner))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='task_notes_backup'`).Scan(&backupExists))
	assert.Equal(t, 2, dupMult)
	assert.Equal(t, 3, dupIDNull)
	assert.Equal(t, 1, epicOwner)
	assert.Equal(t, 0, backupExists)
}

func TestUATGuard_R4_TaskNotesBackupMultiplicityAndUppercaseCols(t *testing.T) {
	checkR4TaskNotesBackupAndDupMultiplicity(t, openRawTempSQLite(t))
}
