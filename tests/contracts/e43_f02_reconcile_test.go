package contracts

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	ehrepo "github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	"github.com/jwwelbor/shark-task-manager/internal/repository/templateenrich"
)

var e43F02DBEnvVars = []string{
	"SHARK_DB_BACKEND",
	"SHARK_DB_URL",
	"SHARK_DB_AUTH_TOKEN",
	"SHARK_AUTH_TOKEN_FILE",
	"TURSO_DATABASE_URL",
	"TURSO_AUTH_TOKEN",
	"WW_SHARK_DB_BACKEND",
	"WW_SHARK_DB_URL",
	"WW_SHARK_AUTH_TOKEN_FILE",
	"WW_SHARK_DB_AUTH_TOKEN",
}

func e43F02ClearDBEnv(t *testing.T) {
	t.Helper()
	for _, k := range e43F02DBEnvVars {
		t.Setenv(k, "")
	}
}

func e43F02SeedOrphanTaskHistory(t *testing.T, sqlDB *sql.DB, orphanTaskID int64) {
	t.Helper()
	conn, err := sqlDB.Conn(context.Background())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)
	defer func() {
		_, reErr := conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
		require.NoError(t, reErr)
	}()

	_, err = conn.ExecContext(
		context.Background(),
		`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp)
		 VALUES (?, 'todo', 'blocked', 'legacy-bot', 'orphan row', 0, NULL, '2026-12-22 03:00:00')`,
		orphanTaskID,
	)
	require.NoError(t, err)
}

// e43F02SeedInterveningLegacyTH seeds an already-v37 database with intervening
// legacy task_history writes covering: NULL old_status, close repeated
// transitions within 2s, orphan task_id absent from tasks, exact duplicate
// multiplicity, and dual-write CURRENT_TIMESTAMP vs dbconn.FormatTime with
// blank UpdateStatusIfCurrentTx metadata.
//
// Expected unmatched rows before reconciliation: 4
// (NULL->todo, missing review->development @ 00:00:01, 2nd identical
// development->review @ 02:00:00, and orphan task_id = 99999).
func e43F02SeedInterveningLegacyTH(t *testing.T, sqlDB *sql.DB) int64 {
	t.Helper()
	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	ehSQL := `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at) VALUES ('task', ?, ?, ?, ?, ?, ?, ?, ?)`
	thSQL := `INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`

	// 1. NULL old_status creation row present only in task_history.
	e43ExecID(t, sqlDB, thSQL, taskID, nil, "todo", "legacy", "created", 0, nil, "2026-12-22 01:00:00")

	// 2. Close repeated transitions within 2s; 00:00:01 review->development missing in entity_history.
	e43ExecID(t, sqlDB, ehSQL, taskID, "review", "development", "dev", "first", 0, nil, "2026-12-22 00:00:00")
	e43ExecID(t, sqlDB, ehSQL, taskID, "development", "review", "dev", "back", 0, nil, "2026-12-22 00:00:01")
	e43ExecID(t, sqlDB, thSQL, taskID, "review", "development", "dev", "first", 0, nil, "2026-12-22 00:00:00")
	e43ExecID(t, sqlDB, thSQL, taskID, "development", "review", "dev", "back", 0, nil, "2026-12-22 00:00:01")
	e43ExecID(t, sqlDB, thSQL, taskID, "review", "development", "dev", "missing", 0, "rework", "2026-12-22 00:00:01")

	// 3. Exact duplicate multiplicity: 2 identical task_history rows vs 1 entity_history row.
	e43ExecID(t, sqlDB, ehSQL, taskID, "development", "review", "dev", "dup", 0, nil, "2026-12-22 02:00:00")
	e43ExecID(t, sqlDB, thSQL, taskID, "development", "review", "dev", "dup", 0, nil, "2026-12-22 02:00:00")
	e43ExecID(t, sqlDB, thSQL, taskID, "development", "review", "dev", "dup", 0, nil, "2026-12-22 02:00:00")

	// 4. Dual-write CURRENT_TIMESTAMP vs dbconn.FormatTime with blank UpdateStatusIfCurrentTx metadata.
	canonTS := dbconn.FormatTime(time.Date(2026, 12, 22, 0, 0, 6, 1_000_000, time.UTC))
	e43ExecID(t, sqlDB, ehSQL, taskID, "todo", "ready_for_review", "qa", "rich", 1, "check", canonTS)
	e43ExecID(t, sqlDB, thSQL, taskID, "todo", "ready_for_review", "", "", 0, nil, "2026-12-22 00:00:05")

	// 5. Orphan task_id absent from tasks.
	e43F02SeedOrphanTaskHistory(t, sqlDB, 99999)
	return taskID
}

