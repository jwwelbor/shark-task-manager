package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/note"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkR3F1MissingRejectionColumn(t *testing.T, sqlDB *sql.DB, fast bool, taskID int64) {
	t.Helper()
	seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 00:00:01"}})
	_, err := sqlDB.Exec(`DROP INDEX idx_task_history_rejection_reason`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`ALTER TABLE task_history DROP COLUMN rejection_reason`)
	require.NoError(t, err)

	if fast {
		applied, aErr := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, aErr)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	}
	exists, err := columnExists(sqlDB, "task_history", "rejection_reason")
	require.NoError(t, err)
	assert.True(t, exists)
	var idxCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_task_history_rejection_reason'`).Scan(&idxCount))
	assert.Equal(t, 1, idxCount)
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))

	appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.False(t, appliedAgain)
}

func TestUATGuard_R3_F1_MissingRejectionReasonColumnRepairsOnBothSeams(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "Always"
		if fast {
			name = "IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB, taskID := openReconcileTestDB(t)
			checkR3F1MissingRejectionColumn(t, sqlDB, fast, taskID)
		})
	}
	t.Run("negative_error_controls", func(t *testing.T) {
		assert.False(t, isMissingRepairableColumnError(errors.New("no such column: bogus_col")))
		assert.False(t, isMissingRepairableColumnError(errors.New("no such column: other_table.rejection_reason")))
		assert.False(t, isMissingRepairableColumnError(errors.New("no such column: entity_history.rejection_reason")))
		assert.False(t, isMissingRepairableColumnError(errors.New("no such column: rejection_reason")))
		assert.False(t, isMissingRepairableColumnError(errors.New("no such column: rejection_reason_extra")))
		assert.True(t, isMissingRepairableColumnError(errors.New("no such column: task_history.rejection_reason")))
		assert.True(t, isMissingRepairableColumnError(errors.New("no such column: main.task_history.rejection_reason")))
	})
	t.Run("entity_history_missing_rejection_reason_errors", func(t *testing.T) {
		sqlDB, _ := openReconcileTestDB(t)
		_, err := sqlDB.Exec(`ALTER TABLE entity_history DROP COLUMN rejection_reason`)
		require.NoError(t, err)

		unqualErr := errors.New("no such column: rejection_reason")
		assert.False(t, isRepairableTaskHistoryColumnDrift(sqlDB, unqualErr))

		needs, nErr := needsSchemaRepair(sqlDB)
		require.Error(t, nErr)
		assert.False(t, needs)
		assert.Contains(t, nErr.Error(), "entity_history.rejection_reason")

		applied, aErr := ApplySchemaIfNeeded(sqlDB)
		require.Error(t, aErr)
		assert.False(t, applied)
		assert.Contains(t, aErr.Error(), "entity_history.rejection_reason")
	})
}

func checkR3F2DistinctLegacyNotes(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`DROP TABLE task_notes`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`CREATE TABLE task_notes (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content, created_at) VALUES (1001, 1, 'comment', 'same content at different times', '2025-01-01 00:00:00')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_at) VALUES (1002, 'task', 1, 'comment', 'same content at different times', '2025-02-01 00:00:00')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content, created_at) VALUES (1003, 1, 'comment', 'same second distinct id', '2025-02-01 00:00:00')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_at) VALUES (1004, 'task', 1, 'comment', 'same second distinct id', '2025-02-01 00:00:00')`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var diffDates, orig1001, sameSec, orig1003, srcExists int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=1 AND content='same content at different times'`).Scan(&diffDates))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE id=1001 AND created_at='2025-01-01 00:00:00'`).Scan(&orig1001))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=1 AND content='same second distinct id'`).Scan(&sameSec))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE id=1003 AND created_at='2025-02-01 00:00:00'`).Scan(&orig1003))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='task_notes'`).Scan(&srcExists))
	assert.Equal(t, 2, diffDates)
	assert.Equal(t, 1, orig1001)
	assert.Equal(t, 2, sameSec)
	assert.Equal(t, 1, orig1003)
	assert.Equal(t, 0, srcExists)
}

func TestUATGuard_R3_F2_DistinctLegacyNotesPreservedAcrossTimestampsAndIDs(t *testing.T) {
	t.Run("distinct_timestamps_and_ids", func(t *testing.T) {
		checkR3F2DistinctLegacyNotes(t, openRawTempSQLite(t))
	})
	t.Run("id_collision_with_distinct_timestamp_preserves_both", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedPopulatedV36Fixture(t, sqlDB)
		_, err := sqlDB.Exec(`DROP TABLE task_notes`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE task_notes (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content, created_at) VALUES (1002, 1, 'comment', 'colliding id diff date', '2025-01-15 00:00:00')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_at) VALUES (1002, 'task', 1, 'comment', 'colliding id diff date', '2025-02-01 00:00:00')`)
		require.NoError(t, err)

		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		var total, jan15 int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='colliding id diff date'`).Scan(&total))
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='colliding id diff date' AND created_at='2025-01-15 00:00:00'`).Scan(&jan15))
		assert.Equal(t, 2, total)
		assert.Equal(t, 1, jan15)
	})
}

