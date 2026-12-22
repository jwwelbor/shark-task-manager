package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	ehrepo "github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetHistoryTables(t *testing.T, sqlDB *sql.DB, taskID int64, status string) {
	t.Helper()
	_, err := sqlDB.Exec(`DELETE FROM entity_history`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DELETE FROM task_history`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, status, taskID)
	require.NoError(t, err)
}

func assertBackfillIdempotent(t *testing.T, sqlDB *sql.DB, wantFirst int64, wantTotal int) {
	t.Helper()
	assert.Equal(t, wantFirst, countUnmatchedTH(t, sqlDB))
	first, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, wantFirst, first)
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
	needs, err := needsSchemaRepair(sqlDB)
	require.NoError(t, err)
	assert.False(t, needs)
	second, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(0), second)
	assert.Equal(t, wantTotal, countEntityHistoryTasks(t, sqlDB))
}

func seedR2F1CombinedCase(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	resetHistoryTables(t, sqlDB, taskID, "development")
	seedEH(t, sqlDB, taskID, []ehSeed{
		{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:01.100+00:00"},
		{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.200+00:00"},
	})
	seedTH(t, sqlDB, taskID, []thSeed{
		{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
		{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
		{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
	})
}

func checkR2F1ReconciliationIdempotence(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	t.Run("combined_same_second_cycle_and_multiplicity", func(t *testing.T) {
		seedR2F1CombinedCase(t, sqlDB, taskID)
		assertBackfillIdempotent(t, sqlDB, 1, 3)
	})
	t.Run("combined_via_ApplySchemaIfNeeded", func(t *testing.T) {
		seedR2F1CombinedCase(t, sqlDB, taskID)
		applied, err := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
		assertBackfillIdempotent(t, sqlDB, 0, 3)
	})
	t.Run("combined_via_ApplySchemaAndMigrations", func(t *testing.T) {
		seedR2F1CombinedCase(t, sqlDB, taskID)
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		assertBackfillIdempotent(t, sqlDB, 0, 3)
	})
	t.Run("exact_second_distinct_metadata_and_legacy_tail", func(t *testing.T) {
		resetHistoryTables(t, sqlDB, taskID, "development")
		seedEH(t, sqlDB, taskID, []ehSeed{
			{fromStatus: ns("review"), toStatus: "development", notes: "service-meta", changedAt: "2026-12-22 00:00:01"},
			{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.200+00:00"},
		})
		seedTH(t, sqlDB, taskID, []thSeed{
			{oldStatus: ns("review"), newStatus: "development", notes: "", timestamp: "2026-12-22 00:00:01"},
			{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
			{oldStatus: ns("review"), newStatus: "development", notes: "legacy-tail", timestamp: "2026-12-22 00:00:01"},
		})
		assertBackfillIdempotent(t, sqlDB, 1, 3)
		var svcMeta, legacyTail int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE notes='service-meta'`).Scan(&svcMeta))
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE notes='legacy-tail'`).Scan(&legacyTail))
		assert.Equal(t, 1, svcMeta)
		assert.Equal(t, 1, legacyTail)
	})
	t.Run("subsecond_zero_offset_tie_does_not_flip_tail_guard", func(t *testing.T) {
		resetHistoryTables(t, sqlDB, taskID, "development")
		seedEH(t, sqlDB, taskID, []ehSeed{
			{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:01.000+00:00"},
			{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.000+00:00"},
		})
		seedTH(t, sqlDB, taskID, []thSeed{
			{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
			{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
			{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
		})
		assertBackfillIdempotent(t, sqlDB, 1, 3)
	})
}

func TestUATGuard_R2_F1_CombinedMultiplicityAndTailIdempotence(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	checkR2F1ReconciliationIdempotence(t, sqlDB, taskID)
}

func checkR2F2TransitiveViews(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	stmts := []string{
		`CREATE VIEW custom_cc_l1 AS SELECT id, key FROM change_cards`,
		`CREATE VIEW custom_cc_l2 AS SELECT key FROM custom_cc_l1`,
		`CREATE VIEW custom_cc_l3 AS SELECT key FROM custom_cc_l2`,
		`CREATE VIEW custom_over_display AS SELECT id, key FROM task_display_data`,
		// Drop and recreate l1 so l1 has a higher sqlite_master rowid than l2/l3.
		`DROP VIEW custom_cc_l1`,
		`CREATE VIEW custom_cc_l1 AS SELECT id, key FROM change_cards`,
		`CREATE TRIGGER custom_cc_l1_instead_insert INSTEAD OF INSERT ON custom_cc_l1 BEGIN INSERT INTO change_cards (key, title) VALUES (NEW.key, NEW.key); END`,
	}
	for _, stmt := range stmts {
		_, err := sqlDB.Exec(stmt)
		require.NoError(t, err, "setup %s", stmt)
	}

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	for _, view := range []string{"custom_cc_l1", "custom_cc_l2", "custom_cc_l3", "custom_over_display"} {
		var cnt int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM `+view).Scan(&cnt), "query %s", view)
		assert.Positive(t, cnt, "view %s must remain populated", view)
	}
	var trigCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='custom_cc_l1_instead_insert'`).Scan(&trigCount))
	assert.Equal(t, 1, trigCount)

	applied, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.False(t, applied)
}

func TestUATGuard_R2_F2_TransitiveViewChainsAcrossRebuilds(t *testing.T) {
	t.Run("change_cards_v37_three_level_and_out_of_order_views", func(t *testing.T) {
		checkR2F2TransitiveViews(t, openRawTempSQLite(t))
	})
	t.Run("legacy_ideas_rebuild_preserves_transitive_views", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		_, err := sqlDB.Exec(`CREATE TABLE ideas (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, description TEXT,
			created_date TIMESTAMP NOT NULL,
			priority INTEGER CHECK (priority >= 1 AND priority <= 10),
			"order" INTEGER, notes TEXT, related_docs TEXT, dependencies TEXT,
			status TEXT NOT NULL CHECK (status IN ('new', 'on_hold', 'converted', 'archived')) DEFAULT 'new',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			converted_to_type TEXT CHECK (converted_to_type IN ('epic', 'feature', 'task')),
			converted_to_key TEXT, converted_at TIMESTAMP
		)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO ideas (key, title, created_date) VALUES ('I01', 'One', '2026-12-22 00:00:00')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE VIEW custom_idea_v1 AS SELECT id, key FROM ideas`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE VIEW custom_idea_v2 AS SELECT key FROM custom_idea_v1`)
		require.NoError(t, err)
		require.NoError(t, rebuildIdeasWithDisplayOrder(sqlDB))
		var cnt int
		require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM custom_idea_v2`).Scan(&cnt))
		assert.Equal(t, 1, cnt)
	})
}

func checkR2F3CombinedRepairRollback(t *testing.T, sqlDB *sql.DB, taskID int64, fast bool) {
	t.Helper()
	seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"}})
	_, err := sqlDB.Exec(`DROP VIEW viewer_task_relationships`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DROP TABLE advance_guard_consumptions`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`CREATE TRIGGER abort_eh_backfill BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'injected backfill failure'); END`)
	require.NoError(t, err)

	if fast {
		_, err = ApplySchemaIfNeeded(sqlDB)
	} else {
		err = ApplySchemaAndMigrations(sqlDB)
	}
	require.Error(t, err)

	var views, guards int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='viewer_task_relationships'`).Scan(&views))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='advance_guard_consumptions'`).Scan(&guards))
	assert.Equal(t, 0, views, "structural view repair must roll back when backfill fails")
	assert.Equal(t, 0, guards, "structural table repair must roll back when backfill fails")

	_, err = sqlDB.Exec(`DROP TRIGGER abort_eh_backfill`)
	require.NoError(t, err)
	if fast {
		var applied bool
		applied, err = ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	}
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='viewer_task_relationships'`).Scan(&views))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='advance_guard_consumptions'`).Scan(&guards))
	assert.Equal(t, 1, views)
	assert.Equal(t, 1, guards)
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
}

