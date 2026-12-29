//go:build sqld

package contracts

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
)

type sqldPipelinePayload struct {
	Requests []struct {
		Type string `json:"type"`
		Stmt struct {
			SQL string `json:"sql"`
		} `json:"stmt"`
	} `json:"requests"`
}

type sqldProxySnapshot struct {
	queries           []string
	ddlHits           int
	schemaVersionHits int
	rowsRead          int64
}

type sqldProxyRecorder struct {
	mu                sync.Mutex
	queries           []string
	ddlHits           int
	schemaVersionHits int
	rowsRead          int64
}

func (r *sqldProxyRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = nil
	r.ddlHits = 0
	r.schemaVersionHits = 0
	r.rowsRead = 0
}

func (r *sqldProxyRecorder) record(query string) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return
	}
	upper := strings.ToUpper(trimmed)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, trimmed)
	if strings.HasPrefix(upper, "CREATE ") || strings.HasPrefix(upper, "ALTER ") || strings.HasPrefix(upper, "DROP ") {
		r.ddlHits++
	}
	if strings.Contains(upper, "SCHEMA_VERSION") {
		r.schemaVersionHits++
	}
}

func (r *sqldProxyRecorder) recordBody(body []byte) {
	var payload sqldPipelinePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return
	}
	for _, req := range payload.Requests {
		if req.Type == "close" {
			continue
		}
		r.record(req.Stmt.SQL)
	}
}

// recordResponse adds up the rows_read that sqld reports for each statement.
func (r *sqldProxyRecorder) recordResponse(resp *http.Response) error {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	var payload struct {
		Results []struct {
			Response struct {
				Result struct {
					RowsRead int64 `json:"rows_read"`
				} `json:"result"`
			} `json:"response"`
		} `json:"results"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil // not a pipeline response
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, res := range payload.Results {
		r.rowsRead += res.Response.Result.RowsRead
	}
	return nil
}

func (r *sqldProxyRecorder) snapshot() sqldProxySnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]string, len(r.queries))
	copy(cp, r.queries)
	return sqldProxySnapshot{
		queries:           cp,
		ddlHits:           r.ddlHits,
		schemaVersionHits: r.schemaVersionHits,
		rowsRead:          r.rowsRead,
	}
}

func startSQLDCountingProxy(t *testing.T, libsqlURL string) (string, *sqldProxyRecorder) {
	t.Helper()
	parsed, err := url.Parse(libsqlURL)
	require.NoError(t, err)
	target := &url.URL{Scheme: "http", Host: parsed.Host}
	proxy := httputil.NewSingleHostReverseProxy(target)
	rec := &sqldProxyRecorder{}
	proxy.ModifyResponse = rec.recordResponse

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/v2/pipeline") {
			body, readErr := io.ReadAll(req.Body)
			if readErr == nil {
				rec.recordBody(body)
				req.Body = io.NopCloser(bytes.NewReader(body))
			}
		}
		req.Header.Del("Accept-Encoding") // keep responses readable for recordResponse
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)

	proxyLibSQLURL := "libsql://" + strings.TrimPrefix(srv.URL, "http://") + "?tls=0"
	return proxyLibSQLURL, rec
}

func assertSQLDLivePoolLimit(t *testing.T, ctx context.Context, proxyLibSQLURL string) {
	t.Helper()
	drv := db.NewTursoDriver()
	require.NoError(t, drv.Connect(ctx, proxyLibSQLURL))
	defer func() { _ = drv.Close() }()

	sqlDB, err := drv.GetSQLDB()
	require.NoError(t, err)

	var one int
	require.NoError(t, sqlDB.QueryRowContext(ctx, "SELECT 1").Scan(&one))
	assert.Equal(t, 1, one)
	assert.Equal(t, 10, sqlDB.Stats().MaxOpenConnections)
}

// warmOpenRowsRead opens the project once and returns the rows sqld read for it.
// Turso bills on that number, not on the number of queries.
func warmOpenRowsRead(t *testing.T, proxyLibSQLURL string, rec *sqldProxyRecorder, skipMigrations bool) int64 {
	t.Helper()
	root := writeSQLDSharkConfig(t, proxyLibSQLURL, skipMigrations)
	rec.reset()
	warmDB, err := dbinit.Init(context.Background(), dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	require.NoError(t, warmDB.Close())
	snap := rec.snapshot()
	assert.GreaterOrEqual(t, snap.schemaVersionHits, 1, "queries: %v", snap.queries)
	assert.Zero(t, snap.ddlHits, "queries: %v", snap.queries)
	return snap.rowsRead
}

// assertSQLDWarmReopenBudget guards B130: startup once compared every history
// row on each command and used up a monthly Turso quota in about 1,350 commands.
func assertSQLDWarmReopenBudget(t *testing.T, sqlDB *sql.DB, proxyLibSQLURL string, rec *sqldProxyRecorder) {
	t.Helper()
	require.NoError(t, db.ApplySchemaAndMigrations(sqlDB))
	checkedBefore := warmOpenRowsRead(t, proxyLibSQLURL, rec, false)
	require.Positive(t, checkedBefore, "the proxy must see rows_read")

	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	numbers := `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500) `
	e43ExecID(t, sqlDB, numbers+`INSERT INTO task_history (task_id, old_status, new_status, timestamp) SELECT ?, 's' || (i - 1), 's' || i, datetime('2026-12-22', '+' || i || ' minutes') FROM n`, taskID)
	e43ExecID(t, sqlDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) SELECT 'task', task_id, old_status, new_status, timestamp FROM task_history`)
	e43ExecID(t, sqlDB, numbers+`INSERT INTO schema_version (version) SELECT 36 FROM n`)
	e43ExecID(t, sqlDB, `INSERT INTO schema_version (version) VALUES (?)`, db.CurrentSchemaVersion)

	assert.LessOrEqual(t, warmOpenRowsRead(t, proxyLibSQLURL, rec, true), int64(1), "skip_migrations must read only the version row")
	assert.LessOrEqual(t, warmOpenRowsRead(t, proxyLibSQLURL, rec, false), checkedBefore, "startup cost must not grow with stored rows")
}

