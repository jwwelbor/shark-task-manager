package db

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func TestInitDB_ConnectionPoolSettings(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err, "InitDB should succeed")
	defer func() { _ = db.Close() }()

	assert.Equal(t, 25, db.Stats().MaxOpenConnections,
		"MaxOpenConnections should be 25 after InitDB configures the pool")
}

func TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory(t *testing.T) {
	tables := map[models.EntityType]string{
		"task": "tasks", "feature": "features", "epic": "epics", "bug": "bugs",
		"change": "change_cards", "tech_debt": "tech_debts", "question": "questions",
	}
	want := make(map[string]string, len(tables))
	for entityType := range models.ValidEntityTypes {
		if entityType == models.EntityTypeIdea || entityType == models.EntityTypeSprint {
			continue
		}
		table, ok := tables[entityType]
		require.Truef(t, ok, "linkable entity type %q needs a task display table mapping", entityType)
		want[string(entityType)] = table
	}
	got := make(map[string]string, len(taskDisplayRelationshipEntities))
	for _, entity := range taskDisplayRelationshipEntities {
		got[entity.entityType] = entity.table
	}
	assert.Equal(t, want, got, "task display relationship UNION must cover every linkable entity type")
}

func TestConfigureConnectionPool(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err, "sql.Open should succeed")
	defer func() { _ = db.Close() }()

	configureConnectionPool(db)
	assert.Equal(t, 25, db.Stats().MaxOpenConnections,
		"MaxOpenConnections should be 25 after configureConnectionPool")
}

func createLegacyTaskHistoryTable(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`
		CREATE TABLE task_history (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			old_status TEXT,
			new_status TEXT NOT NULL,
			agent TEXT,
			notes TEXT,
			forced BOOLEAN DEFAULT FALSE,
			timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
	`)
	require.NoError(t, err, "setup legacy task_history table")
}

func assertTaskHistoryRejectionReasonAndIndex(t *testing.T, db *sql.DB) {
	t.Helper()
	var columnCount, indexCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_history') WHERE name = 'rejection_reason'`).Scan(&columnCount))
	assert.Equal(t, 1, columnCount, "task_history.rejection_reason should be added by migration")
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_task_history_rejection_reason'`).Scan(&indexCount))
	assert.Equal(t, 1, indexCount, "task_history rejection_reason index should be created after column exists")
}

func TestMigration_RejectionReason(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err, "migration failed")
	defer func() { _ = db.Close() }()

	var columnCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('entity_history') WHERE name = 'rejection_reason'`).Scan(&columnCount))
	assert.Equal(t, 1, columnCount, "rejection_reason column not found in entity_history table")

	var columnType string
	require.NoError(t, db.QueryRow(`SELECT type FROM pragma_table_info('entity_history') WHERE name = 'rejection_reason'`).Scan(&columnType))
	assert.Equal(t, "TEXT", columnType, "rejection_reason column should be TEXT type")

	var noteTypesCheckSQL string
	require.NoError(t, db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='entity_notes'`).Scan(&noteTypesCheckSQL))
	assert.NotContains(t, noteTypesCheckSQL, "note_type IN", "entity_notes note_type CHECK should be dropped (app-layer validation)")
	_, err = db.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES ('task', 999999, 'rejection', 'test')`)
	require.NoError(t, err, "'rejection' note type should insert without a CHECK")
	_, _ = db.Exec(`DELETE FROM entity_notes WHERE entity_id = 999999`)
}

func TestMigration_RejectionReason_Idempotent(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, err := InitDB(dbPath)
	require.NoError(t, err, "first migration failed")

	var initialCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('entity_history') WHERE name = 'rejection_reason'`).Scan(&initialCount))
	assert.Equal(t, 1, initialCount)
	require.NoError(t, db.Close())

	db, err = InitDB(dbPath)
	require.NoError(t, err, "second migration failed - migration should be idempotent")
	defer func() { _ = db.Close() }()

	var finalCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('entity_history') WHERE name = 'rejection_reason'`).Scan(&finalCount))
	assert.Equal(t, 1, finalCount)
}

func TestApplySchemaAndMigrations_LegacyTaskHistoryWithoutRejectionReason(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/legacy-task-history.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createLegacyTaskHistoryTable(t, db)
	require.NoError(t, ApplySchemaAndMigrations(db), "legacy task_history without rejection_reason should migrate cleanly")
	assertTaskHistoryRejectionReasonAndIndex(t, db)
}

func TestApplySchemaIfNeeded_UpgradesV24TaskHistoryWithoutRejectionReason(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/legacy-task-history-v24.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createLegacyTaskHistoryTable(t, db)
	require.NoError(t, setSchemaVersion(db, 24))

	applied, err := ApplySchemaIfNeeded(db)
	require.NoError(t, err)
	assert.True(t, applied, "version 24 database should run the version 25 repair migration")
	assertTaskHistoryRejectionReasonAndIndex(t, db)

	version, err := getSchemaVersion(db)
	require.NoError(t, err)
	assert.Equal(t, CurrentSchemaVersion, version)
}

func TestMigration_EntityNotesNoteTypeConstraint(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Query entity_notes schema (legacy task_notes and task_notes_backup are dropped in v37).
	var tableSchema string
	require.NoError(t, db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='entity_notes'`).Scan(&tableSchema))
	assert.NotContains(t, tableSchema, "CHECK (note_type IN", "entity_notes note_type CHECK should be dropped (v27)")

	expectedTypes := []string{
		"comment", "decision", "blocker", "solution", "reference",
		"implementation", "testing", "future", "question", "rejection",
	}
	for _, nt := range expectedTypes {
		_, err := db.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES ('task', 999998, ?, 'test')`, nt)
		assert.NoError(t, err, "note type %s should insert", nt)
	}
	_, _ = db.Exec(`DELETE FROM entity_notes WHERE entity_id = 999998`)
}

func assertDisplayViewsCount(t *testing.T, db *sql.DB, want int, msg string) {
	t.Helper()
	for _, viewName := range []string{"epic_display_data", "feature_display_data", "task_display_data"} {
		var count int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='view' AND name=?`, viewName).Scan(&count))
		assert.Equal(t, want, count, "%s: view %s", msg, viewName)
	}
}

