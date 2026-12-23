package contracts

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	bugrepo "github.com/jwwelbor/shark-task-manager/internal/repository/bug"
	ccrepo "github.com/jwwelbor/shark-task-manager/internal/repository/changecard"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	ehrepo "github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	epicrepo "github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	featurerepo "github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	taskrepo "github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type e43CountConnector struct {
	drv     driver.Driver
	dsn     string
	queries *atomic.Int64
	ddlHits *atomic.Int64
}

func (c e43CountConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &e43CountConn{Conn: conn, queries: c.queries, ddlHits: c.ddlHits}, nil
}

func (c e43CountConnector) Driver() driver.Driver { return c.drv }

type e43CountConn struct {
	driver.Conn
	queries *atomic.Int64
	ddlHits *atomic.Int64
}

func (c *e43CountConn) record(query string) {
	c.queries.Add(1)
	u := strings.ToUpper(strings.TrimSpace(query))
	if strings.HasPrefix(u, "CREATE ") || strings.HasPrefix(u, "ALTER ") || strings.HasPrefix(u, "DROP ") {
		c.ddlHits.Add(1)
	}
}

func (c *e43CountConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.record(q)
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, q, args)
	}
	return nil, driver.ErrSkip
}

func (c *e43CountConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	c.record(q)
	if ec, ok := c.Conn.(driver.ExecerContext); ok {
		return ec.ExecContext(ctx, q, args)
	}
	return nil, driver.ErrSkip
}

func e43OpenCounted(t *testing.T, dbPath string) (*sql.DB, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	probe, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	drv := probe.Driver()
	_ = probe.Close()

	var qCount, ddlCount atomic.Int64
	sqlDB := sql.OpenDB(e43CountConnector{drv: drv, dsn: db.SQLiteImmediateDSN(dbPath), queries: &qCount, ddlHits: &ddlCount})
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, &qCount, &ddlCount
}

func e43InitV37(t *testing.T, name string) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	sqlDB, err := db.InitImmediateDB(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, path
}

func e43ExecID(t *testing.T, sqlDB *sql.DB, query string, args ...any) int64 {
	t.Helper()
	res, err := sqlDB.Exec(query, args...)
	require.NoError(t, err)
	id, err := res.LastInsertId()
	require.NoError(t, err)
	return id
}

func e43Count(t *testing.T, sqlDB *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, sqlDB.QueryRow(query, args...).Scan(&n))
	return n
}

func e43SeedBaseHierarchy(t *testing.T, sqlDB *sql.DB) (int64, int64, int64) {
	t.Helper()
	epicID := e43ExecID(t, sqlDB, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	featID := e43ExecID(t, sqlDB, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature', 'active')`, epicID)
	taskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-001', 'Hub', 'development')`, featID)
	return epicID, featID, taskID
}

func e43SeedTC001Fixture(t *testing.T, name string) (*sql.DB, int64) {
	t.Helper()
	sqlDB, _ := e43InitV37(t, name)
	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	ehSQL := `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at) VALUES ('task', ?, ?, ?, ?, ?, ?, ?, ?)`
	thSQL := `INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	// Case (a): close repeated transition; 00:00:01 review->development is missing in entity_history.
	e43ExecID(t, sqlDB, ehSQL, taskID, "review", "development", "dev", "first", 0, nil, "2026-12-22 00:00:00")
	e43ExecID(t, sqlDB, ehSQL, taskID, "development", "review", "dev", "back", 0, nil, "2026-12-22 00:00:01")
	e43ExecID(t, sqlDB, thSQL, taskID, "review", "development", "dev", "first", 0, nil, "2026-12-22 00:00:00")
	e43ExecID(t, sqlDB, thSQL, taskID, "development", "review", "dev", "back", 0, nil, "2026-12-22 00:00:01")
	e43ExecID(t, sqlDB, thSQL, taskID, "review", "development", "dev", "missing", 0, "rework", "2026-12-22 00:00:01")
	// Case (b): dual-written pair with blank task_history metadata and +1.001s forward delta.
	e43ExecID(t, sqlDB, ehSQL, taskID, "todo", "ready_for_review", "qa", "rich", 1, "check", "2026-12-22 00:00:06.001+00:00")
	e43ExecID(t, sqlDB, thSQL, taskID, "todo", "ready_for_review", "", "", 0, nil, "2026-12-22 00:00:05")
	return sqlDB, taskID
}

func e43AssertTC001Repaired(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))
	assert.Equal(t, 3, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status IN ('review','development')`, taskID))
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status='ready_for_review'`, taskID))
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='review' AND to_status='development' AND changed_at='2026-12-22 00:00:01' AND rejection_reason='rework'`, taskID))
}

