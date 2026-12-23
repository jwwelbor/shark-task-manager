package db

import (
	"database/sql"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedR10TaskFixture(t *testing.T, d *sql.DB, status string) int64 {
	t.Helper()
	res, err := d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E10', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = d.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E10-F01', 'Feature', 'active')`, epicID)
	require.NoError(t, err)
	featID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = d.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E10-F01-001', 'Task', ?)`, featID, status)
	require.NoError(t, err)
	tid, err := res.LastInsertId()
	require.NoError(t, err)
	return tid
}

func readEHOrderByID(t *testing.T, d *sql.DB, taskID int64) []string {
	t.Helper()
	rows, err := d.Query(`SELECT COALESCE(from_status, '<NULL>') || '->' || to_status FROM entity_history WHERE entity_type='task' AND entity_id=? ORDER BY id ASC`, taskID)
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

func readLatestEHStatus(t *testing.T, d *sql.DB, taskID int64) string {
	t.Helper()
	var s string
	require.NoError(t, d.QueryRow(`SELECT to_status FROM entity_history WHERE entity_type='task' AND entity_id=? ORDER BY id DESC LIMIT 1`, taskID).Scan(&s))
	return s
}

func checkR10SameSecondCreateCase(t *testing.T, open func(*testing.T) *sql.DB, createTS string, withEH, checked bool) {
	t.Helper()
	d := open(t)
	seedPopulatedV36Fixture(t, d)
	tid := seedR10TaskFixture(t, d, "on_hold")
	seedTH(t, d, tid, []thSeed{
		{newStatus: "draft", agent: "creator", notes: "Task created", timestamp: createTS},
		{oldStatus: ns("draft"), newStatus: "in_progress", timestamp: "2026-12-22 21:09:22"},
		{oldStatus: ns("in_progress"), newStatus: "on_hold", timestamp: "2026-12-22 21:09:22"},
	})
	if withEH {
		seedEH(t, d, tid, []ehSeed{
			{fromStatus: ns("draft"), toStatus: "in_progress", changedAt: "2026-12-22 21:09:22.180+00:00"},
			{fromStatus: ns("in_progress"), toStatus: "on_hold", changedAt: "2026-12-22 21:09:22.240+00:00"},
		})
	}
	if checked {
		applied, err := ApplySchemaIfNeeded(d)
		require.NoError(t, err)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}
	want := []string{"<NULL>->draft", "draft->in_progress", "in_progress->on_hold"}
	assert.Equal(t, want, readEHOrderByID(t, d, tid))
	assert.Equal(t, "on_hold", readLatestEHStatus(t, d, tid))
	assert.Zero(t, countUnmatchedTH(t, d))
	retry, err := BackfillTaskHistoryToEntityHistory(d)
	require.NoError(t, err)
	assert.Zero(t, retry)
}

func runR10SameSecondCreateAndParkOrderCheck(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	formats := map[string]string{
		"rfc_subsec": "2026-12-22 21:09:22.163456789+00:00",
		"go_debug":   "2026-12-22 21:09:22.163456789 +0000 UTC",
	}
	for fname, ts := range formats {
		for _, withEH := range []bool{false, true} {
			for _, checked := range []bool{false, true} {
				name := fmt.Sprintf("%s_eh_%t_checked_%t", fname, withEH, checked)
				t.Run(name, func(t *testing.T) {
					checkR10SameSecondCreateCase(t, open, ts, withEH, checked)
				})
			}
		}
	}
}

func checkR10TailGuardCase(t *testing.T, open func(*testing.T) *sql.DB, twoStep bool) {
	t.Helper()
	d := open(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	target := "development"
	if twoStep {
		target = "on_hold"
	}
	tid := seedR10TaskFixture(t, d, target)
	seedEH(t, d, tid, []ehSeed{
		{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 00:00:01.100+00:00"},
		{fromStatus: ns("development"), toStatus: "review", changedAt: "2026-12-22 00:00:01.200+00:00"},
	})
	th := []thSeed{
		{newStatus: "draft", timestamp: "2026-12-22 00:00:01.050+00:00"},
		{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 00:00:01"},
	}
	wantUnmatched := int64(2)
	if twoStep {
		th = append(th, thSeed{oldStatus: ns("development"), newStatus: "on_hold", timestamp: "2026-12-22 00:00:01"})
		// th2 (review->development) legally pairs with eh1 because th3 (development->on_hold) is th_is_last.
		wantUnmatched = 2
	}
	seedTH(t, d, tid, th)

	assert.Equal(t, wantUnmatched, countUnmatchedTH(t, d))
	inserted, err := BackfillTaskHistoryToEntityHistory(d)
	require.NoError(t, err)
	assert.Equal(t, wantUnmatched, inserted)
	assert.Equal(t, target, readLatestEHStatus(t, d, tid))
	assert.Equal(t, "<NULL>->draft", readEHOrderByID(t, d, tid)[0])
	assert.Zero(t, countUnmatchedTH(t, d))
	retry, err := BackfillTaskHistoryToEntityHistory(d)
	require.NoError(t, err)
	assert.Zero(t, retry)
	warm, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, warm)
}

func runR10TailGuardAndPartnerlessSameSecondCheck(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	t.Run("ac05_case4_with_subsec_create", func(t *testing.T) {
		checkR10TailGuardCase(t, open, false)
	})
	t.Run("ac05_case4_two_step_n_minus_1_rollback", func(t *testing.T) {
		checkR10TailGuardCase(t, open, true)
	})
}

func runR10SweptSprintAndClaimMixedPrecisionCheck(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	d := open(t)
	seedPopulatedV36Fixture(t, d)
	_, err := d.Exec(`INSERT INTO sprints (key, name, start_date, end_date, status) VALUES ('S10', 'Sprint 10', '2026-01-01', '2026-01-14', 'active')`)
	require.NoError(t, err)
	var spID, e1, e2 int64
	require.NoError(t, d.QueryRow(`SELECT id FROM sprints WHERE key='S10'`).Scan(&spID))
	res, err := d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E21', 'E21', 'active', 'medium')`)
	require.NoError(t, err)
	e1, err = res.LastInsertId()
	require.NoError(t, err)
	res, err = d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E22', 'E22', 'active', 'medium')`)
	require.NoError(t, err)
	e2, err = res.LastInsertId()
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, sprint_order) VALUES (?, 'epic', ?, '2026-12-22 21:09:22.163456789 +0000 UTC', NULL), (?, 'epic', ?, '2026-12-22 21:09:22', NULL)`, spID, e1, spID, e2)
	require.NoError(t, err)
	require.NoError(t, migrateSprintAssignmentsAddSprintOrder(d))

	var ord1, ord2 int
	require.NoError(t, d.QueryRow(`SELECT sprint_order FROM sprint_assignments WHERE sprint_id=? AND entity_id=?`, spID, e1).Scan(&ord1))
	require.NoError(t, d.QueryRow(`SELECT sprint_order FROM sprint_assignments WHERE sprint_id=? AND entity_id=?`, spID, e2).Scan(&ord2))
	assert.Equal(t, 1, ord1)
	assert.Equal(t, 2, ord2)

	_, err = d.Exec(`INSERT INTO change_cards (key, title, status) VALUES ('CC-009', 'CC9', 'proposed')`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, claimed_at, last_heartbeat) VALUES ('change', 'C9', 'first', 's-id1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, claimed_at, last_heartbeat) VALUES ('change', 'CC009', 'second', 's-id2', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(d))

	var winner, key string
	require.NoError(t, d.QueryRow(`SELECT session_id, entity_key FROM entity_claims WHERE entity_type='change' AND session_id IN ('s-id1','s-id2')`).Scan(&winner, &key))
	assert.Equal(t, "s-id2", winner)
	assert.Equal(t, "CC-009", key)
}

func runR10ExtraTableOldLikeConvergenceCheck(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	d := open(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	_, err := d.Exec(`CREATE TABLE custom_metrics (id INTEGER PRIMARY KEY, epic_id INTEGER REFERENCES epics(id), warn_threshold INTEGER, is_old INTEGER)`)
	require.NoError(t, err)
	applied1, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, applied1)
	applied2, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, applied2)
}

func TestUATGuard_R10_SameSecondCreateAndParkOrder(t *testing.T) {
	runR10SameSecondCreateAndParkOrderCheck(t, openRawTempSQLite)
}

func TestUATGuard_R10_TailGuardAndPartnerlessSameSecond(t *testing.T) {
	runR10TailGuardAndPartnerlessSameSecondCheck(t, openRawTempSQLite)
}

func TestUATGuard_R10_SweptSprintAndClaimMixedPrecision(t *testing.T) {
	runR10SweptSprintAndClaimMixedPrecisionCheck(t, openRawTempSQLite)
}

func TestUATGuard_R10_ExtraTableOldLikeConvergence(t *testing.T) {
	runR10ExtraTableOldLikeConvergenceCheck(t, openRawTempSQLite)
}

func seedRandomR10Task(t *testing.T, d *sql.DB, rng *rand.Rand, idx int) (int64, string) {
	t.Helper()
	base := time.Date(2026, 12, 22, 10, 0, idx%60, 0, time.UTC)
	createTS := base.Add(time.Duration(10+rng.Intn(800)) * time.Millisecond).Format("2006-01-02 15:04:05.000000000+00:00")
	states := []string{"draft", "in_progress", "review", "development", "on_hold"}
	cur := "draft"
	res, err := d.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (1, ?, 'Rand', 'draft')`, fmt.Sprintf("T-R10-%04d", idx))
	require.NoError(t, err)
	tid, err := res.LastInsertId()
	require.NoError(t, err)
	seedTH(t, d, tid, []thSeed{{newStatus: cur, timestamp: createTS}})
	steps := 2 + rng.Intn(4)
	offset := time.Duration(rng.Intn(20)) * time.Millisecond
	mode := rng.Intn(3)
	for s := 0; s < steps; s++ {
		next := states[(s+1+rng.Intn(len(states)-1))%len(states)]
		if next == cur {
			next = states[(s+2)%len(states)]
		}
		if s > 0 {
			offset += time.Duration(20+rng.Intn(380)) * time.Millisecond
		}
		ev := base.Add(offset)
		thTS := ev.Truncate(time.Second).Format("2006-01-02 15:04:05")
		ehTS := ev.Add(5 * time.Millisecond).Format("2006-01-02 15:04:05.000+00:00")
		if mode == 1 || (mode == 2 && s == steps-1) {
			seedTH(t, d, tid, []thSeed{{oldStatus: ns(cur), newStatus: next, timestamp: thTS}})
		} else {
			seedTH(t, d, tid, []thSeed{{oldStatus: ns(cur), newStatus: next, timestamp: thTS}})
			seedEH(t, d, tid, []ehSeed{{fromStatus: ns(cur), toStatus: next, changedAt: ehTS}})
		}
		cur = next
	}
	_, err = d.Exec(`UPDATE tasks SET status=? WHERE id=?`, cur, tid)
	require.NoError(t, err)
	return tid, cur
}

func TestUATGuard_R10_RandomizedMixedPrecisionProperty(t *testing.T) {
	d := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	_, err := d.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E10', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (1, 'E10-F01', 'Feature', 'active')`)
	require.NoError(t, err)

	rng := rand.New(rand.NewSource(4310))
	expected := make(map[int64]string, 300)
	for i := 0; i < 300; i++ {
		tid, want := seedRandomR10Task(t, d, rng, i)
		expected[tid] = want
	}
	_, err = BackfillTaskHistoryToEntityHistory(d)
	require.NoError(t, err)
	assert.Zero(t, countUnmatchedTH(t, d))
	for tid, want := range expected {
		assert.Equal(t, want, readLatestEHStatus(t, d, tid), "task %d wrong latest status", tid)
	}
	retry, err := BackfillTaskHistoryToEntityHistory(d)
	require.NoError(t, err)
	assert.Zero(t, retry)
}
