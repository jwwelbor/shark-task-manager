package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/searchindex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkR4DualWriteTail(t *testing.T, sqlDB *sql.DB, taskID int64, fast bool) {
	t.Helper()
	_, err := sqlDB.Exec(`UPDATE tasks SET status='review' WHERE id=?`, taskID)
	require.NoError(t, err)
	seedTH(t, sqlDB, taskID, []thSeed{
		{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
		{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
	})
	seedEH(t, sqlDB, taskID, []ehSeed{
		{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01+00:00"},
	})

	before := countUnmatchedTH(t, sqlDB)
	if fast {
		applied, aErr := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, aErr)
		require.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	}
	var dupLatest int
	var latestStatus string
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='development' AND to_status='review'`, taskID).Scan(&dupLatest))
	require.NoError(t, sqlDB.QueryRow(`SELECT to_status FROM entity_history WHERE entity_type='task' AND entity_id=? ORDER BY id DESC LIMIT 1`, taskID).Scan(&latestStatus))
	retry, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)

	assert.Equal(t, int64(1), before)
	assert.Equal(t, 1, dupLatest)
	assert.Equal(t, 2, countEntityHistoryTasks(t, sqlDB))
	assert.Equal(t, "review", latestStatus)
	assert.Zero(t, retry)
}

func TestUATGuard_R4_F1_DualWriteTailAndCrossMSOrder(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "Always"
		if fast {
			name = "IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB, taskID := openReconcileTestDB(t)
			checkR4DualWriteTail(t, sqlDB, taskID, fast)
		})
	}
	t.Run("cross_ms_backfill_preserves_latest_status_by_id", func(t *testing.T) {
		sqlDB, taskID := openReconcileTestDB(t)
		_, err := sqlDB.Exec(`UPDATE tasks SET status='review' WHERE id=?`, taskID)
		require.NoError(t, err)
		seedEH(t, sqlDB, taskID, []ehSeed{
			{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.500+00:00"},
		})
		seedTH(t, sqlDB, taskID, []thSeed{
			{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
			{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
		})
		inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Equal(t, int64(1), inserted)
		var latest string
		require.NoError(t, sqlDB.QueryRow(`SELECT to_status FROM entity_history WHERE entity_type='task' AND entity_id=? ORDER BY id DESC LIMIT 1`, taskID).Scan(&latest))
		assert.Equal(t, "review", latest)
		retry, err := BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Zero(t, retry)
	})
	t.Run("reverse_mixed_precision_dual_write_then_truncated_th_preserves_latest_status", checkR4ReverseMixedPrecisionOrder)
}

func checkR4ReverseMixedPrecisionOrder(t *testing.T) {
	t.Helper()
	sqlDB, taskID := openReconcileTestDB(t)
	_, err := sqlDB.Exec(`UPDATE tasks SET status='development' WHERE id=?`, taskID)
	require.NoError(t, err)
	seedEH(t, sqlDB, taskID, []ehSeed{
		{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.500+00:00"},
	})
	seedTH(t, sqlDB, taskID, []thSeed{
		{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
		{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
	})
	inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(1), inserted)
	var latest string
	require.NoError(t, sqlDB.QueryRow(`SELECT to_status FROM entity_history WHERE entity_type='task' AND entity_id=? ORDER BY id DESC LIMIT 1`, taskID).Scan(&latest))
	assert.Equal(t, "development", latest)
	retry, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Zero(t, retry)
}

func checkR4SilentBackfill(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`CREATE TRIGGER uat_ignore_history BEFORE INSERT ON entity_history WHEN NEW.entity_type='task' BEGIN SELECT RAISE(IGNORE); END`)
	require.NoError(t, err)

	err = ApplySchemaAndMigrations(sqlDB)
	require.Error(t, err)
	var v int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v))
	assert.Equal(t, 36, v)
	assert.Greater(t, countUnmatchedTH(t, sqlDB), int64(0))

	_, err = sqlDB.Exec(`DROP TRIGGER uat_ignore_history`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v))
	assert.Equal(t, 37, v)
	assert.Zero(t, countUnmatchedTH(t, sqlDB))
}

func TestUATGuard_R4_F5_SilentBackfillAndWarmRepairFK(t *testing.T) {
	t.Run("v36_upgrade_fails_closed_on_silent_insert_ignore", func(t *testing.T) {
		checkR4SilentBackfill(t, openRawTempSQLite(t))
	})
	t.Run("exported_backfill_fails_closed_on_silent_insert_ignore", func(t *testing.T) {
		sqlDB, taskID := openReconcileTestDB(t)
		seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 00:00:01"}})
		_, err := sqlDB.Exec(`CREATE TRIGGER uat_ignore_eh BEFORE INSERT ON entity_history WHEN NEW.entity_type='task' BEGIN SELECT RAISE(IGNORE); END`)
		require.NoError(t, err)
		n, err := BackfillTaskHistoryToEntityHistory(sqlDB)
		require.Error(t, err)
		assert.Zero(t, n)
	})
	t.Run("warm_structural_repair_rejects_fk_violations", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		_, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'e', 'active', 'medium')`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`PRAGMA foreign_keys = OFF`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`INSERT INTO change_cards (key, title, epic_id) VALUES ('CC-1', 'c', 999)`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`PRAGMA foreign_keys = ON`)
		require.NoError(t, err)
		_, err = sqlDB.Exec(`DROP VIEW viewer_task_relationships`)
		require.NoError(t, err)
		applied, err := ApplySchemaIfNeeded(sqlDB)
		require.Error(t, err)
		assert.False(t, applied)
		assert.Contains(t, err.Error(), "foreign_key_check")
	})
}