// TestTC001_I01UnmatchedTaskHistoryCTEAndReconciliation verifies the shared
// I-01 CTE and both startup reconciliation seams on already-v37 databases.
func TestTC001_I01UnmatchedTaskHistoryCTEAndReconciliation(t *testing.T) {
	t.Run("A_ApplySchemaIfNeeded_repairs_v37_drift", func(t *testing.T) {
		sqlDB, taskID := e43SeedTC001Fixture(t, "tc001a.db")
		applied, err := db.ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
		e43AssertTC001Repaired(t, sqlDB, taskID)

		inserted, err := db.BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Equal(t, int64(0), inserted)
	})

	t.Run("B_ApplySchemaAndMigrations_repairs_v37_drift", func(t *testing.T) {
		sqlDB, taskID := e43SeedTC001Fixture(t, "tc001b.db")
		require.NoError(t, db.ApplySchemaAndMigrations(sqlDB))
		e43AssertTC001Repaired(t, sqlDB, taskID)
	})

	t.Run("D_NULL_old_status_matches_empty_and_inserts_NULL", func(t *testing.T) {
		sqlDB, _ := e43InitV37(t, "tc001d.db")
		_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
		e43ExecID(t, sqlDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, '', 'todo', '2026-12-22 01:00:00')`, taskID)
		e43ExecID(t, sqlDB, `INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (?, NULL, 'todo', '2026-12-22 01:00:00')`, taskID)
		e43ExecID(t, sqlDB, `INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (?, NULL, 'blocked', '2026-12-22 01:01:00')`, taskID)

		inserted, err := db.BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Equal(t, int64(1), inserted)
		assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND to_status='blocked' AND from_status IS NULL`, taskID))
		retry, err := db.BackfillTaskHistoryToEntityHistory(sqlDB)
		require.NoError(t, err)
		assert.Equal(t, int64(0), retry)
	})
}

