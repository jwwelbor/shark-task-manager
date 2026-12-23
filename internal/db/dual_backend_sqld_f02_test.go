//go:build sqld

package db

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedInterveningLegacyTHFixture seeds an already-v37 sqld database with the
// intervening legacy task_history fixture shared with
// TestTC001_I01_F02AlreadyV37Reconciliation: NULL old_status, close 2s
// repeated transitions, orphan task_id absent from tasks, duplicate
// multiplicity, and dual-write CURRENT_TIMESTAMP vs dbconn.FormatTime with
// blank UpdateStatusIfCurrentTx metadata.
//
// Returns the taskID; expects exactly 4 unmatched rows before reconciliation
// and 8 total task entity_history rows after reconciliation.
func seedInterveningLegacyTHFixture(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()

	seedEH(t, sqlDB, taskID, []ehSeed{
		// Close repeated transitions within 2s (00:00:01 review->development missing in entity_history).
		{fromStatus: ns("review"), toStatus: "development", changedBy: "dev", notes: "first", changedAt: "2026-12-22 00:00:00"},
		{fromStatus: ns("development"), toStatus: "review", changedBy: "dev", notes: "back", changedAt: "2026-12-22 00:00:01"},
		// Exact duplicate multiplicity (1 existing vs 2 identical task_history rows).
		{fromStatus: ns("development"), toStatus: "review", changedBy: "dev", notes: "dup", changedAt: "2026-12-22 02:00:00"},
		// Dual-write pair with rich entity_history metadata and subsecond offset timestamp.
		{fromStatus: ns("todo"), toStatus: "ready_for_review", changedBy: "qa", notes: "rich", forced: 1, rejectionReason: ns("check"), changedAt: "2026-12-22 00:00:06.001+00:00"},
	})

	seedTH(t, sqlDB, taskID, []thSeed{
		// 1. NULL old_status creation row missing from entity_history.
		{newStatus: "todo", agent: "legacy", notes: "created", forced: ni(0), timestamp: "2026-12-22 01:00:00"},
		// 2. Close repeated transitions within 2s (3rd row missing from entity_history).
		{oldStatus: ns("review"), newStatus: "development", agent: "dev", notes: "first", forced: ni(0), timestamp: "2026-12-22 00:00:00"},
		{oldStatus: ns("development"), newStatus: "review", agent: "dev", notes: "back", forced: ni(0), timestamp: "2026-12-22 00:00:01"},
		{oldStatus: ns("review"), newStatus: "development", agent: "dev", notes: "missing", forced: ni(0), rejectionReason: ns("rework"), timestamp: "2026-12-22 00:00:01"},
		// 3. Exact duplicate multiplicity (2 identical task_history rows).
		{oldStatus: ns("development"), newStatus: "review", agent: "dev", notes: "dup", forced: ni(0), timestamp: "2026-12-22 02:00:00"},
		{oldStatus: ns("development"), newStatus: "review", agent: "dev", notes: "dup", forced: ni(0), timestamp: "2026-12-22 02:00:00"},
		// 4. Dual-write blank UpdateStatusIfCurrentTx metadata.
		{oldStatus: ns("todo"), newStatus: "ready_for_review", agent: "", notes: "", forced: ni(0), timestamp: "2026-12-22 00:00:05"},
		// 5. Orphan task_id absent from tasks.
		{taskID: 99999, oldStatus: ns("todo"), newStatus: "blocked", agent: "legacy-bot", notes: "orphan row", forced: ni(0), timestamp: "2026-12-22 03:00:00", orphan: true},
	})
}

