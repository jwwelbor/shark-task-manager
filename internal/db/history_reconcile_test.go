package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type thSeed struct {
	taskID          int64
	oldStatus       sql.NullString
	newStatus       string
	agent           string
	notes           string
	forced          sql.NullInt64
	rejectionReason sql.NullString
	timestamp       string
	orphan          bool
}

type ehSeed struct {
	entityID        int64
	fromStatus      sql.NullString
	toStatus        string
	changedBy       string
	notes           string
	forced          int
	rejectionReason sql.NullString
	changedAt       string
}

type reconcileCase struct {
	name          string
	taskStatus    string
	th            []thSeed
	eh            []ehSeed
	wantUnmatched int64
	wantTotalEH   int
	verify        func(t *testing.T, sqlDB *sql.DB, taskID int64)
}

func ns(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }
func ni(v int64) sql.NullInt64   { return sql.NullInt64{Int64: v, Valid: true} }

func openReconcileTestDB(t *testing.T) (*sql.DB, int64) {
	t.Helper()
	sqlDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "reconcile.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	res, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature', 'active')`, epicID)
	require.NoError(t, err)
	featureID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-001', 'Task', 'development')`, featureID)
	require.NoError(t, err)
	taskID, err := res.LastInsertId()
	require.NoError(t, err)
	return sqlDB, taskID
}

