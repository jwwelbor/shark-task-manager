package steprun

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capturedQuery struct {
	sql  string
	args []any
}

type queryCounterConnector struct {
	drv     driver.Driver
	dsn     string
	queries *atomic.Int64
	mu      *sync.Mutex
	last    *capturedQuery
}

func (c queryCounterConnector) Connect(_ context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &countingConn{Conn: conn, queries: c.queries, mu: c.mu, last: c.last}, nil
}

func (c queryCounterConnector) Driver() driver.Driver { return c.drv }

type countingConn struct {
	driver.Conn
	queries *atomic.Int64
	mu      *sync.Mutex
	last    *capturedQuery
}

func (c *countingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.queries.Add(1)
	vals := make([]any, len(args))
	for i, a := range args {
		vals[i] = a.Value
	}
	c.mu.Lock()
	*c.last = capturedQuery{sql: query, args: vals}
	c.mu.Unlock()
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func openCountingRepo(t *testing.T) (*sql.DB, *Repository, *atomic.Int64, func() capturedQuery) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "hierarchy.db")
	initDB, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	require.NoError(t, initDB.Close())

	probe, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	drv := probe.Driver()
	_ = probe.Close()

	var count atomic.Int64
	var mu sync.Mutex
	var last capturedQuery
	sqlDB := sql.OpenDB(queryCounterConnector{
		drv:     drv,
		dsn:     db.SQLiteImmediateDSN(dbPath),
		queries: &count,
		mu:      &mu,
		last:    &last,
	})
	t.Cleanup(func() { _ = sqlDB.Close() })
	getLast := func() capturedQuery {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
	return sqlDB, NewRepository(dbconn.NewDB(sqlDB)), &count, getLast
}