func checkR2F3UpgradePrecreationRollback(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`DROP TABLE advance_guard_consumptions`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`CREATE TRIGGER abort_eh_backfill BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'injected upgrade backfill failure'); END`)
	require.NoError(t, err)

	err = ApplySchemaAndMigrations(sqlDB)
	require.Error(t, err)
	var version, guardTable int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&version))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='advance_guard_consumptions'`).Scan(&guardTable))
	assert.Equal(t, 36, version)
	assert.Equal(t, 0, guardTable, "precreated table must not survive failed v36->v37 upgrade")

	_, err = sqlDB.Exec(`DROP TRIGGER abort_eh_backfill`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='advance_guard_consumptions'`).Scan(&guardTable))
	assert.Equal(t, 1, guardTable)
}

func TestUATGuard_R2_F3_AtomicStartupRepairAndUpgradePrecreation(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "v37_repair_Always"
		if fast {
			name = "v37_repair_IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB, taskID := openReconcileTestDB(t)
			checkR2F3CombinedRepairRollback(t, sqlDB, taskID, fast)
		})
	}
	t.Run("v36_upgrade_precreation_rollback", func(t *testing.T) {
		checkR2F3UpgradePrecreationRollback(t, openRawTempSQLite(t))
	})
	t.Run("v28_upgrade_failure_stays_retryable_and_preserves_data", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		require.NoError(t, createLegacyPreQuestionBaseSchema(sqlDB))
		require.NoError(t, runVersionedMigrationsUpTo(sqlDB, 0, 28))
		require.NoError(t, setSchemaVersion(sqlDB, 28))
		_, err := sqlDB.Exec(`INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic', 'active', 'medium')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feature', 'active')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO tasks (id, feature_id, key, title, status) VALUES (1, 1, 'T-E01-F01-001', 'Task', 'development')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (1, 'todo', 'development', '2026-12-22 00:00:01')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`DROP TABLE advance_guard_consumptions`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`CREATE TRIGGER abort_eh_backfill BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'injected v28 backfill failure'); END`)
		require.NoError(t, err)

		err = ApplySchemaAndMigrations(sqlDB)
		require.Error(t, err)
		var maxVer int
		require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
		assert.Equal(t, 28, maxVer)

		_, err = sqlDB.Exec(`DROP TRIGGER abort_eh_backfill`)
		require.NoError(t, err)
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
		assert.Equal(t, CurrentSchemaVersion, maxVer)
	})
}

func checkR2F4SequencePreservation(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	t.Run("deleted_highest_change_card", func(t *testing.T) {
		seedPopulatedV36Fixture(t, sqlDB)
		res, err := sqlDB.Exec(`INSERT INTO change_cards (key, title) VALUES ('CC-DELETED', 'Deleted')`)
		require.NoError(t, err)
		deletedID, err := res.LastInsertId()
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO entity_history (entity_type, entity_id, to_status, notes) VALUES ('change', ?, 'approved', 'prior deleted change audit')`, deletedID)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`DELETE FROM change_cards WHERE id = ?`, deletedID)
		require.NoError(t, err)

		var prevSeq int64
		require.NoError(t, sqlDB.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name='change_cards'`).Scan(&prevSeq))
		require.Equal(t, deletedID, prevSeq)

		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		res, err = sqlDB.Exec(`INSERT INTO change_cards (key, title) VALUES ('CC-NEW', 'New')`)
		require.NoError(t, err)
		newID, err := res.LastInsertId()
		require.NoError(t, err)
		assert.Greater(t, newID, prevSeq)

		repo := ehrepo.NewEntityHistoryRepository(dbconn.NewDB(sqlDB))
		hist, err := repo.ListByEntity(context.Background(), models.EntityTypeChange, newID)
		require.NoError(t, err)
		assert.Empty(t, hist, "new change card must not inherit deleted card audit history")
	})
}

func checkR2F4EmptyTableSequence(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	var prevSeq int64
	require.NoError(t, sqlDB.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name='change_cards'`).Scan(&prevSeq))
	_, err := sqlDB.Exec(`DELETE FROM change_cards`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))

	res, err := sqlDB.Exec(`INSERT INTO change_cards (key, title) VALUES ('CC-AFTER-EMPTY', 'After Empty')`)
	require.NoError(t, err)
	newID, err := res.LastInsertId()
	require.NoError(t, err)
	assert.Greater(t, newID, prevSeq)
}