func e43F02AssertReconciled(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))
	// NULL old_status inserted verbatim.
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status IS NULL AND to_status='todo'`, taskID))
	// Close repeated missing transition inserted verbatim.
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='review' AND to_status='development' AND changed_at='2026-12-22 00:00:01' AND rejection_reason='rework'`, taskID))
	// Duplicate multiplicity preserved (1 existing + 1 backfilled = 2).
	assert.Equal(t, 2, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='development' AND to_status='review' AND changed_at='2026-12-22 02:00:00'`, taskID))
	// Dual-write pair remains 1 logical row with rich metadata preserved.
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status='ready_for_review'`, taskID))
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status='ready_for_review' AND changed_by='qa' AND notes='rich' AND forced=1 AND rejection_reason='check'`, taskID))
	// Orphan task_id inserted verbatim.
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=99999 AND from_status='todo' AND to_status='blocked'`))
	// Total entity_history rows: 4 initial + 4 backfilled = 8.
	assert.Equal(t, 8, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task'`))
}

func e43F02VerifySecondReopenIdempotent(t *testing.T, reopen func() *sql.DB) {
	t.Helper()
	secondDB := reopen()
	defer func() { _ = secondDB.Close() }()
	assert.Equal(t, 0, e43Count(t, secondDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))
	assert.Equal(t, 8, e43Count(t, secondDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task'`))
}

// TestTC001_I01_F02AlreadyV37Reconciliation verifies I-01 / REQ-F-005 / AC-03
// already-v37 cutover reconciliation across local SQLite startup paths
// (db.InitImmediateDB and dbinit.Init) with a counterfactual check.
func TestTC001_I01_F02AlreadyV37Reconciliation(t *testing.T) {
	e43F02ClearDBEnv(t)

	t.Run("LocalSQLite_InitImmediateDB_Reconciles", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "f02_i01_initdb.db")
		sqlDB, err := db.InitImmediateDB(dbPath)
		require.NoError(t, err)
		assert.Equal(t, 37, e43Count(t, sqlDB, `SELECT MAX(version) FROM schema_version`))
		taskID := e43F02SeedInterveningLegacyTH(t, sqlDB)
		assert.Equal(t, 4, e43Count(t, sqlDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))
		require.NoError(t, sqlDB.Close())

		reopened, err := db.InitImmediateDB(dbPath)
		require.NoError(t, err)
		e43F02AssertReconciled(t, reopened, taskID)
		require.NoError(t, reopened.Close())

		e43F02VerifySecondReopenIdempotent(t, func() *sql.DB {
			d, openErr := db.InitImmediateDB(dbPath)
			require.NoError(t, openErr)
			return d
		})
	})

	t.Run("LocalSQLite_dbinitInit_Reconciles", func(t *testing.T) {
		projectRoot := t.TempDir()
		dbPath := filepath.Join(projectRoot, "shark-tasks.db")
		sqlDB, err := db.InitImmediateDB(dbPath)
		require.NoError(t, err)
		taskID := e43F02SeedInterveningLegacyTH(t, sqlDB)
		require.NoError(t, sqlDB.Close())

		repoDB, err := dbinit.Init(context.Background(), dbinit.Options{ProjectRoot: projectRoot})
		require.NoError(t, err)
		e43F02AssertReconciled(t, repoDB.DB, taskID)
		require.NoError(t, repoDB.Close())

		repoDB2, err := dbinit.Init(context.Background(), dbinit.Options{ProjectRoot: projectRoot})
		require.NoError(t, err)
		defer func() { _ = repoDB2.Close() }()
		assert.Equal(t, 0, e43Count(t, repoDB2.DB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))
		assert.Equal(t, 8, e43Count(t, repoDB2.DB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task'`))
	})

	t.Run("Counterfactual_WithoutReconciliation_LeavesUnmatched", e43F02AssertCounterfactualUnreconciled)
}

func e43F02AssertCounterfactualUnreconciled(t *testing.T) {
	t.Helper()
	sqlDB, dbPath := e43InitV37(t, "f02_i01_counterfactual.db")
	e43F02SeedInterveningLegacyTH(t, sqlDB)
	require.NoError(t, sqlDB.Close())

	// Reopen via raw driver (bypassing InitImmediateDB / dbinit.Init reconciliation):
	// drift persists untouched until a reconciling startup path runs.
	rawDB, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer func() { _ = rawDB.Close() }()
	unmatched := e43Count(t, rawDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`)
	assert.Equal(t, 4, unmatched, "already-v37 DB reopened without reconciliation must keep unmatched task_history rows")
}

// TestTC004_I04EntityHistoryAndTemplateEnrichContract verifies I-04 / REQ-F-003
// contract stability for entityhistory and templateenrich (zero-valued struct
// with nil error on missing task ID, task_history untouched).
func TestTC004_I04EntityHistoryAndTemplateEnrichContract(t *testing.T) {
	e43F02ClearDBEnv(t)
	ctx := context.Background()
	sqlDB, _ := e43InitV37(t, "f02_i04.db")
	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	conn := dbconn.NewDB(sqlDB)

	ehRepo := ehrepo.NewEntityHistoryRepository(conn)
	firstFrom := "draft"
	first := &models.EntityHistory{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		FromStatus: &firstFrom,
		ToStatus:   "development",
		ChangedAt:  time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
	}
	require.NoError(t, ehRepo.Create(ctx, first))
	assert.Greater(t, first.ID, int64(0))

	secondFrom := "development"
	second := &models.EntityHistory{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		FromStatus: &secondFrom,
		ToStatus:   "review",
		ChangedAt:  time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC),
	}
	require.NoError(t, ehRepo.Create(ctx, second))
	assert.Greater(t, second.ID, int64(0))

	rows, err := ehRepo.ListByEntity(ctx, models.EntityTypeTask, taskID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "review", rows[0].ToStatus)
	assert.Equal(t, "development", rows[1].ToStatus)

	enrichRepo := templateenrich.NewTemplateEnrichmentRepository(conn)
	got, err := enrichRepo.GetTaskEnrichment(ctx, taskID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "development", got.PreviousStatus)

	missing, err := enrichRepo.GetTaskEnrichment(ctx, 999999)
	require.NoError(t, err)
	require.NotNil(t, missing)
	assert.Equal(t, config.TemplateEnrichmentData{}, *missing)

	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM task_history`))
}

// TestTC_F02_020_RollbackAndRuntimeAudit verifies REQ-F-009 / AC-06 rollback
// preservation: schema_version == 37, task_history table intact, and all 3
// v36 indexes exist unmodified.
func TestTC_F02_020_RollbackAndRuntimeAudit(t *testing.T) {
	e43F02ClearDBEnv(t)
	sqlDB, _ := e43InitV37(t, "f02_020.db")

	assert.Equal(t, 37, db.CurrentSchemaVersion)
	assert.Equal(t, 37, e43Count(t, sqlDB, `SELECT MAX(version) FROM schema_version`))
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='task_history'`))

	for _, idx := range []string{
		"idx_task_history_task_id",
		"idx_task_history_timestamp",
		"idx_task_history_rejection_reason",
	} {
		assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND tbl_name='task_history' AND name=?`, idx), "missing v36 index %s", idx)
	}
}