// TestTC002_I02WarmFastPathAndPoolContract verifies I-02 warm-path query
// budget (<= 2 queries, zero DDL) and pool sizing via InitImmediateDB.
func TestTC002_I02WarmFastPathAndPoolContract(t *testing.T) {
	assert.Equal(t, 37, db.CurrentSchemaVersion)
	cases := []struct {
		name      string
		schemaVer int
		seedRows  bool
	}{
		{name: "v37_empty_history", schemaVer: 37, seedRows: false},
		{name: "v37_with_matched_history", schemaVer: 37, seedRows: true},
		{name: "v38_future_minor", schemaVer: 38, seedRows: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initDB, path := e43InitV37(t, tc.name+".db")
			assert.Equal(t, 25, initDB.Stats().MaxOpenConnections)
			if tc.seedRows {
				_, _, taskID := e43SeedBaseHierarchy(t, initDB)
				e43ExecID(t, initDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'todo', 'development', '2026-12-22 02:00:00')`, taskID)
				e43ExecID(t, initDB, `INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (?, 'todo', 'development', '2026-12-22 02:00:00')`, taskID)
			}
			if tc.schemaVer != 37 {
				e43ExecID(t, initDB, `INSERT INTO schema_version (version) VALUES (?)`, tc.schemaVer)
			}
			require.NoError(t, initDB.Close())

			countedDB, qCount, ddlCount := e43OpenCounted(t, path)
			require.NoError(t, countedDB.Ping())
			qCount.Store(0)
			ddlCount.Store(0)

			applied, err := db.ApplySchemaIfNeeded(countedDB)
			require.NoError(t, err)
			assert.False(t, applied)
			assert.LessOrEqual(t, qCount.Load(), int64(2))
			assert.Equal(t, int64(0), ddlCount.Load())
		})
	}
}

// TestTC003_I03CleanV37BaselineForSubpackages verifies the I-03 clean Schema
// v37 InitImmediateDB baseline and task cascade deletes for subpackage tests.
func TestTC003_I03CleanV37BaselineForSubpackages(t *testing.T) {
	sqlDB, _ := e43InitV37(t, "v37.db")
	assert.Equal(t, 37, e43Count(t, sqlDB, `SELECT MAX(version) FROM schema_version`))
	assert.Equal(t, 1, e43Count(t, sqlDB, `PRAGMA foreign_keys`))
	var journalMode string
	require.NoError(t, sqlDB.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode))
	assert.Equal(t, "wal", strings.ToLower(journalMode))

	_, featID, t1ID := e43SeedBaseHierarchy(t, sqlDB)
	t2ID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-002', 'Control', 'todo')`, featID)
	docID := e43ExecID(t, sqlDB, `INSERT INTO documents (title, file_path) VALUES ('Doc', 'docs/d.md')`)

	for _, pair := range []struct {
		id  int64
		key string
	}{{t1ID, "T-E01-F01-001"}, {t2ID, "T-E01-F01-002"}} {
		e43ExecID(t, sqlDB, `INSERT INTO entity_documents (entity_type, entity_id, document_id) VALUES ('task', ?, ?)`, pair.id, docID)
		e43ExecID(t, sqlDB, `INSERT INTO work_sessions (entity_type, entity_key, task_id, started_at) VALUES ('task', ?, NULL, '2026-12-22 03:00:00')`, pair.key)
		e43ExecID(t, sqlDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'todo', 'development', '2026-12-22 03:00:00')`, pair.id)
	}

	e43ExecID(t, sqlDB, `DELETE FROM tasks WHERE id = ?`, t1ID)
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_documents WHERE entity_type='task' AND entity_id=?`, t1ID))
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM work_sessions WHERE entity_type='task' AND entity_key='T-E01-F01-001'`))
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, t1ID))

	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_documents WHERE entity_type='task' AND entity_id=?`, t2ID))
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM work_sessions WHERE entity_type='task' AND entity_key='T-E01-F01-002'`))
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, t2ID))
}

type e43EntitySeed struct {
	entityType models.EntityType
	id         int64
	key        string
}

func e43SeedAllNineEntities(t *testing.T, sqlDB *sql.DB, epicID, featID int64) []e43EntitySeed {
	t.Helper()
	otherTaskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-002', 'Target', 'todo')`, featID)
	bugID := e43ExecID(t, sqlDB, `INSERT INTO bugs (key, title) VALUES ('B001', 'Bug')`)
	ccID := e43ExecID(t, sqlDB, `INSERT INTO change_cards (key, title) VALUES ('CC-001', 'Change')`)
	tdID := e43ExecID(t, sqlDB, `INSERT INTO tech_debts (key, title) VALUES ('TD-001', 'Debt')`)
	qID := e43ExecID(t, sqlDB, `INSERT INTO questions (key, title, status, summary, requester) VALUES ('Q001', 'Question', 'open', 'sum', 'dev')`)
	ideaID := e43ExecID(t, sqlDB, `INSERT INTO ideas (key, title, created_date) VALUES ('I-001', 'Idea', '2026-12-22')`)
	sprintID := e43ExecID(t, sqlDB, `INSERT INTO sprints (key, name, start_date, end_date) VALUES ('S001', 'Sprint', '2026-01-01', '2026-01-14')`)

	seeds := []e43EntitySeed{
		{models.EntityTypeTask, otherTaskID, "T-E01-F01-002"},
		{models.EntityTypeFeature, featID, "E01-F01"},
		{models.EntityTypeEpic, epicID, "E01"},
		{models.EntityTypeBug, bugID, "B001"},
		{models.EntityTypeChange, ccID, "CC-001"},
		{models.EntityTypeTechDebt, tdID, "TD-001"},
		{models.EntityTypeQuestion, qID, "Q001"},
		{models.EntityTypeIdea, ideaID, "I-001"},
		{models.EntityTypeSprint, sprintID, "S001"},
	}
	require.Len(t, seeds, len(models.ValidEntityTypes))
	for _, s := range seeds {
		assert.True(t, models.ValidEntityTypes[s.entityType], "unexpected entity type %q", s.entityType)
	}
	return seeds
}