func assertSQLDInterveningReconciled(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
	assert.Equal(t, 8, countEntityHistoryTasks(t, sqlDB))

	checks := []struct {
		label string
		query string
		want  int
	}{
		{"null_old_status", `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status IS NULL AND to_status='todo'`, 1},
		{"close_repeat_missing", `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='review' AND to_status='development' AND changed_at='2026-12-22 00:00:01' AND rejection_reason='rework'`, 1},
		{"duplicate_multiplicity", `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='development' AND to_status='review' AND changed_at='2026-12-22 02:00:00'`, 2},
		{"dual_write_single_logical_row", `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status='ready_for_review'`, 1},
		{"dual_write_rich_metadata_kept", `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status='ready_for_review' AND changed_by='qa' AND notes='rich' AND forced=1 AND rejection_reason='check'`, 1},
	}
	for _, c := range checks {
		var got int
		require.NoError(t, sqlDB.QueryRow(c.query, taskID).Scan(&got), c.label)
		assert.Equal(t, c.want, got, c.label)
	}

	var orphanCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=99999 AND from_status='todo' AND to_status='blocked'`).Scan(&orphanCount))
	assert.Equal(t, 1, orphanCount, "orphan_task_id")
}

// TestSQLD_TC_F02_010_AlreadyV37ReconcileSkipMigrationsFalse exercises the
// ApplySchemaAndMigrations seam (dbinit.Init with skip_migrations: false)
// against live ephemeral sqld 0.24.32 with zero t.Skip bypasses.
func TestSQLD_TC_F02_010_AlreadyV37ReconcileSkipMigrationsFalse(t *testing.T) {
	sqlDB, taskID := openFreshV37SQLD(t)
	seedInterveningLegacyTHFixture(t, sqlDB, taskID)

	// Counterfactual: before ApplySchemaAndMigrations runs, the already-v37 DB
	// has 4 unmatched rows and parity verification fails (skipping
	// reconcileTaskHistoryIfNeeded leaves drift behind).
	assert.Equal(t, int64(4), countUnmatchedTH(t, sqlDB))
	state, missingTable, err := inspectSchemaHealth(sqlDB)
	require.NoError(t, err)
	assert.False(t, missingTable)
	assert.True(t, state.unmigratedTaskHistory)
	checkTx, err := sqlDB.Begin()
	require.NoError(t, err)
	require.Error(t, verifyTaskHistoryParityTx(checkTx), "without reconciliation, parity verification must fail on already-v37 sqld drift")
	require.NoError(t, checkTx.Rollback())

	// Reconcile via ApplySchemaAndMigrations (skip_migrations: false path).
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	assertSQLDInterveningReconciled(t, sqlDB, taskID)

	// Second run must be idempotent (0 duplicates inserted).
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	assertSQLDInterveningReconciled(t, sqlDB, taskID)
}

// TestSQLD_TC_F02_011_AlreadyV37ReconcileSkipMigrationsTrue exercises the
// ApplySchemaIfNeeded seam (dbinit.Init with skip_migrations: true) against
// live ephemeral sqld 0.24.32 with zero t.Skip bypasses.
func TestSQLD_TC_F02_011_AlreadyV37ReconcileSkipMigrationsTrue(t *testing.T) {
	sqlDB, taskID := openFreshV37SQLD(t)
	seedInterveningLegacyTHFixture(t, sqlDB, taskID)

	// Counterfactual: verify fast-path detection relies on unmigrated_task_history;
	// clearing that detector arm reports healthy (needsRepair == false) and would
	// skip reconciliation, leaving 4 unmatched rows on the already-v37 sqld DB.
	assert.Equal(t, int64(4), countUnmatchedTH(t, sqlDB))
	state, missingTable, err := inspectSchemaHealth(sqlDB)
	require.NoError(t, err)
	assert.False(t, missingTable)
	assert.True(t, state.needsRepair())
	withoutDetector := state
	withoutDetector.unmigratedTaskHistory = false
	assert.False(t, withoutDetector.needsRepair(), "removing unmigrated_task_history detector arm must miss drift")

	// Reconcile via ApplySchemaIfNeeded (skip_migrations: true path).
	applied, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.True(t, applied)
	assertSQLDInterveningReconciled(t, sqlDB, taskID)

	// Second run must report healthy (applied == false) with 0 duplicates.
	appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.False(t, appliedAgain)
	assertSQLDInterveningReconciled(t, sqlDB, taskID)
}