func checkR3F3DeletedBackupNote(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`DROP TABLE task_notes_backup`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`CREATE TABLE task_notes_backup (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT, FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes_backup (id, task_id, note_type, content) VALUES (1001, 1, 'comment', 'deleted after original migration')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_at) SELECT id, 'task', task_id, note_type, content, created_at FROM task_notes_backup`)
	require.NoError(t, err)
	require.NoError(t, note.NewEntityNoteRepository(dbconn.NewDB(sqlDB)).Delete(context.Background(), 1001))

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var resurrected, backupExists int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='deleted after original migration'`).Scan(&resurrected))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='task_notes_backup'`).Scan(&backupExists))
	assert.Zero(t, resurrected)
	assert.Zero(t, backupExists)
}

func TestUATGuard_R3_F3_DeletedNoteInRetiredBackupNotResurrected(t *testing.T) {
	checkR3F3DeletedBackupNote(t, openRawTempSQLite(t))
}

func seedLegacyRelationshipFixtures(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	for _, kind := range []string{"task", "feature", "epic"} {
		parent := kind + "s"
		legacy := kind + "_relationships"
		from, to := "from_"+kind+"_id", "to_"+kind+"_id"
		_, err := sqlDB.Exec("DROP TABLE IF EXISTS " + legacy)
		require.NoError(t, err)
		_, err = sqlDB.Exec("CREATE TABLE " + legacy + " (id INTEGER PRIMARY KEY AUTOINCREMENT, " + from + " INTEGER NOT NULL REFERENCES " + parent + "(id) ON DELETE CASCADE, " + to + " INTEGER NOT NULL REFERENCES " + parent + "(id) ON DELETE CASCADE, relationship_type TEXT NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(" + from + "," + to + ",relationship_type))")
		require.NoError(t, err)
		_, err = sqlDB.Exec("INSERT INTO " + legacy + " (" + from + "," + to + ",relationship_type,created_at) VALUES (1, 2, 'references', '2025-01-03 00:00:00')")
		require.NoError(t, err)
		_, err = sqlDB.Exec("INSERT INTO " + legacy + " (" + from + "," + to + ",relationship_type,created_at) VALUES (1, 2, 'depends_on', '2025-01-02 00:00:00')")
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES (?, 1, ?, 2, 'depends_on')`, kind, kind)
		require.NoError(t, err)
	}
}

func checkR3F4LegacyRelationships(t *testing.T, sqlDB *sql.DB, alreadyV37 bool) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	if alreadyV37 {
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	}
	seedLegacyRelationshipFixtures(t, sqlDB)

	if alreadyV37 {
		applied, err := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	}
	for _, kind := range []string{"task", "feature", "epic"} {
		var refs, deps int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_relationships WHERE from_entity_type=? AND to_entity_type=? AND from_entity_id=1 AND to_entity_id=2 AND relationship_type='references' AND created_at='2025-01-03 00:00:00'`, kind, kind).Scan(&refs))
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_relationships WHERE from_entity_type=? AND to_entity_type=? AND from_entity_id=1 AND to_entity_id=2 AND relationship_type='depends_on'`, kind, kind).Scan(&deps))
		assert.Equal(t, 1, refs, "kind=%s references link must migrate", kind)
		assert.Equal(t, 1, deps, "kind=%s existing depends_on link must not duplicate", kind)
		exists, err := tableExists(sqlDB, kind+"_relationships")
		require.NoError(t, err)
		assert.False(t, exists)
	}
	var viewerJSON string
	require.NoError(t, sqlDB.QueryRow(`SELECT relationships_json FROM viewer_task_relationships WHERE task_id = 1`).Scan(&viewerJSON))
	assert.Contains(t, viewerJSON, `"relationship_type":"references"`)

	appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.False(t, appliedAgain)
}

func TestUATGuard_R3_F4_LegacyRelationshipsMigratedBeforeDrop(t *testing.T) {
	for _, current := range []bool{false, true} {
		name := "v36_upgrade"
		if current {
			name = "v37_repair"
		}
		t.Run(name, func(t *testing.T) {
			checkR3F4LegacyRelationships(t, openRawTempSQLite(t), current)
		})
	}
	t.Run("fail_closed_invalid_relationship_type_preserves_source", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedPopulatedV36Fixture(t, sqlDB)
		_, err := sqlDB.Exec(`DROP TABLE task_relationships`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE task_relationships (id INTEGER PRIMARY KEY, from_task_id INTEGER, to_task_id INTEGER, relationship_type TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_relationships (from_task_id, to_task_id, relationship_type) VALUES (1, 2, 'not_a_valid_rel_type')`)
		require.NoError(t, err)

		err = ApplySchemaAndMigrations(sqlDB)
		require.Error(t, err)
		var rows int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM task_relationships`).Scan(&rows))
		assert.Equal(t, 1, rows)
	})
	t.Run("fail_closed_missing_relationship_type_column_preserves_source", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedPopulatedV36Fixture(t, sqlDB)
		_, err := sqlDB.Exec(`DROP TABLE task_relationships`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TABLE task_relationships (id INTEGER PRIMARY KEY, from_task_id INTEGER, to_task_id INTEGER)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_relationships (from_task_id, to_task_id) VALUES (1, 2)`)
		require.NoError(t, err)

		err = ApplySchemaAndMigrations(sqlDB)
		require.Error(t, err)
		var rows int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM task_relationships`).Scan(&rows))
		assert.Equal(t, 1, rows)
	})
}

func checkR3F5HistoryExactTail(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	_, err := sqlDB.Exec(`UPDATE tasks SET status = 'development' WHERE id = ?`, taskID)
	require.NoError(t, err)
	seedEH(t, sqlDB, taskID, []ehSeed{
		{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:01.000+00:00"},
		{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01"},
	})
	seedTH(t, sqlDB, taskID, []thSeed{
		{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
		{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
	})
	assert.Equal(t, int64(1), countUnmatchedTH(t, sqlDB))

	applied, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	retry, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Zero(t, retry)
	assert.Equal(t, 3, countEntityHistoryTasks(t, sqlDB))

	var revToDev, devToRev int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND from_status='review' AND to_status='development'`).Scan(&revToDev))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND from_status='development' AND to_status='review'`).Scan(&devToRev))
	assert.Equal(t, 2, revToDev)
	assert.Equal(t, 1, devToRev)

	appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.False(t, appliedAgain)
}

func TestUATGuard_R3_F5_ExactMatchedTailVisibleToCausalTailGuard(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	checkR3F5HistoryExactTail(t, sqlDB, taskID)
}

func TestUATGuard_R5_HistorySameMillisecondTailFlipIdempotent(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	_, err := sqlDB.Exec(`UPDATE tasks SET status = 'B' WHERE id = ?`, taskID)
	require.NoError(t, err)
	seedEH(t, sqlDB, taskID, []ehSeed{
		{fromStatus: ns("A"), toStatus: "B", changedAt: "2026-01-01T00:00:01Z"},
	})
	seedTH(t, sqlDB, taskID, []thSeed{
		{oldStatus: ns("X"), newStatus: "Y", timestamp: "2026-01-01 00:00:01"},
		{oldStatus: ns("A"), newStatus: "B", timestamp: "2026-01-01 00:00:01"},
	})

	assert.Equal(t, int64(1), countUnmatchedTH(t, sqlDB))

	run1, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(1), run1)
	assert.Equal(t, 2, countEntityHistoryTasks(t, sqlDB))

	var xyID, abID int64
	var latestStatus string
	require.NoError(t, sqlDB.QueryRow(`SELECT id FROM entity_history WHERE entity_type='task' AND from_status='X' AND to_status='Y'`).Scan(&xyID))
	require.NoError(t, sqlDB.QueryRow(`SELECT id FROM entity_history WHERE entity_type='task' AND from_status='A' AND to_status='B'`).Scan(&abID))
	require.NoError(t, sqlDB.QueryRow(`SELECT to_status FROM entity_history WHERE entity_type='task' ORDER BY id DESC LIMIT 1`).Scan(&latestStatus))
	assert.Less(t, xyID, abID, "backfilled earlier transition X->Y must precede dual-written A->B")
	assert.Equal(t, "B", latestStatus)

	run2, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Zero(t, run2)
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
}

func runRepeatedLegacyNotesReconcile(t *testing.T, sqlDB *sql.DB, expectedTotal int) {
	t.Helper()
	for call := 1; call <= 3; call++ {
		require.NoError(t, reconcileLegacyTaskNotesTablesExec(sqlDB), "call %d", call)
		var cnt int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=1 AND content='null-ts-note'`).Scan(&cnt))
		assert.Equal(t, expectedTotal, cnt, "call %d", call)
	}
}