func seedHierarchyFixture(t *testing.T, ctx context.Context, sqlDB *sql.DB, repo *Repository) {
	t.Helper()
	insertEpic := func(key string) int64 {
		res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES (?, ?, 'active', 'medium')`, key, "Epic "+key)
		require.NoError(t, err)
		id, err := res.LastInsertId()
		require.NoError(t, err)
		return id
	}
	insertFeature := func(epicID int64, key string) int64 {
		res, err := sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, ?, ?, 'active')`, epicID, key, "Feature "+key)
		require.NoError(t, err)
		id, err := res.LastInsertId()
		require.NoError(t, err)
		return id
	}
	insertTask := func(featureID int64, key string) {
		_, err := sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, ?, ?, 'completed', 5)`, featureID, key, "Task "+key)
		require.NoError(t, err)
	}

	e99 := insertEpic("E99")
	for fIdx := 1; fIdx <= 3; fIdx++ {
		fKey := fmt.Sprintf("E99-F%02d", fIdx)
		fID := insertFeature(e99, fKey)
		for tIdx := 1; tIdx <= 20; tIdx++ {
			tKey := fmt.Sprintf("T-%s-%03d", fKey, tIdx)
			insertTask(fID, tKey)
			seedTaskStepRuns(t, ctx, repo, tKey, tIdx)
		}
	}

	e98 := insertEpic("E98")
	f98 := insertFeature(e98, "E98-F01")
	insertTask(f98, "T-E98-F01-001")
	_, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E98-F01-001", Step: "development",
		Attempt: 1, Launcher: "codex", RequestedModel: "unrelated-e98",
		RouteSource: "workflow_step", RecordedBy: models.StepRunRecordedByRun, Result: models.StepRunResultSucceeded,
	})
	require.NoError(t, err)

	_, err = repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeBug, EntityKey: "B999", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", ReportedModel: "claude-sonnet-4-6",
		RouteSource: "workflow_step", RecordedBy: models.StepRunRecordedByRun, Result: models.StepRunResultSucceeded,
	})
	require.NoError(t, err)
}

func seedTaskStepRuns(t *testing.T, ctx context.Context, repo *Repository, taskKey string, idx int) {
	t.Helper()
	// Include prework_failed attempt (must be excluded) plus one non-prework_failed row.
	pre := newRunningStepRun(taskKey, "", models.StepRunRecordedByRun, 1)
	pre.RequestedModel = "prework-ignored"
	preID, err := repo.Insert(ctx, pre)
	require.NoError(t, err)
	_, err = repo.Finish(ctx, preID, models.StepRunResultPreworkFailed, "quota_exhausted", intPtr(0), "")
	require.NoError(t, err)

	row := newRunningStepRun(taskKey, "", models.StepRunRecordedByRun, 2)
	row.RequestedModel = "sonnet"
	row.ReportedModel = "claude-sonnet-4-6"
	id, err := repo.Insert(ctx, row)
	require.NoError(t, err)
	switch idx % 3 {
	case 0:
		_, err = repo.Finish(ctx, id, models.StepRunResultSucceeded, "", intPtr(100), "claude-sonnet-4-6")
		require.NoError(t, err)
	case 1:
		_, err = repo.Finish(ctx, id, models.StepRunResultPartwayFailed, "unrecognized", nil, "")
		require.NoError(t, err)
	case 2:
		// Leave running to verify conservative inclusion.
	}
}

func assertExplainUsesStepRunsIndex(t *testing.T, ctx context.Context, sqlDB *sql.DB, q capturedQuery) {
	t.Helper()
	assert.NotContains(t, strings.ToUpper(q.sql), "UPPER(", "query must match canonical uppercase entity_key directly (TD-299)")
	rows, err := sqlDB.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q.sql, q.args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	plan := strings.Join(details, "\n")
	assert.Contains(t, plan, "idx_step_runs_entity_step", "EXPLAIN QUERY PLAN must use idx_step_runs_entity_step; got:\n%s", plan)
	assert.NotContains(t, plan, "SCAN step_runs", "EXPLAIN QUERY PLAN must not full-scan step_runs; got:\n%s", plan)
}

// TestTC23_ListAuthorsForHierarchy_SingleQueryAndIndexSeek verifies TC-23 (AC-23, AC-T2, TD-299).
func TestTC23_ListAuthorsForHierarchy_SingleQueryAndIndexSeek(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo, queries, lastQuery := openCountingRepo(t)
	seedHierarchyFixture(t, ctx, sqlDB, repo)

	t.Run("epic_60_tasks_single_query", func(t *testing.T) {
		queries.Store(0)
		authors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeEpic, "E99", []string{"task.development"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), queries.Load(), "must execute exactly 1 SQL query for 60 tasks")
		assert.Len(t, authors, 60)
		for _, a := range authors {
			assert.True(t, strings.HasPrefix(a.EntityKey, "T-E99-"), "unexpected entity key %q", a.EntityKey)
			assert.NotEqual(t, "prework-ignored", a.RequestedModel)
		}
		assertExplainUsesStepRunsIndex(t, ctx, sqlDB, lastQuery())
	})

	t.Run("feature_20_tasks_single_query", func(t *testing.T) {
		queries.Store(0)
		authors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "e99-f01", []string{"task.development"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), queries.Load())
		assert.Len(t, authors, 20)
		for _, a := range authors {
			assert.True(t, strings.HasPrefix(a.EntityKey, "T-E99-F01-"))
		}
		assertExplainUsesStepRunsIndex(t, ctx, sqlDB, lastQuery())
	})

	t.Run("bug_self_step_single_query", func(t *testing.T) {
		queries.Store(0)
		authors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeBug, "B999", []string{"bug.development"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), queries.Load())
		require.Len(t, authors, 1)
		assert.Equal(t, "B999", authors[0].EntityKey)
		assert.Equal(t, "claude-sonnet-4-6", authors[0].ReportedModel)
		assertExplainUsesStepRunsIndex(t, ctx, sqlDB, lastQuery())
	})

	t.Run("multi_level_union_single_query", func(t *testing.T) {
		queries.Store(0)
		authors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeEpic, "E99", []string{"epic.decomposition", "feature.specification", "task.development"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), queries.Load())
		assert.Len(t, authors, 60)
		assertExplainUsesStepRunsIndex(t, ctx, sqlDB, lastQuery())
	})
}

// TestTCSR03_CrossEntityAuthorAxis verifies TC-SR-03 (P2 author-query axis):
// running, succeeded, and partway_failed all count conservatively as authored
// work, while prework_failed is excluded.
func TestTCSR03_CrossEntityAuthorAxis(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openTestRepo(t)

	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E77', 'E77', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E77-F01', 'F01', 'active')`, epicID)
	require.NoError(t, err)
	featID, err := res.LastInsertId()
	require.NoError(t, err)

	states := []struct {
		key    string
		model  string
		result models.StepRunResult
	}{
		{"T-E77-F01-001", "model-running", models.StepRunResultRunning},
		{"T-E77-F01-002", "model-succeeded", models.StepRunResultSucceeded},
		{"T-E77-F01-003", "model-partway", models.StepRunResultPartwayFailed},
		{"T-E77-F01-004", "model-prework", models.StepRunResultPreworkFailed},
	}

	for _, s := range states {
		_, err := sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, ?, ?, 'active', 5)`, featID, s.key, s.key)
		require.NoError(t, err)
		sr := newRunningStepRun(s.key, "", models.StepRunRecordedByRun, 1)
		sr.RequestedModel = s.model
		id, err := repo.Insert(ctx, sr)
		require.NoError(t, err)
		if s.result != models.StepRunResultRunning {
			_, err = repo.Finish(ctx, id, s.result, "", nil, "")
			require.NoError(t, err)
		}
	}

	authors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "E77-F01", []string{"task.development"})
	require.NoError(t, err)
	require.Len(t, authors, 3)

	gotModels := make([]string, len(authors))
	for i, a := range authors {
		gotModels[i] = a.RequestedModel
	}
	assert.ElementsMatch(t, []string{"model-running", "model-succeeded", "model-partway"}, gotModels)
}

// TestTC18_OverrideReasonByteExactPersistence verifies TC-18 (repo half):
// accepted 1..500B UTF-8 reasons persist byte-exact without trimming; invalid
// reasons (>500B, invalid UTF-8, embedded NUL) are rejected on Insert.
func TestTC18_OverrideReasonByteExactPersistence(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openTestRepo(t)

	multibyte := "  \"owner ok\"\n日本語  "
	exact500 := multibyte + strings.Repeat("z", 500-len(multibyte))
	require.Equal(t, 500, len(exact500))

	for _, reason := range []string{"x", exact500} {
		sr := newRunningStepRun("T-E07-F46-500", "", models.StepRunRecordedByRun, 1)
		sr.Independence = models.StepRunIndependenceOverridden
		sr.OverrideReason = reason
		id, err := repo.Insert(ctx, sr)
		require.NoError(t, err)

		var raw string
		require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT override_reason FROM step_runs WHERE id = ?`, id).Scan(&raw))
		assert.Equal(t, []byte(reason), []byte(raw), "override_reason must persist byte-exact")
	}

	for _, bad := range []string{exact500 + "a", "\xff\xfe", "ok\x00more"} {
		sr := newRunningStepRun("T-E07-F46-501", "", models.StepRunRecordedByRun, 1)
		sr.Independence = models.StepRunIndependenceOverridden
		sr.OverrideReason = bad
		_, err := repo.Insert(ctx, sr)
		require.Error(t, err)
	}
}

