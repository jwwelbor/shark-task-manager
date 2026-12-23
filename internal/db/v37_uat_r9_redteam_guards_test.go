package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	searchrepo "github.com/jwwelbor/shark-task-manager/internal/repository/search"
)

const r9LegacyTaskNotesDDL = `CREATE TABLE task_notes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL,
	note_type TEXT NOT NULL,
	content TEXT NOT NULL,
	created_by TEXT,
	created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	metadata TEXT,
	FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE
)`

func createR9TaskNotesIndexes(t *testing.T, d *sql.DB, tbl string) {
	t.Helper()
	stmts := []string{
		`CREATE INDEX idx_task_notes_created_at ON ` + tbl + `(created_at)`,
		`CREATE INDEX idx_task_notes_task_id ON ` + tbl + `(task_id)`,
		`CREATE INDEX idx_task_notes_task_type ON ` + tbl + `(task_id, note_type)`,
		`CREATE INDEX idx_task_notes_type ON ` + tbl + `(note_type)`,
		`CREATE INDEX idx_task_notes_type_task ON ` + tbl + `(note_type, task_id)`,
	}
	for _, s := range stmts {
		_, err := d.Exec(s)
		require.NoError(t, err)
	}
}

func runR9MigratedNotesSearchCheck(t *testing.T, open func(*testing.T) *sql.DB, version int, checked bool) {
	t.Helper()
	d := open(t)
	seedPopulatedV36Fixture(t, d)
	if version == 37 {
		require.NoError(t, ApplySchemaAndMigrations(d))
		_, err := d.Exec(r9LegacyTaskNotesDDL)
		require.NoError(t, err)
		_, err = d.Exec(`DROP VIEW viewer_task_relationships`)
		require.NoError(t, err)
	}
	var taskID int64
	require.NoError(t, d.QueryRow(`SELECT MIN(id) FROM tasks`).Scan(&taskID))
	require.NoError(t, migrateSearchFTS(d))

	repo := searchrepo.NewSearchRepository(dbconn.NewDB(d))
	ctx := context.Background()
	const marker = "r9quokkasearchnote"
	before, err := repo.SearchAll(ctx, marker, nil)
	require.NoError(t, err)
	require.Empty(t, before)

	_, err = d.Exec(`INSERT INTO task_notes (task_id, note_type, content) VALUES (?, 'comment', ?)`, taskID, marker)
	require.NoError(t, err)
	if checked {
		applied, runErr := ApplySchemaIfNeeded(d)
		require.NoError(t, runErr)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}

	var count int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=? AND content=?`, taskID, marker).Scan(&count))
	assert.Equal(t, 1, count)
	exists, err := tableExists(d, "task_notes")
	require.NoError(t, err)
	assert.False(t, exists)

	hits, err := repo.SearchAll(ctx, marker, nil)
	require.NoError(t, err)
	assert.Len(t, hits, 1, "migrated note must be immediately searchable after cutover/repair")

	warmApplied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, warmApplied)
	hitsAfter, err := repo.SearchAll(ctx, marker, nil)
	require.NoError(t, err)
	assert.Len(t, hitsAfter, 1)
}

func runR9BugLinkSearchCheck(t *testing.T, open func(*testing.T) *sql.DB, checked bool) {
	t.Helper()
	d := open(t)
	seedPopulatedV36Fixture(t, d)
	var bugID, epicID int64
	var epicKey string
	require.NoError(t, d.QueryRow(`SELECT MIN(id) FROM bugs`).Scan(&bugID))
	require.NoError(t, d.QueryRow(`SELECT id, key FROM epics ORDER BY id LIMIT 1`).Scan(&epicID, &epicKey))
	_, err := d.Exec(`ALTER TABLE bugs ADD COLUMN epic_id INTEGER REFERENCES epics(id)`)
	require.NoError(t, err)
	_, err = d.Exec(`UPDATE bugs SET epic_id=?, linked_entity_type=NULL, linked_entity_key=NULL WHERE id=?`, epicID, bugID)
	require.NoError(t, err)
	require.NoError(t, migrateSearchFTS(d))

	repo := searchrepo.NewSearchRepository(dbconn.NewDB(d))
	ctx := context.Background()
	typ := "bug"
	before, err := repo.SearchAll(ctx, epicKey, &typ)
	require.NoError(t, err)
	require.Empty(t, before)

	if checked {
		applied, runErr := ApplySchemaIfNeeded(d)
		require.NoError(t, runErr)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}

	hits, err := repo.SearchAll(ctx, epicKey, &typ)
	require.NoError(t, err)
	require.Len(t, hits, 1, "backfilled bug linked_entity_key must be searchable immediately")
	assert.Equal(t, bugID, hits[0].ID)

	warmApplied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, warmApplied)
}

func runR9FTSRefreshRollbackCheck(t *testing.T) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "r9-rollback.db")
	seed, err := sql.Open("sqlite", SQLiteImmediateDSN(dbPath))
	require.NoError(t, err)
	configureConnectionPool(seed)
	seedPopulatedV36Fixture(t, seed)
	var taskID int64
	require.NoError(t, seed.QueryRow(`SELECT MIN(id) FROM tasks`).Scan(&taskID))
	require.NoError(t, migrateSearchFTS(seed))
	const marker = "r9rollbacksearchnote"
	_, err = seed.Exec(`INSERT INTO task_notes (task_id, note_type, content) VALUES (?, 'comment', ?)`, taskID, marker)
	require.NoError(t, err)
	require.NoError(t, seed.Close())

	d, _ := openInterceptedSQLite(t, dbPath, func(query string) error {
		if strings.Contains(strings.ToUpper(query), "DELETE FROM ENTITY_SEARCH_FTS") {
			return errors.New("injected fts failure")
		}
		return nil
	})
	err = ApplySchemaAndMigrations(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected fts failure")

	var ver, copied int
	require.NoError(t, d.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&ver))
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content=?`, marker).Scan(&copied))
	assert.Equal(t, 36, ver)
	assert.Equal(t, 0, copied)
	exists, err := tableExists(d, "task_notes")
	require.NoError(t, err)
	assert.True(t, exists)
}