func e43SeedHubRelationships(t *testing.T, sqlDB *sql.DB, hubID int64, targets []e43EntitySeed) map[services.ViewerRelatedEntity]bool {
	t.Helper()
	// entity_relationships CHECK allows 'blocks' (not 'blocked_by'); incoming 'blocks' represents blocked-by semantics.
	relTypes := []models.EntityRelationshipType{models.EntityRelDependsOn, models.EntityRelBlocks, models.EntityRelRelatedTo}
	want := make(map[services.ViewerRelatedEntity]bool, len(targets)*2)
	ins := `INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES (?, ?, ?, ?, ?)`
	for i, tgt := range targets {
		outRel := relTypes[i%len(relTypes)]
		inRel := relTypes[(i+1)%len(relTypes)]
		e43ExecID(t, sqlDB, ins, "task", hubID, string(tgt.entityType), tgt.id, string(outRel))
		e43ExecID(t, sqlDB, ins, string(tgt.entityType), tgt.id, "task", hubID, string(inRel))
		want[services.ViewerRelatedEntity{Direction: "outgoing", RelationshipType: outRel, EntityType: tgt.entityType, EntityKey: tgt.key}] = true
		want[services.ViewerRelatedEntity{Direction: "incoming", RelationshipType: inRel, EntityType: tgt.entityType, EntityKey: tgt.key}] = true
	}
	return want
}

func e43NewViewerService(t *testing.T, sqlDB *sql.DB) *services.ViewerService {
	t.Helper()
	conn := dbconn.NewDB(sqlDB)
	return services.NewViewerService(
		epicrepo.NewEpicRepository(conn),
		featurerepo.NewFeatureRepository(conn),
		taskrepo.NewTaskRepository(conn),
		bugrepo.NewBugRepository(conn),
		ccrepo.NewChangeCardRepository(conn),
		ehrepo.NewEntityHistoryRepository(conn),
		workflow.NewService(t.TempDir()),
		nil,
		t.TempDir(),
		nil,
		nil,
	)
}

func e43AssertRelMap(t *testing.T, want map[services.ViewerRelatedEntity]bool, got []services.ViewerRelatedEntity) {
	t.Helper()
	gotMap := make(map[services.ViewerRelatedEntity]bool, len(got))
	for _, r := range got {
		assert.NotEmpty(t, r.EntityKey, "entity_key must be resolved for %+v", r)
		gotMap[r] = true
	}
	assert.Equal(t, want, gotMap)
}

func e43AssertFeatureTasksJSON(t *testing.T, resp *services.FeatureTasksResponse) {
	t.Helper()
	raw, err := json.Marshal(resp)
	require.NoError(t, err)

	var doc struct {
		Tasks []map[string]json.RawMessage `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))

	wantKeys := []string{"direction", "entity_key", "entity_type", "relationship_type"}
	var sawEmpty, sawHub bool
	for _, taskObj := range doc.Tasks {
		var key string
		require.NoError(t, json.Unmarshal(taskObj["key"], &key))
		if key == "T-E01-F01-EMPTY" {
			sawEmpty = true
			assert.JSONEq(t, "[]", string(taskObj["relationships"]), "TC-5.5 requires non-null empty relationships array")
		}
		if key != "T-E01-F01-001" {
			continue
		}
		sawHub = true
		var rels []map[string]any
		require.NoError(t, json.Unmarshal(taskObj["relationships"], &rels))
		assert.Len(t, rels, 18)
		for _, item := range rels {
			assert.Len(t, item, len(wantKeys))
			for _, k := range wantKeys {
				_, ok := item[k]
				assert.True(t, ok, "missing JSON key %q in %+v", k, item)
			}
		}
	}
	assert.True(t, sawEmpty && sawHub, "expected both T-E01-F01-EMPTY and T-E01-F01-001 in JSON response")
}

func e43AssertLegacyChangeCardIgnored(t *testing.T, sqlDB *sql.DB, featID, ccID int64) {
	t.Helper()
	negTaskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-NEG', 'Legacy', 'todo')`, featID)
	e43ExecID(t, sqlDB, `INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES ('task', ?, 'change_card', ?, 'related_to')`, negTaskID, ccID)
	var relJSON string
	require.NoError(t, sqlDB.QueryRow(`SELECT relationships_json FROM viewer_task_relationships WHERE task_id = ?`, negTaskID).Scan(&relJSON))
	var rels []services.ViewerRelatedEntity
	require.NoError(t, json.Unmarshal([]byte(relJSON), &rels))
	require.Len(t, rels, 1)
	assert.Empty(t, rels[0].EntityKey, "viewer_task_relationships must only resolve 'change', not 'change_card'")
}