// TestIS4_HierarchyIndependenceOverSQLite verifies IS-4 (repository/resolver
// layer over real Schema v38 SQLite): single-SQL author fetch across epic ->
// feature -> task drives verified, unverified_single_route,
// unverified_unknown_model, no_independent_route pause, and --allow-same-model
// override, and deleting a task cascades its step_runs rows.
func TestIS4_HierarchyIndependenceOverSQLite(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo, queries, _ := openCountingRepo(t)

	epicID, featID := seedSingleFeatureTask(t, ctx, sqlDB, "E46", "E46-F01", "T-E46-F01-001")
	_ = epicID
	_ = featID

	sr := newRunningStepRun("T-E46-F01-001", "", models.StepRunRecordedByRun, 1)
	sr.Launcher, sr.RequestedModel, sr.ReportedModel = "claude", "sonnet", "claude-sonnet-4-6"
	id, err := repo.Insert(ctx, sr)
	require.NoError(t, err)
	_, err = repo.Finish(ctx, id, models.StepRunResultSucceeded, "", intPtr(50), "claude-sonnet-4-6")
	require.NoError(t, err)

	queries.Store(0)
	authors, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeEpic, "E46", []string{"task.development"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), queries.Load())
	require.Len(t, authors, 1)

	assertIS4Decisions(t, authors)

	// Deleting the task must cascade-delete its step_runs rows so subsequent
	// hierarchy lookup yields 0 authors -> unverified_unknown_model.
	_, err = sqlDB.ExecContext(ctx, `DELETE FROM tasks WHERE key = 'T-E46-F01-001'`)
	require.NoError(t, err)
	afterDel, err := repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "E46-F01", []string{"task.development"})
	require.NoError(t, err)
	assert.Empty(t, afterDel)
}