func seedTH(t *testing.T, sqlDB *sql.DB, defaultTaskID int64, rows []thSeed) {
	t.Helper()
	for _, r := range rows {
		tid := r.taskID
		if tid == 0 {
			tid = defaultTaskID
		}
		if r.orphan {
			seedOrphanTH(t, sqlDB, tid, r)
			continue
		}
		_, err := sqlDB.Exec(
			`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			tid, r.oldStatus, r.newStatus, r.agent, r.notes, r.forced, r.rejectionReason, r.timestamp,
		)
		require.NoError(t, err)
	}
}

func seedOrphanTH(t *testing.T, sqlDB *sql.DB, tid int64, r thSeed) {
	t.Helper()
	conn, err := sqlDB.Conn(context.Background())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)
	defer func() {
		_, reEnableErr := conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
		require.NoError(t, reEnableErr)
	}()

	_, err = conn.ExecContext(
		context.Background(),
		`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		tid, r.oldStatus, r.newStatus, r.agent, r.notes, r.forced, r.rejectionReason, r.timestamp,
	)
	require.NoError(t, err)
}

func seedEH(t *testing.T, sqlDB *sql.DB, defaultEntityID int64, rows []ehSeed) {
	t.Helper()
	for _, r := range rows {
		eid := r.entityID
		if eid == 0 {
			eid = defaultEntityID
		}
		_, err := sqlDB.Exec(
			`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at)
			 VALUES ('task', ?, ?, ?, ?, ?, ?, ?, ?)`,
			eid, r.fromStatus, r.toStatus, r.changedBy, r.notes, r.forced, r.rejectionReason, r.changedAt,
		)
		require.NoError(t, err)
	}
}

func countUnmatchedTH(t *testing.T, sqlDB *sql.DB) int64 {
	t.Helper()
	var count int64
	err := sqlDB.QueryRow(`SELECT COUNT(*) FROM (` + UnmatchedTaskHistoryQuery + `)`).Scan(&count)
	require.NoError(t, err)
	return count
}

func countEntityHistoryTasks(t *testing.T, sqlDB *sql.DB) int {
	t.Helper()
	var count int
	err := sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task'`).Scan(&count)
	require.NoError(t, err)
	return count
}

func tc007TransitionCases() []reconcileCase {
	return []reconcileCase{
		{
			name: "case1_close_repeated_exact_timestamps",
			th: []thSeed{
				{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:00"},
				{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
				{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
			},
			eh: []ehSeed{
				{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:00"},
				{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01"},
			},
			wantUnmatched: 1, wantTotalEH: 3,
		},
		{
			name: "case2_close_repeated_formatted_subsecond",
			th: []thSeed{
				{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:00"},
				{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 00:00:01"},
				{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
			},
			eh: []ehSeed{
				{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:00.100+00:00"},
				{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.100+00:00"},
			},
			wantUnmatched: 1, wantTotalEH: 3,
		},
		{
			name: "case4_same_second_rapid_cycle_tail_guard", taskStatus: "development",
			th: []thSeed{
				{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
			},
			eh: []ehSeed{
				{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:01.100+00:00"},
				{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.200+00:00"},
			},
			wantUnmatched: 1, wantTotalEH: 3,
		},
		{
			name: "earlier_eh_row_skipped_by_datetime_advance",
			th: []thSeed{
				{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:05"},
			},
			eh: []ehSeed{
				{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:00"},
				{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:05.100+00:00"},
			},
			wantUnmatched: 0, wantTotalEH: 2,
		},
	}
}

func bvaDualWriteCase(name, thTS, ehTS string, wantUnmatched int64, wantTotal int) reconcileCase {
	return reconcileCase{
		name: name,
		th: []thSeed{
			{oldStatus: ns("todo"), newStatus: "in_progress", agent: "", notes: "", forced: ni(0), timestamp: thTS},
		},
		eh: []ehSeed{
			{fromStatus: ns("todo"), toStatus: "in_progress", changedBy: "dev", notes: "done", forced: 1, rejectionReason: ns("check"), changedAt: ehTS},
		},
		wantUnmatched: wantUnmatched, wantTotalEH: wantTotal,
	}
}

func tc007BVAWindowCases() []reconcileCase {
	return []reconcileCase{
		bvaDualWriteCase("case3_bva_0_0s_exact", "2026-12-22 00:00:00", "2026-12-22 00:00:00", 0, 1),
		bvaDualWriteCase("case3_bva_plus_0_123456789s", "2026-12-22 00:00:00", "2026-12-22 00:00:00.123456789+00:00", 0, 1),
		bvaDualWriteCase("case3_bva_cross_second_plus_1_001s", "2026-12-22 00:00:05", "2026-12-22 00:00:06.001+00:00", 0, 1),
		bvaDualWriteCase("case3_bva_2_0s_boundary", "2026-12-22 12:15:00", "2026-12-22 12:15:02+00:00", 0, 1),
		bvaDualWriteCase("case3_bva_2_05s_epsilon", "2026-12-22 12:15:00", "2026-12-22 12:15:02.050+00:00", 0, 1),
		bvaDualWriteCase("case3_bva_2_06s_outside", "2026-12-22 12:15:00", "2026-12-22 12:15:02.060+00:00", 1, 2),
		bvaDualWriteCase("case3_bva_minus_0_100s_backward", "2026-12-22 12:15:01.000+00:00", "2026-12-22 12:15:00.900+00:00", 1, 2),
	}
}

func verifyAuditMetadata(t *testing.T, sqlDB *sql.DB, _ int64) {
	t.Helper()
	var by, notes, reason, changedAt string
	var forced int
	err := sqlDB.QueryRow(
		`SELECT changed_by, notes, forced, rejection_reason, CAST(changed_at AS TEXT) FROM entity_history WHERE entity_type = 'task'`,
	).Scan(&by, &notes, &forced, &reason, &changedAt)
	require.NoError(t, err)
	assert.Equal(t, "qa", by)
	assert.Equal(t, "rework", notes)
	assert.Equal(t, 0, forced)
	assert.Equal(t, "missing test", reason)
	assert.Equal(t, "2026-12-22 01:02:03", changedAt)
}

func tc007EdgeCases() []reconcileCase {
	return []reconcileCase{
		{
			name:          "case5_orphan_task_id",
			th:            []thSeed{{taskID: 99999, oldStatus: ns("todo"), newStatus: "done", timestamp: "2026-12-22 01:00:00", orphan: true}},
			wantUnmatched: 1, wantTotalEH: 1,
		},
		{
			name:          "case6a_null_old_status_matches_empty",
			th:            []thSeed{{newStatus: "todo", timestamp: "2026-12-22 01:00:00"}},
			eh:            []ehSeed{{fromStatus: ns(""), toStatus: "todo", changedAt: "2026-12-22 01:00:00"}},
			wantUnmatched: 0, wantTotalEH: 1,
		},
		{
			name:          "case6b_null_old_status_preserved_on_insert",
			th:            []thSeed{{newStatus: "todo", timestamp: "2026-12-22 01:00:00"}},
			wantUnmatched: 1, wantTotalEH: 1,
			verify: func(t *testing.T, sqlDB *sql.DB, _ int64) {
				var from sql.NullString
				require.NoError(t, sqlDB.QueryRow(`SELECT from_status FROM entity_history WHERE entity_type = 'task'`).Scan(&from))
				assert.False(t, from.Valid, "NULL old_status must remain NULL in entity_history.from_status")
			},
		},
		{
			name: "case7_duplicate_multiplicity",
			th: []thSeed{
				{oldStatus: ns("todo"), newStatus: "done", timestamp: "2026-12-22 01:00:00"},
				{oldStatus: ns("todo"), newStatus: "done", timestamp: "2026-12-22 01:00:00"},
			},
			eh:            []ehSeed{{fromStatus: ns("todo"), toStatus: "done", changedAt: "2026-12-22 01:00:00"}},
			wantUnmatched: 1, wantTotalEH: 2,
		},
		{
			name: "case8_audit_metadata_preservation",
			th: []thSeed{
				{oldStatus: ns("in_review"), newStatus: "in_development", agent: "qa", notes: "rework", rejectionReason: ns("missing test"), timestamp: "2026-12-22 01:02:03"},
			},
			wantUnmatched: 1, wantTotalEH: 1,
			verify: verifyAuditMetadata,
		},
		{
			name: "case9_same_second_subsecond_skip_uses_julianday",
			th:   []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 12:15:01.500+00:00"}},
			eh: []ehSeed{
				{fromStatus: ns("todo"), toStatus: "development", changedAt: "2026-12-22 12:15:01.100+00:00"},
				{fromStatus: ns("todo"), toStatus: "development", changedAt: "2026-12-22 12:15:01.600+00:00"},
			},
			wantUnmatched: 0, wantTotalEH: 2,
		},
	}
}

func TestTC007_UnmatchedTaskHistoryQuery_CounterexampleMatrix(t *testing.T) {
	cases := append(tc007TransitionCases(), tc007BVAWindowCases()...)
	cases = append(cases, tc007EdgeCases()...)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sqlDB, taskID := openReconcileTestDB(t)
			if tc.taskStatus != "" {
				_, err := sqlDB.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, tc.taskStatus, taskID)
				require.NoError(t, err)
			}
			seedEH(t, sqlDB, taskID, tc.eh)
			seedTH(t, sqlDB, taskID, tc.th)

			assert.Equal(t, tc.wantUnmatched, countUnmatchedTH(t, sqlDB), "CTE count mismatch")
			needed, err := hasUnmatchedTaskHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnmatched > 0, needed, "hasUnmatchedTaskHistory mismatch")

			inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnmatched, inserted, "inserted count mismatch")
			assert.Equal(t, tc.wantTotalEH, countEntityHistoryTasks(t, sqlDB), "total entity_history rows mismatch")
			assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB), "post-repair parity must be 0")

			retryInserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, int64(0), retryInserted, "second backfill must insert 0 rows")

			if tc.verify != nil {
				tc.verify(t, sqlDB, taskID)
			}
		})
	}
}

func TestTC007_BackfillIdempotenceAndTxHelpers(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)

	inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(0), inserted)

	seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 02:00:00"}})
	inserted, err = BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(1), inserted)

	inserted, err = BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(0), inserted)

	seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 02:05:00"}})
	tx, err := sqlDB.Begin()
	require.NoError(t, err)
	inserted, err = backfillTaskHistoryToEntityHistoryTx(tx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), inserted)
	require.NoError(t, tx.Rollback())
	assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB), "rollback must discard backfilled row")

	_, err = backfillTaskHistoryToEntityHistoryTx(nil)
	require.Error(t, err)
	_, err = BackfillTaskHistoryToEntityHistory(nil)
	require.Error(t, err)

	require.NoError(t, sqlDB.Close())
	_, err = BackfillTaskHistoryToEntityHistory(sqlDB)
	require.Error(t, err)
	_, err = hasUnmatchedTaskHistory(sqlDB)
	require.Error(t, err, "a failed parity check must not read as success")
}

func seedScaleFixture(t *testing.T, sqlDB *sql.DB, featureID int64) {
	t.Helper()
	tx, err := sqlDB.Begin()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 500; i++ {
		res, execErr := tx.Exec(
			`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, ?, ?, 'development')`,
			featureID, "T-SCALE-"+time.Duration(i).String(), "Scale Task",
		)
		require.NoError(t, execErr)
		tid, idErr := res.LastInsertId()
		require.NoError(t, idErr)
		insertTaskScaleHistory(t, tx, tid, base, i < 50)
	}
	require.NoError(t, tx.Commit())
}

func insertTaskScaleHistory(t *testing.T, tx *sql.Tx, tid int64, base time.Time, addUnmatched bool) {
	t.Helper()
	for j := 0; j < 10; j++ {
		ts := base.Add(time.Duration(j*10) * time.Second).Format("2006-01-02 15:04:05")
		ehTS := base.Add(time.Duration(j*10)*time.Second + 150*time.Millisecond).Format("2006-01-02 15:04:05.000+00:00")
		_, err := tx.Exec(
			`INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (?, 'todo', 'development', ?)`,
			tid, ts,
		)
		require.NoError(t, err)
		if addUnmatched && j == 9 {
			continue
		}
		_, err = tx.Exec(
			`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'todo', 'development', ?)`,
			tid, ehTS,
		)
		require.NoError(t, err)
	}
	if addUnmatched {
		extraEH := base.Add(200 * time.Second).Format("2006-01-02 15:04:05.000+00:00")
		_, err := tx.Exec(
			`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'development', 'review', ?)`,
			tid, extraEH,
		)
		require.NoError(t, err)
	}
}

func TestTC013_UnmatchedTaskHistoryQuery_QueryPlanAndLatency(t *testing.T) {
	sqlDB, _ := openReconcileTestDB(t)
	var featureID int64
	require.NoError(t, sqlDB.QueryRow(`SELECT id FROM features LIMIT 1`).Scan(&featureID))
	seedScaleFixture(t, sqlDB, featureID)

	rows, err := sqlDB.Query(`EXPLAIN QUERY PLAN ` + UnmatchedTaskHistoryQuery)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var planLines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		planLines = append(planLines, detail)
	}
	require.NoError(t, rows.Err())
	plan := strings.Join(planLines, "\n")
	t.Logf("EXPLAIN QUERY PLAN:\n%s", plan)
	assert.True(t,
		strings.Contains(plan, "idx_entity_history_lookup") || strings.Contains(plan, "idx_entity_history_entity_time"),
		"expected entity_history index usage in query plan, got:\n%s", plan,
	)
	for _, line := range planLines {
		assert.NotContains(t, line, "SCAN entity_history", "unexpected full table scan on entity_history:\n%s", plan)
	}

	start := time.Now()
	count := countUnmatchedTH(t, sqlDB)
	elapsed := time.Since(start)
	assert.Equal(t, int64(50), count)
	// Normally well under a second. A plan that compares every row with every other
	// takes over 45s, so this limit catches that without failing on a slow CI machine.
	assert.Less(t, elapsed, 10*time.Second, "CTE took %v on 5,000 rows", elapsed)

	inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(50), inserted)
	assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
}

func TestTC014_BackfillTaskHistory_SQLMetacharactersAndIsolation(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	payloads := []string{
		`' OR 1=1 --`,
		`"; DROP TABLE tasks; --`,
		`%_\\special`,
	}
	for i, p := range payloads {
		ts := time.Date(2026, 12, 22, 3, i, 0, 0, time.UTC).Format("2006-01-02 15:04:05")
		seedTH(t, sqlDB, taskID, []thSeed{{
			oldStatus: ns("todo"), newStatus: "development",
			agent: p, notes: p, rejectionReason: ns(p), timestamp: ts,
		}})
	}

	inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(len(payloads)), inserted)

	var taskCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&taskCount))
	assert.Equal(t, 1, taskCount, "tasks table must remain intact")

	rows, err := sqlDB.Query(`SELECT changed_by, notes, rejection_reason FROM entity_history WHERE entity_type = 'task' ORDER BY changed_at`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var by, notes, reason string
		require.NoError(t, rows.Scan(&by, &notes, &reason))
		assert.Equal(t, by, notes)
		assert.Equal(t, by, reason)
		got = append(got, by)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, payloads, got)
}