func e43F02ResetCLIAtDir(t *testing.T, dir string) {
	t.Helper()
	prevCfgFile := cli.GlobalConfig.ConfigFile
	prevDBPath := cli.GlobalConfig.DBPath
	cli.GlobalConfig.ConfigFile = ""
	cli.GlobalConfig.DBPath = ""
	cli.ResetDB()
	cli.ResetServices()
	t.Chdir(dir)
	t.Cleanup(func() {
		cli.ResetDB()
		cli.ResetServices()
		cli.GlobalConfig.ConfigFile = prevCfgFile
		cli.GlobalConfig.DBPath = prevDBPath
	})
}

func assertReadersMatchCausalOrder(
	t *testing.T,
	ctx context.Context,
	conn *dbconn.DB,
	taskID int64,
	taskKey string,
	wantAsc []string,
	wantPrevStatus string,
	wantLastNonTerm string,
) {
	t.Helper()
	wantDesc := make([]string, len(wantAsc))
	for i := range wantAsc {
		wantDesc[i] = wantAsc[len(wantAsc)-1-i]
	}

	byKey, err := cli.GetTaskServiceWithHistory().GetTaskHistory(ctx, taskKey)
	require.NoError(t, err)
	gotAsc := make([]string, len(byKey))
	for i, h := range byKey {
		gotAsc[i] = h.NewStatus
	}
	assert.Equal(t, wantAsc, gotAsc, "TaskService.GetTaskHistory (GetHistoryByTaskKey)")

	ehRepo := ehrepo.NewEntityHistoryRepository(conn)
	ehRows, err := ehRepo.ListByEntity(ctx, models.EntityTypeTask, taskID)
	require.NoError(t, err)
	gotEHDesc := make([]string, len(ehRows))
	for i, h := range ehRows {
		gotEHDesc[i] = h.ToStatus
	}
	assert.Equal(t, wantDesc, gotEHDesc, "EntityHistoryRepository.ListByEntity")

	lastNonTerm, found, err := ehRepo.GetLastNonTerminalStatus(ctx, models.EntityTypeTask, taskID, []string{"completed"})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, wantLastNonTerm, lastNonTerm, "EntityHistoryRepository.GetLastNonTerminalStatus")

	enrich, err := templateenrich.NewTemplateEnrichmentRepository(conn).GetTaskEnrichment(ctx, taskID)
	require.NoError(t, err)
	assert.Equal(t, wantPrevStatus, enrich.PreviousStatus, "TemplateEnrichmentRepository.GetTaskEnrichment")
}