func TestUATGuard_R2_F4_AutoincrementSequenceHighWaterMarkPreserved(t *testing.T) {
	checkR2F4SequencePreservation(t, openRawTempSQLite(t))
	t.Run("deleted_all_change_cards_empty_table", func(t *testing.T) {
		checkR2F4EmptyTableSequence(t, openRawTempSQLite(t))
	})
	t.Run("legacy_tasks_rebuild_preserves_sequence", func(t *testing.T) {
		sqlDB, taskID := openReconcileTestDB(t)
		_, err := sqlDB.Exec(`DELETE FROM tasks WHERE id = ?`, taskID)
		require.NoError(t, err)
		var prevSeq int64
		require.NoError(t, sqlDB.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name='tasks'`).Scan(&prevSeq))
		require.Equal(t, taskID, prevSeq)

		err = withDisabledFKTx(sqlDB, true, func(tx *sql.Tx) error {
			spec, specErr := statusConstraintTasksRebuildSpecForTx(tx)
			if specErr != nil {
				return specErr
			}
			return rebuildTableInTx(tx, spec)
		})
		require.NoError(t, err)
		var featureID int64
		require.NoError(t, sqlDB.QueryRow(`SELECT id FROM features LIMIT 1`).Scan(&featureID))
		res, err := sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-NEW', 'New', 'todo')`, featureID)
		require.NoError(t, err)
		newID, err := res.LastInsertId()
		require.NoError(t, err)
		assert.Greater(t, newID, prevSeq)
	})
}

