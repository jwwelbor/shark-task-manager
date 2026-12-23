package db

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createLegacyEntityClaimsTable(t *testing.T, db *sql.DB, key, agent, sess, note string) {
	t.Helper()
	_, err := db.Exec(`
		CREATE TABLE entity_claims (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entity_type TEXT NOT NULL, entity_key TEXT NOT NULL,
			claimed_by TEXT NOT NULL, session_id TEXT NOT NULL,
			claimed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_heartbeat TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			progress REAL, note TEXT, UNIQUE(entity_type, entity_key)
		);
	`)
	require.NoError(t, err)
	_, err = db.Exec(
		`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, note) VALUES ('task', ?, ?, ?, ?)`,
		key, agent, sess, note,
	)
	require.NoError(t, err)
}

func assertHarnessColumnsNullableText(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, column := range []string{"harness", "harness_version", "harness_model"} {
		var columnType string
		var notNull int
		require.NoError(t, db.QueryRow(`SELECT type, "notnull" FROM pragma_table_info('entity_claims') WHERE name = ?`, column).Scan(&columnType, &notNull))
		assert.Equal(t, "TEXT", columnType, "column %s should be TEXT", column)
		assert.Equal(t, 0, notNull, "column %s should be nullable", column)
	}
}

func TestMigration_EntityClaimsAddHarness_PreservesExistingRows(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/legacy-entity-claims-v35.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createLegacyEntityClaimsTable(t, db, "E01-F01-001", "dev-agent", "sess-legacy-1", "pre-existing claim")
	require.NoError(t, setSchemaVersion(db, 35))

	applied, err := ApplySchemaIfNeeded(db)
	require.NoError(t, err)
	assert.True(t, applied)
	assertHarnessColumnsNullableText(t, db)

	var entityKey, claimedBy, note string
	var harness, harnessVersion, harnessModel sql.NullString
	err = db.QueryRow(`
		SELECT entity_key, claimed_by, note, harness, harness_version, harness_model
		FROM entity_claims WHERE entity_type = 'task' AND entity_key = 'E01-F01-001'
	`).Scan(&entityKey, &claimedBy, &note, &harness, &harnessVersion, &harnessModel)
	require.NoError(t, err)
	assert.Equal(t, "E01-F01-001", entityKey)
	assert.Equal(t, "dev-agent", claimedBy)
	assert.Equal(t, "pre-existing claim", note)
	assert.False(t, harness.Valid)
	assert.False(t, harnessVersion.Valid)
	assert.False(t, harnessModel.Valid)

	version, err := getSchemaVersion(db)
	require.NoError(t, err)
	assert.Equal(t, CurrentSchemaVersion, version, "schema version should advance to %d after migration", CurrentSchemaVersion)
}

func TestMigration_EntityClaimsAddHarness_Idempotent(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	require.NoError(t, migrateEntityClaimsAddHarness(db))
	assertHarnessColumnsNullableText(t, db)
}

func TestMigration_EntityClaimsAddHarness_PartialApplication_HealsOnRerun(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/partial-entity-claims-v35.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createLegacyEntityClaimsTable(t, db, "E01-F01-002", "dev-agent", "sess-partial-1", "crashed mid-migration")
	_, err = db.Exec(`ALTER TABLE entity_claims ADD COLUMN harness TEXT`)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(db, 35))

	applied, err := ApplySchemaIfNeeded(db)
	require.NoError(t, err)
	assert.True(t, applied)
	assertHarnessColumnsNullableText(t, db)

	var entityKey, note string
	var harness, harnessVersion, harnessModel sql.NullString
	err = db.QueryRow(`
		SELECT entity_key, note, harness, harness_version, harness_model
		FROM entity_claims WHERE entity_type = 'task' AND entity_key = 'E01-F01-002'
	`).Scan(&entityKey, &note, &harness, &harnessVersion, &harnessModel)
	require.NoError(t, err)
	assert.Equal(t, "E01-F01-002", entityKey)
	assert.Equal(t, "crashed mid-migration", note)
	assert.False(t, harnessVersion.Valid)
	assert.False(t, harnessModel.Valid)
}