// TestE43F02_ReconciledOrderObservedByPublicReaders verifies F2: after startup
// reconciliation permutes entity_history.id for L4 (same-second N-1 rollback)
// and L3 (client clock-ahead creation), every single-entity public reader
// returns the canonical causal order and previous_status.
func TestE43F02_ReconciledOrderObservedByPublicReaders(t *testing.T) {
	e43F02ClearDBEnv(t)
	ctx := context.Background()
	t.Run("L4_SameSecondRollback", func(t *testing.T) { runL4SameSecondReaderCheck(t, ctx) })
	t.Run("L3_ClockAheadCreation", func(t *testing.T) { runL3ClockAheadReaderCheck(t, ctx) })
}

func runL4SameSecondReaderCheck(t *testing.T, ctx context.Context) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "shark-tasks.db")
	sqlDB, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	var taskKey string
	require.NoError(t, sqlDB.QueryRow(`SELECT key FROM tasks WHERE id=?`, taskID).Scan(&taskKey))
	_, err = sqlDB.Exec(`UPDATE tasks SET status='completed' WHERE id=?`, taskID)
	require.NoError(t, err)
	e43ExecID(t, sqlDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES
		('task', ?, NULL, 'created', '2026-12-22 18:05:05.100+00:00'),
		('task', ?, 'created', 'development', '2026-12-22 18:05:05.200+00:00'),
		('task', ?, 'development', 'blocked', '2026-12-22 18:05:05.300+00:00')`, taskID, taskID, taskID)
	e43ExecID(t, sqlDB, `INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (?, 'blocked', 'completed', '2026-12-22 18:05:05')`, taskID)
	require.NoError(t, sqlDB.Close())

	reopened, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()
	e43F02ResetCLIAtDir(t, dir)
	assertReadersMatchCausalOrder(t, ctx, dbconn.NewDB(reopened), taskID, taskKey,
		[]string{"created", "development", "blocked", "completed"}, "blocked", "blocked")
}

func runL3ClockAheadReaderCheck(t *testing.T, ctx context.Context) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "shark-tasks.db")
	sqlDB, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	var taskKey string
	require.NoError(t, sqlDB.QueryRow(`SELECT key FROM tasks WHERE id=?`, taskID).Scan(&taskKey))
	_, err = sqlDB.Exec(`UPDATE tasks SET status='in_progress' WHERE id=?`, taskID)
	require.NoError(t, err)
	e43ExecID(t, sqlDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES
		('task', ?, NULL, 'draft', '2026-12-22 21:09:23.050+00:00')`, taskID)
	e43ExecID(t, sqlDB, `INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES
		(?, NULL, 'draft', '2026-12-22 21:09:23.050+00:00'),
		(?, 'draft', 'in_progress', '2026-12-22 21:09:22')`, taskID, taskID)
	require.NoError(t, sqlDB.Close())

	reopened, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()
	e43F02ResetCLIAtDir(t, dir)
	assertReadersMatchCausalOrder(t, ctx, dbconn.NewDB(reopened), taskID, taskKey,
		[]string{"draft", "in_progress"}, "draft", "in_progress")
}