// TestViewerTaskRelationships_AllNineEntityTypes re-verifies X-17 (E07-F39 AC-5
// and E27-F02 FeatureTasks) through real production callers across all 9
// models.ValidEntityTypes in both directions while leaving Hierarchy B017 intact.
func TestViewerTaskRelationships_AllNineEntityTypes(t *testing.T) {
	sqlDB, _ := e43InitV37(t, "x17.db")
	epicID, featID, hubID := e43SeedBaseHierarchy(t, sqlDB)
	e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-EMPTY', 'Empty', 'todo')`, featID)
	targets := e43SeedAllNineEntities(t, sqlDB, epicID, featID)
	want := e43SeedHubRelationships(t, sqlDB, hubID, targets)

	ctx := context.Background()
	tRepo := taskrepo.NewTaskRepository(dbconn.NewDB(sqlDB))
	listed, err := tRepo.ListWithViewerRelationships(ctx)
	require.NoError(t, err)
	var sawListHub, sawListEmpty bool
	for _, row := range listed {
		if row.Key == "T-E01-F01-001" {
			sawListHub = true
			var got []services.ViewerRelatedEntity
			require.NoError(t, json.Unmarshal([]byte(row.RelationshipsJSON), &got))
			e43AssertRelMap(t, want, got)
		}
		if row.Key == "T-E01-F01-EMPTY" {
			sawListEmpty = true
			assert.Equal(t, "[]", row.RelationshipsJSON)
		}
	}
	assert.True(t, sawListHub && sawListEmpty, "expected both hub and empty tasks in ListWithViewerRelationships")

	resp, err := e43NewViewerService(t, sqlDB).FeatureTasks(ctx, "E01-F01", services.FeatureTaskOptions{})
	require.NoError(t, err)
	for _, vt := range resp.Tasks {
		if vt.Key == "T-E01-F01-001" {
			e43AssertRelMap(t, want, vt.Relationships)
		}
		if vt.Key == "T-E01-F01-EMPTY" {
			assert.NotNil(t, vt.Relationships)
			assert.Empty(t, vt.Relationships)
		}
	}
	e43AssertFeatureTasksJSON(t, resp)
	e43AssertLegacyChangeCardIgnored(t, sqlDB, featID, targets[4].id)
}

// TestTC014_ListWithViewerRelationshipsSQLMetacharacters verifies SQL
// metacharacters round-trip verbatim through ListWithViewerRelationships.
func TestTC014_ListWithViewerRelationshipsSQLMetacharacters(t *testing.T) {
	sqlDB, _ := e43InitV37(t, "tc014.db")
	epicID := e43ExecID(t, sqlDB, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	featID := e43ExecID(t, sqlDB, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature', 'active')`, epicID)
	taskKey := `T-META' OR 1=1 --`
	bugKey := `B-META"; DROP TABLE tasks; --%_\\`
	taskTitle := `Title '; DROP TABLE tasks; -- %_\\`
	taskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, ?, ?, 'todo')`, featID, taskKey, taskTitle)
	bugID := e43ExecID(t, sqlDB, `INSERT INTO bugs (key, title) VALUES (?, ?)`, bugKey, taskTitle)
	e43ExecID(t, sqlDB, `INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES ('task', ?, 'bug', ?, 'related_to')`, taskID, bugID)

	rows, err := taskrepo.NewTaskRepository(dbconn.NewDB(sqlDB)).ListWithViewerRelationships(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, taskKey, rows[0].Key)
	assert.Equal(t, taskTitle, rows[0].Title)
	var rels []services.ViewerRelatedEntity
	require.NoError(t, json.Unmarshal([]byte(rows[0].RelationshipsJSON), &rels))
	require.Len(t, rels, 1)
	assert.Equal(t, bugKey, rels[0].EntityKey)
	assert.Equal(t, 1, e43Count(t, sqlDB, `SELECT COUNT(*) FROM tasks`))
}