func checkR4AliasClaimCanonicalizationAndSiblings(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	res, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority, slug) VALUES ('E09', 'Epic 9', 'active', 'medium', 'nine')`)
	require.NoError(t, err)
	e9ID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = sqlDB.Exec(`INSERT INTO epics (key, title, status, priority, slug) VALUES ('E10', 'Epic 10', 'active', 'medium', 'ten')`)
	require.NoError(t, err)
	e10ID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO features (epic_id, key, title, status, slug) VALUES (?, 'E09-F09', 'F9a', 'active', 'alpha'), (?, 'E10-F09', 'F9b', 'active', 'beta')`, e9ID, e10ID)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO change_cards (key, title, status, slug) VALUES ('CC-009', 'CC9', 'proposed', 'nine')`)
	require.NoError(t, err)
	// Duplicate aliases for CC-009 (newer heartbeat wins) + ambiguous F09.
	_, err = sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, last_heartbeat) VALUES ('change', 'C9', 'old', 's1', '2026-01-01 00:00:00')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, last_heartbeat) VALUES ('change', 'CC009', 'new', 's2', '2026-01-02 00:00:00')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id) VALUES ('feature', 'F09', 'amb', 's3')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO work_sessions (entity_type, entity_key, started_at) VALUES ('change', 'C9', '2026-01-01 00:00:00')`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var ccKey, ccSession string
	require.NoError(t, sqlDB.QueryRow(`SELECT entity_key, session_id FROM entity_claims WHERE entity_type='change' AND session_id IN ('s1','s2')`).Scan(&ccKey, &ccSession))
	assert.Equal(t, "CC-009", ccKey)
	assert.Equal(t, "s2", ccSession)
	var ccCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE entity_type='change' AND entity_key='CC-009'`).Scan(&ccCount))
	assert.Equal(t, 1, ccCount)
	var wsKey string
	require.NoError(t, sqlDB.QueryRow(`SELECT entity_key FROM work_sessions WHERE entity_type='change' AND started_at='2026-01-01 00:00:00'`).Scan(&wsKey))
	assert.Equal(t, "CC-009", wsKey)

	// Deleting E09-F09 must NOT delete ambiguous F09 while E10-F09 still exists.
	_, err = sqlDB.Exec(`DELETE FROM features WHERE key='E09-F09'`)
	require.NoError(t, err)
	var ambCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE entity_type='feature' AND entity_key='F09'`).Scan(&ambCount))
	assert.Equal(t, 1, ambCount)
	// Once E10-F09 (the last F09 sibling) is deleted, unambiguous F09 cascades.
	_, err = sqlDB.Exec(`DELETE FROM features WHERE key='E10-F09'`)
	require.NoError(t, err)
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE entity_type='feature' AND entity_key='F09'`).Scan(&ambCount))
	assert.Zero(t, ambCount)
}

func TestUATGuard_R4_F2_ClaimAliasDedupAndAmbiguousSiblingGuard(t *testing.T) {
	checkR4AliasClaimCanonicalizationAndSiblings(t, openRawTempSQLite(t))
}

func checkR4LegacyFTSAtomicity(t *testing.T, fast bool) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "v29.db")
	d := openRawTempSQLiteAtPath(t, dbPath)
	require.NoError(t, createLegacyPreQuestionBaseSchema(d))
	require.NoError(t, runVersionedMigrationsUpTo(d, 0, 29))
	require.NoError(t, setSchemaVersion(d, 29))
	_, err := d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'unforgettable', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = d.Exec(searchindex.CreateTableSQL())
	require.NoError(t, err)
	_, err = d.Exec(searchindex.RebuildSQL())
	require.NoError(t, err)
	var before int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_search_fts`).Scan(&before))
	require.Positive(t, before)
	require.NoError(t, d.Close())

	faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
		if strings.HasPrefix(q, "INSERT INTO entity_search_fts (") {
			return context.DeadlineExceeded
		}
		return nil
	})
	if fast {
		applied, aErr := ApplySchemaIfNeeded(faultDB)
		assert.False(t, applied)
		require.Error(t, aErr)
	} else {
		require.Error(t, ApplySchemaAndMigrations(faultDB))
	}
	var after int
	require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM entity_search_fts`).Scan(&after))
	assert.Equal(t, before, after)
}

func checkR4QuestionDraftAtomicity(t *testing.T) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "v30.db")
	d := openRawTempSQLiteAtPath(t, dbPath)
	require.NoError(t, createLegacyPreQuestionBaseSchema(d))
	require.NoError(t, runVersionedMigrationsUpTo(d, 0, 30))
	require.NoError(t, setSchemaVersion(d, 30))
	stateJSON := `{"question_state":{"resolution_owner":"owner","responders":[{"identity":"r1","status":"pending"}]}}`
	_, err := d.Exec(`INSERT INTO questions (key, title, status, summary, requester, context_data) VALUES ('Q001','q1','draft','s','r',?), ('Q002','q2','draft','s','r',?)`, stateJSON, stateJSON)
	require.NoError(t, err)
	require.NoError(t, d.Close())

	updates := 0
	faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
		if strings.Contains(q, "UPDATE questions SET status = 'open'") {
			updates++
			if updates == 2 {
				return context.DeadlineExceeded
			}
		}
		return nil
	})
	require.Error(t, ApplySchemaAndMigrations(faultDB))
	var drafts int
	require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM questions WHERE status='draft'`).Scan(&drafts))
	assert.Equal(t, 2, drafts)
}