func TestUATGuard_R2_F5_LegacyTaskNotesRetryAndPartialCopyPreservesData(t *testing.T) {
	t.Run("interrupted_v9_copy_retries_cleanly_to_v37", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "legacy.db")
		d := openRawTempSQLiteAtPath(t, path)
		require.NoError(t, createLegacyPreQuestionBaseSchema(d))
		require.NoError(t, runVersionedMigrationsUpTo(d, 0, 8))
		require.NoError(t, setSchemaVersion(d, 8))
		_, err := d.Exec(`INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'epic', 'active', 'medium')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'feature', 'active')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO tasks (id, feature_id, key, title, status) VALUES (1, 1, 'T-E01-F01-001', 'task', 'development')`)
		require.NoError(t, err)
		_, err = d.Exec(`CREATE TABLE task_notes (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT, FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE)`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO task_notes (task_id, note_type, content) VALUES (1, 'comment', 'must survive retry')`)
		require.NoError(t, err)
		require.NoError(t, d.Close())

		inject := true
		faultDB, _ := openInterceptedSQLite(t, path, func(q string) error {
			if inject && strings.Contains(q, "INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_by, created_at, metadata)") {
				return context.DeadlineExceeded
			}
			return nil
		})
		err = ApplySchemaAndMigrations(faultDB)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		inject = false
		require.NoError(t, ApplySchemaAndMigrations(faultDB))

		var notesAfter, legacyTable int
		require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='must survive retry'`).Scan(&notesAfter))
		require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('task_notes', 'task_notes_backup')`).Scan(&legacyTable))
		assert.Equal(t, 1, notesAfter)
		assert.Equal(t, 0, legacyTable)
	})
	t.Run("preexisting_destination_and_id_collision_reconciles_before_v37_drop", func(t *testing.T) {
		checkR2F5PreexistingNotesReconcile(t, openRawTempSQLite(t))
	})
}

func checkR2F5PreexistingNotesReconcile(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`DELETE FROM entity_notes`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DELETE FROM task_notes`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content) VALUES (1, 'epic', 1, 'comment', 'epic owner')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content) VALUES (2, 'task', 1, 'comment', 'already copied')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content) VALUES (1, 1, 'comment', 'colliding id uncopied')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO task_notes (id, task_id, note_type, content) VALUES (2, 1, 'comment', 'already copied')`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var epicCnt, dupCnt, collidedCnt, legacyCnt int
	var collidedID int64
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE id=1 AND entity_type='epic' AND content='epic owner'`).Scan(&epicCnt))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='already copied'`).Scan(&dupCnt))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE content='colliding id uncopied'`).Scan(&collidedCnt))
	require.NoError(t, sqlDB.QueryRow(`SELECT id FROM entity_notes WHERE content='colliding id uncopied'`).Scan(&collidedID))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='task_notes'`).Scan(&legacyCnt))
	assert.Equal(t, 1, epicCnt)
	assert.Equal(t, 1, dupCnt)
	assert.Equal(t, 1, collidedCnt)
	assert.Greater(t, collidedID, int64(2))
	assert.Equal(t, 0, legacyCnt)
}