func seedSingleFeatureTask(t *testing.T, ctx context.Context, sqlDB *sql.DB, epicKey, featKey, taskKey string) (int64, int64) {
	t.Helper()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES (?, ?, 'active', 'medium')`, epicKey, epicKey)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, ?, ?, 'active')`, epicID, featKey, featKey)
	require.NoError(t, err)
	featID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, ?, ?, 'completed', 5)`, featID, taskKey, taskKey)
	require.NoError(t, err)
	return epicID, featID
}

func assertIS4Decisions(t *testing.T, authors []routing.Author) {
	t.Helper()
	// Stock single route -> unverified_single_route (2A-degrade).
	decStock, err := routing.Resolve(routing.Input{
		EntityType: "epic", Step: "integration_review", StepClass: "balanced",
		IndependentOf: []string{"task.development"}, Authors: authors,
	})
	require.NoError(t, err)
	assert.Equal(t, routing.IndependenceUnverifiedSingleRoute, decStock.Independence)

	// Multi-route with independent candidate -> verified.
	multiCfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{"balanced": []interface{}{"claude:sonnet", "codex:fixture-terra"}},
	})
	require.NoError(t, err)
	decVer, err := routing.Resolve(routing.Input{
		EntityType: "feature", Step: "approval", StepClass: "balanced",
		IndependentOf: []string{"task.development"}, Authors: authors, Config: multiCfg,
	})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-terra", decVer.Chosen.String())
	assert.Equal(t, routing.IndependenceVerified, decVer.Independence)

	// Strict collision without override -> no_independent_route pause.
	decBlk, err := routing.Resolve(routing.Input{
		EntityType: "feature", Step: "approval", StepClass: "balanced",
		IndependentOf: []string{"task.development"}, Authors: authors, Override: "claude:sonnet",
	})
	require.NoError(t, err)
	require.NotNil(t, decBlk.Block)
	assert.Equal(t, routing.BlockReasonNoIndependentRoute, decBlk.Block.Reason)

	// Same collision with --allow-same-model -> overridden.
	decOv, err := routing.Resolve(routing.Input{
		EntityType: "feature", Step: "approval", StepClass: "balanced",
		IndependentOf: []string{"task.development"}, Authors: authors,
		Override: "claude:sonnet", AllowSameModel: "owner ok",
	})
	require.NoError(t, err)
	assert.Equal(t, routing.IndependenceOverridden, decOv.Independence)
	assert.Equal(t, "owner ok", decOv.OverrideReason)
}