func TestUATGuard_R4_F3_LegacyFTSAndSiblingTxAtomicity(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "Always"
		if fast {
			name = "IfNeeded"
		}
		t.Run("fts_"+name, func(t *testing.T) {
			checkR4LegacyFTSAtomicity(t, fast)
		})
	}
	t.Run("v31_question_draft_conversion_atomic", checkR4QuestionDraftAtomicity)
}

func TestUATGuard_R4_F4_SprintOrderRetryAndMaterializedBackfill(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v21.db")
	d := openRawTempSQLiteAtPath(t, dbPath)
	require.NoError(t, createLegacyPreQuestionBaseSchema(d))
	require.NoError(t, runVersionedMigrationsUpTo(d, 0, 21))
	require.NoError(t, setSchemaVersion(d, 21))
	for _, q := range []string{
		`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'e', 'active', 'medium')`,
		`INSERT INTO features (epic_id, key, title, status) VALUES (1, 'E01-F01', 'f', 'active')`,
		`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, 'T-E01-F01-001', 't1', 'development'), (1, 'T-E01-F01-002', 't2', 'development'), (1, 'T-E01-F01-003', 't3', 'development')`,
		`INSERT INTO sprints (key, name, status, start_date, end_date) VALUES ('S001', 's1', 'active', '2026-01-01', '2026-01-15'), ('S002', 's2', 'completed', '2025-12-01', '2025-12-15')`,
		`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (1, 'task', 1, '2026-01-01 00:00:02'), (1, 'task', 2, '2026-01-01 00:00:01'), (2, 'task', 3, '2025-12-01 00:00:01')`,
	} {
		_, err := d.Exec(q)
		require.NoError(t, err)
	}
	require.NoError(t, d.Close())

	inject := true
	faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
		if inject && strings.Contains(q, "UPDATE sprint_assignments") && strings.Contains(q, "SET sprint_order") {
			return context.DeadlineExceeded
		}
		return nil
	})
	require.Error(t, ApplySchemaAndMigrations(faultDB))
	exists, err := columnExists(faultDB, "sprint_assignments", "sprint_order")
	require.NoError(t, err)
	assert.False(t, exists, "atomic v22 failure must roll back ALTER TABLE ADD COLUMN")

	// Simulate pre-existing partially populated column left by an older interrupted binary.
	inject = false
	_, err = faultDB.Exec(`ALTER TABLE sprint_assignments ADD COLUMN sprint_order INTEGER`)
	require.NoError(t, err)
	_, err = faultDB.Exec(`UPDATE sprint_assignments SET sprint_order = 5 WHERE entity_id = 2`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(faultDB))

	var ord1, ord2 int
	var ord3 sql.NullInt64
	require.NoError(t, faultDB.QueryRow(`SELECT sprint_order FROM sprint_assignments WHERE entity_id=1`).Scan(&ord1))
	require.NoError(t, faultDB.QueryRow(`SELECT sprint_order FROM sprint_assignments WHERE entity_id=2`).Scan(&ord2))
	require.NoError(t, faultDB.QueryRow(`SELECT sprint_order FROM sprint_assignments WHERE entity_id=3`).Scan(&ord3))
	assert.Equal(t, 5, ord2, "existing explicit sprint_order must be preserved")
	assert.Equal(t, 6, ord1, "NULL active row must backfill after MAX(existing)=5")
	assert.False(t, ord3.Valid, "completed sprint row must remain NULL")
}