func TestMigration_DisplayViewsExistAfterEntityNotesMigration(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	assertDisplayViewsCount(t, db, 1, "after InitDB")
}

func TestMigration_ApplySchemaAndMigrationsRestoresDroppedViews(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, err := InitDB(dbPath)
	require.NoError(t, err)

	for _, view := range []string{"epic_display_data", "feature_display_data", "task_display_data"} {
		_, err := db.Exec("DROP VIEW IF EXISTS " + view)
		require.NoError(t, err)
	}
	assertDisplayViewsCount(t, db, 0, "setup dropped")
	require.NoError(t, ApplySchemaAndMigrations(db))
	require.NoError(t, db.Close())

	db2, err := InitDB(dbPath)
	require.NoError(t, err)
	defer func() { _ = db2.Close() }()
	assertDisplayViewsCount(t, db2, 1, "restored by ApplySchemaAndMigrations")
}

func TestMigration_ApplySchemaIfNeeded_RestoresViewsWhenVersionBehind(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	for _, view := range []string{"epic_display_data", "feature_display_data", "task_display_data"} {
		_, err := db.Exec("DROP VIEW IF EXISTS " + view)
		require.NoError(t, err)
	}
	_, err = db.Exec(`DELETE FROM schema_version`)
	require.NoError(t, err)
	// Pre-v37 schema version triggers the v37 cutover migration which restores dropped display views.
	require.NoError(t, setSchemaVersion(db, 36))

	applied, err := ApplySchemaIfNeeded(db)
	require.NoError(t, err)
	assert.True(t, applied)
	assertDisplayViewsCount(t, db, 1, "restored when version behind")
}

func TestMigration_ApplySchema_RepairsCurrentVersionWhenViewMissing(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/repair-current-version.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.Exec(`DROP VIEW IF EXISTS task_display_data`)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM schema_version`)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(db, CurrentSchemaVersion))

	applied, err := applySchema(db, true)
	require.NoError(t, err)
	assert.True(t, applied)

	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='view' AND name='task_display_data'`).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestMigration_ApplySchema_RepairsCurrentVersionWhenTaskHistoryColumnMissing(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/repair-current-task-history.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createLegacyTaskHistoryTable(t, db)
	require.NoError(t, setSchemaVersion(db, CurrentSchemaVersion))

	applied, err := applySchema(db, true)
	require.NoError(t, err)
	assert.True(t, applied)

	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_history') WHERE name='rejection_reason'`).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestMigration_SchemaVersion(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	version, err := getSchemaVersion(db)
	require.NoError(t, err, "getSchemaVersion should succeed")
	assert.GreaterOrEqual(t, version, 21,
		"schema version should be at least 21 after migration (CurrentSchemaVersion = %d)", CurrentSchemaVersion)
	assert.Equal(t, 38, CurrentSchemaVersion,
		"CurrentSchemaVersion should be 38 (E07-F46 Schema v38 step_runs table, indexes, and 9 cascade delete triggers)")
}