func TestUATGuard_R5_NullCreatedAtFallbackIdempotent(t *testing.T) {
	t.Run("id_collision_with_null_ts", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedPopulatedV36Fixture(t, sqlDB)
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		_, err := sqlDB.Exec(`CREATE TABLE task_notes (id INTEGER PRIMARY KEY, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP, metadata TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content, created_at) VALUES (500, 1, 'comment', 'null-ts-note', NULL)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_at) VALUES (500, 'task', 1, 'comment', 'other-note', '2025-01-01 00:00:00')`)
		require.NoError(t, err)
		runRepeatedLegacyNotesReconcile(t, sqlDB, 1)
	})
	t.Run("duplicate_nonnull_id_with_null_ts", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedPopulatedV36Fixture(t, sqlDB)
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		_, err := sqlDB.Exec(`CREATE TABLE task_notes (id INTEGER, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP, metadata TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content, created_at) VALUES (600, 1, 'comment', 'null-ts-note', NULL), (600, 1, 'comment', 'null-ts-note', NULL)`)
		require.NoError(t, err)
		runRepeatedLegacyNotesReconcile(t, sqlDB, 2)
	})
	t.Run("no_id_column_with_null_ts_and_populated_sibling", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedPopulatedV36Fixture(t, sqlDB)
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		_, err := sqlDB.Exec(`CREATE TABLE task_notes (task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP, metadata TEXT)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_notes (task_id, note_type, content, created_at) VALUES (1, 'comment', 'null-ts-note', '2025-01-01 00:00:00'), (1, 'comment', 'null-ts-note', NULL)`)
		require.NoError(t, err)
		runRepeatedLegacyNotesReconcile(t, sqlDB, 2)
	})
}

func TestUATGuard_R5_VerifyMixedTimestampedAndNullNotesDetectsDeficit(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	_, err := sqlDB.Exec(`CREATE TABLE task_notes (task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP, metadata TEXT)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes (task_id, note_type, content, created_at) VALUES (1, 'comment', 'mixed-ts', '2025-01-01 00:00:00'), (1, 'comment', 'mixed-ts', NULL)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_at) VALUES ('task', 1, 'comment', 'mixed-ts', '2025-01-01 00:00:00')`)
	require.NoError(t, err)

	cols, err := readTableColumnSet(sqlDB, "task_notes")
	require.NoError(t, err)
	p := newTaskNotesSQLParts("task_notes", cols)
	err = verifyTaskNotesMigratedExec(sqlDB, "task_notes", p, cols)
	require.Error(t, err)

	_, err = sqlDB.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_at) VALUES ('task', 1, 'comment', 'mixed-ts', '2026-12-22 08:00:00')`)
	require.NoError(t, err)
	require.NoError(t, verifyTaskNotesMigratedExec(sqlDB, "task_notes", p, cols))
}