func TestCRGuard_R6_MixedHeartbeatOrderAndChangeSibling(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`INSERT INTO change_cards (key, title, status, slug) VALUES ('CC-001', 'alpha', 'proposed', 'alpha'), ('CC-1', 'legacy', 'proposed', 'legacy')`)
	require.NoError(t, err)
	// Older RFC3339 ('T') must lose to newer SQLite CURRENT_TIMESTAMP (' ').
	_, err = sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, claimed_at, last_heartbeat) VALUES ('change', 'C1', 'old', 's-old-t', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, claimed_at, last_heartbeat) VALUES ('change', 'CC-001', 'new', 's-new-sp', '2026-01-01 00:05:00', '2026-01-01 00:05:00')`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))

	var winner string
	require.NoError(t, sqlDB.QueryRow(`SELECT session_id FROM entity_claims WHERE entity_type='change' AND entity_key='CC-001'`).Scan(&winner))
	assert.Equal(t, "s-new-sp", winner)

	// Re-insert distinct claim on legacy sibling CC-1; deleting CC-001 must not delete CC-1.
	_, err = sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id) VALUES ('change', 'CC-1', 'leg', 's-leg')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DELETE FROM change_cards WHERE key='CC-001'`)
	require.NoError(t, err)
	var cc001Count, cc1Count int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE entity_type='change' AND entity_key='CC-001'`).Scan(&cc001Count))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE entity_type='change' AND entity_key='CC-1'`).Scan(&cc1Count))
	assert.Zero(t, cc001Count)
	assert.Equal(t, 1, cc1Count)
}

func TestCRGuard_R6_V12PartialHistoryAndV8SavepointRollbackError(t *testing.T) {
	t.Run("v12_old_doc_tables_zero_reconciles_partial_task_history", func(t *testing.T) {
		d := openRawTempSQLite(t)
		require.NoError(t, createLegacyPreQuestionBaseSchema(d))
		require.NoError(t, runVersionedMigrationsUpTo(d, 0, 11))
		_, err := d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'e', 'active', 'medium')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (1, 'E01-F01', 'f', 'active')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, 'T-E01-F01-001', 't', 'development')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, timestamp) VALUES (1, 'todo', 'development', 'dev', 'n1', '2026-01-01 00:00:01'), (1, 'development', 'review', 'dev', 'n2', '2026-01-01 00:00:02')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, changed_at) VALUES ('task', 1, 'todo', 'development', 'dev', 'n1', '2026-01-01 00:00:01')`)
		require.NoError(t, err)
		require.NoError(t, runVersionedMigrationsUpTo(d, 11, 12))
		var count int
		require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task'`).Scan(&count))
		assert.Equal(t, 2, count)
	})
	t.Run("v8_savepoint_rollback_failure_returns_error", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "v7.db")
		d := openRawTempSQLiteAtPath(t, dbPath)
		require.NoError(t, createLegacyPreQuestionBaseSchema(d))
		require.NoError(t, runVersionedMigrationsUpTo(d, 0, 7))
		require.NoError(t, setSchemaVersion(d, 7))
		_, err := d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'e', 'active', 'medium')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (1, 'E01-F01', 'f', 'active')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, 'T-E01-F01-001', 't', 'development')`)
		require.NoError(t, err)
		_, err = d.Exec(`CREATE TABLE task_notes (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL, created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT)`)
		require.NoError(t, err)
		require.NoError(t, d.Close())

		faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
			if strings.Contains(q, "ROLLBACK TO SAVEPOINT probe_task_notes_rejection") {
				return context.DeadlineExceeded
			}
			return nil
		})
		err = runVersionedMigrationsUpTo(faultDB, 7, 8)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rollback task_notes rejection savepoint")
		var rows int
		require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM task_notes`).Scan(&rows))
		assert.Zero(t, rows)
	})
}