func runR9SearchProjectionMatrix(t *testing.T, open func(*testing.T) *sql.DB, includeRollback bool) {
	t.Helper()
	for _, version := range []int{36, 37} {
		for _, checked := range []bool{false, true} {
			t.Run(fmt.Sprintf("notes_v%d_checked_%t", version, checked), func(t *testing.T) {
				runR9MigratedNotesSearchCheck(t, open, version, checked)
			})
		}
	}
	for _, checked := range []bool{false, true} {
		t.Run(fmt.Sprintf("bug_link_checked_%t", checked), func(t *testing.T) {
			runR9BugLinkSearchCheck(t, open, checked)
		})
	}
	if includeRollback {
		t.Run("fts_refresh_failure_rolls_back_note_copy", func(t *testing.T) {
			runR9FTSRefreshRollbackCheck(t)
		})
	}
}

func TestUATGuard_R9_SearchProjectionRefreshedAndAtomic(t *testing.T) {
	runR9SearchProjectionMatrix(t, openRawTempSQLite, true)
}

func checkR9RetiredNoteTableCase(t *testing.T, open func(*testing.T) *sql.DB, freshMaster map[string]string, tbl string, checked bool) {
	t.Helper()
	d := open(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	for _, q := range []string{
		`INSERT INTO epics (key, title, status, priority) VALUES ('E99', 'E99', 'active', 'medium')`,
		`INSERT INTO features (epic_id, key, title, status) VALUES (1, 'E99-F01', 'F99', 'active')`,
		`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, 'T-E99-F01-001', 'T99', 'todo')`,
		strings.Replace(r9LegacyTaskNotesDDL, "CREATE TABLE task_notes", "CREATE TABLE "+tbl, 1),
	} {
		_, err := d.Exec(q)
		require.NoError(t, err)
	}
	if tbl == "task_notes" {
		createR9TaskNotesIndexes(t, d, tbl)
	}
	const marker = "r9retirednotemarker"
	_, err := d.Exec(`INSERT INTO `+tbl+` (task_id, note_type, content) VALUES (1, 'comment', ?)`, marker)
	require.NoError(t, err)
	if checked {
		applied, runErr := ApplySchemaIfNeeded(d)
		require.NoError(t, runErr)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}
	exists, err := tableExists(d, tbl)
	require.NoError(t, err)
	assert.False(t, exists, "%s must be retired", tbl)
	var noteCount int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=1 AND content=?`, marker).Scan(&noteCount))
	hits, err := searchrepo.NewSearchRepository(dbconn.NewDB(d)).SearchAll(context.Background(), marker, nil)
	require.NoError(t, err)
	if tbl == "task_notes" {
		assert.Equal(t, 1, noteCount)
		assert.Len(t, hits, 1)
	} else {
		assert.Equal(t, 0, noteCount)
		assert.Empty(t, hits)
	}
	assertMasterMapsIdentical(t, freshMaster, readSQLiteMasterEntries(t, d))
	warmApplied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, warmApplied)
}

func runR9RetiredNotesWarmHealthMatrix(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	fresh := open(t)
	require.NoError(t, ApplySchemaAndMigrations(fresh))
	freshMaster := readSQLiteMasterEntries(t, fresh)
	for _, tbl := range []string{"task_notes", "task_notes_backup"} {
		for _, checked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_checked_%t", tbl, checked), func(t *testing.T) {
				checkR9RetiredNoteTableCase(t, open, freshMaster, tbl, checked)
			})
		}
	}
}

func TestUATGuard_R9_RetiredNotesDetectedByWarmHealth(t *testing.T) {
	runR9RetiredNotesWarmHealthMatrix(t, openRawTempSQLite)
}