// TestSQLD_TC002_I02_F03TursoWarmReopen verifies TC-F03-008 (live pool limit)
// and TC-F03-011 (warm reopen budget) through dbinit.Init against ephemeral
// sqld 0.24.32.
func TestSQLD_TC002_I02_F03TursoWarmReopen(t *testing.T) {
	sqlDB, libsqlURL := startContractSQLD(t)
	proxyURL, rec := startSQLDCountingProxy(t, libsqlURL)
	assertSQLDLivePoolLimit(t, context.Background(), proxyURL)
	assertSQLDWarmReopenBudget(t, sqlDB, proxyURL, rec)
}

// TestSQLD_B130_SkipMigrationsControlsRepair pins what the flag means on Turso:
// true reads only the version, false also repairs structural drift.
func TestSQLD_B130_SkipMigrationsControlsRepair(t *testing.T) {
	sqlDB, libsqlURL := startContractSQLD(t)
	require.NoError(t, db.ApplySchemaAndMigrations(sqlDB))
	_, err := sqlDB.Exec(`DROP VIEW task_display_data`)
	require.NoError(t, err)

	for _, tc := range []struct {
		skipMigrations bool
		wantViews      int
	}{{true, 0}, {false, 1}} {
		t.Run(fmt.Sprintf("skip_migrations_%t", tc.skipMigrations), func(t *testing.T) {
			root := writeSQLDSharkConfig(t, libsqlURL, tc.skipMigrations)
			repoDB, err := dbinit.Init(context.Background(), dbinit.Options{ProjectRoot: root})
			require.NoError(t, err)
			assert.Equal(t, tc.wantViews, e43Count(t, repoDB.DB, `SELECT COUNT(*) FROM sqlite_master WHERE type='view' AND name='task_display_data'`))
			require.NoError(t, repoDB.Close())
		})
	}
}