func createLegacyTasksWithoutCompletionMetadata(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`
		CREATE TABLE tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER NOT NULL,
			key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, description TEXT,
			status TEXT NOT NULL, agent_type TEXT, priority INTEGER NOT NULL DEFAULT 5,
			depends_on TEXT, assigned_agent TEXT, file_path TEXT, blocked_reason TEXT,
			execution_order INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			started_at TIMESTAMP, completed_at TIMESTAMP, blocked_at TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
	`)
	require.NoError(t, err)
	_, err = db.Exec(`
		CREATE TABLE epics (
			id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
			description TEXT, status TEXT NOT NULL,
			priority TEXT NOT NULL CHECK (priority IN ('high', 'medium', 'low')),
			business_value TEXT CHECK (business_value IN ('high', 'medium', 'low')),
			file_path TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE features (
			id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL, description TEXT, status TEXT NOT NULL,
			progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
			execution_order INTEGER NULL, file_path TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
		);
		INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic', 'active', 'medium');
		INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feature', 'active');
	`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, 'T-E01-F01-001', 'Legacy task', 'todo')`)
	require.NoError(t, err)
	_, err = db.Exec(`ALTER TABLE tasks ADD COLUMN completed_by TEXT;`)
	require.NoError(t, err)
}

func TestMigration_CompletionMetadata_PartialApplication_HealsOnRerun(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/partial-completion-metadata.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createLegacyTasksWithoutCompletionMetadata(t, db)
	require.NoError(t, setSchemaVersion(db, 5))

	applied, err := ApplySchemaIfNeeded(db)
	require.NoError(t, err)
	assert.True(t, applied)

	for _, col := range []string{"completed_by", "completion_notes", "files_changed", "tests_passed", "verification_status", "time_spent_minutes"} {
		exists, colErr := columnExists(db, "tasks", col)
		require.NoError(t, colErr)
		assert.True(t, exists, "column %s must exist after healing", col)
	}
	var key, verificationStatus string
	var completedBy, completionNotes, filesChanged sql.NullString
	var testsPassed sql.NullBool
	var timeSpentMinutes sql.NullInt64
	err = db.QueryRow(`SELECT key, completed_by, completion_notes, files_changed, tests_passed, verification_status, time_spent_minutes FROM tasks WHERE key = 'T-E01-F01-001'`).
		Scan(&key, &completedBy, &completionNotes, &filesChanged, &testsPassed, &verificationStatus, &timeSpentMinutes)
	require.NoError(t, err)
	assert.Equal(t, "pending", verificationStatus)
	assert.False(t, completionNotes.Valid)
	_, err = db.Exec(`UPDATE tasks SET verification_status = 'bogus' WHERE key = 'T-E01-F01-001'`)
	assert.Error(t, err)
}

func TestMigration_WorkSessionsTaskCascadePreserved(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E91', 'Work session cascade epic', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES ((SELECT id FROM epics WHERE key = 'E91'), 'E91-F01', 'Feature', 'active')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO tasks (feature_id, key, title, status, priority) VALUES ((SELECT id FROM features WHERE key = 'E91-F01'), 'T-E91-F01-001', 'Task', 'todo', 5)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO work_sessions (entity_type, entity_key, task_id, started_at) VALUES ('task', 'T-E91-F01-001', (SELECT id FROM tasks WHERE key = 'T-E91-F01-001'), CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM tasks WHERE key = 'T-E91-F01-001'`)
	require.NoError(t, err)

	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM work_sessions WHERE entity_key = 'T-E91-F01-001'`).Scan(&count))
	assert.Equal(t, 0, count)
}

func TestMigration_ApplySchemaIfNeeded_UpgradesV23SearchIndex(t *testing.T) {
	database, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = database.Close() }()

	_, err = database.Exec(`INSERT INTO epics (key, title, description, status, priority) VALUES ('E99', 'Preexisting searchable epic', 'migration backfill sentinel', 'active', 'high')`)
	require.NoError(t, err)
	_, err = database.Exec(`DROP TABLE IF EXISTS entity_search_fts`)
	require.NoError(t, err)
	_, err = database.Exec(`CREATE VIRTUAL TABLE task_search_fts USING fts5(task_id UNINDEXED, key UNINDEXED, title, description)`)
	require.NoError(t, err)
	_, err = database.Exec(`DELETE FROM schema_version`)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(database, 23))

	applied, err := ApplySchemaIfNeeded(database)
	require.NoError(t, err)
	assert.True(t, applied)

	unifiedExists, err := tableExists(database, "entity_search_fts")
	require.NoError(t, err)
	assert.True(t, unifiedExists)
	legacyExists, err := tableExists(database, "task_search_fts")
	require.NoError(t, err)
	assert.False(t, legacyExists)

	var indexedRows int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM entity_search_fts WHERE entity_type = 'epic' AND key = 'E99' AND entity_search_fts MATCH '"backfill"'`).Scan(&indexedRows))
	assert.Equal(t, 1, indexedRows)
}

func TestMigration_SprintCompletions_SchemaVersion(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	version, err := getSchemaVersion(db)
	require.NoError(t, err)
	assert.Equal(t, CurrentSchemaVersion, version)

	exists, err := tableExists(db, "sprint_completions")
	require.NoError(t, err)
	assert.True(t, exists)
	var columnCount, indexCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sprint_completions')`).Scan(&columnCount))
	assert.Greater(t, columnCount, 0)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_sprint_completions_sprint'`).Scan(&indexCount))
	assert.Equal(t, 1, indexCount)

	require.NoError(t, migrateSprintCompletionsTable(db))
	versionAfter, err := getSchemaVersion(db)
	require.NoError(t, err)
	assert.Equal(t, CurrentSchemaVersion, versionAfter)
}
