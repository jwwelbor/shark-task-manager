//go:build sqld

package contracts

import (
	"bytes"
	"context"
	"encoding/json"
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
}

type sqldProxyRecorder struct {
	mu                sync.Mutex
	queries           []string
	ddlHits           int
	schemaVersionHits int
}

func (r *sqldProxyRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = nil
	r.ddlHits = 0
	r.schemaVersionHits = 0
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

func (r *sqldProxyRecorder) snapshot() sqldProxySnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]string, len(r.queries))
	copy(cp, r.queries)
	return sqldProxySnapshot{
		queries:           cp,
		ddlHits:           r.ddlHits,
		schemaVersionHits: r.schemaVersionHits,
	}
}

func startSQLDCountingProxy(t *testing.T, libsqlURL string) (string, *sqldProxyRecorder) {
	t.Helper()
	parsed, err := url.Parse(libsqlURL)
	require.NoError(t, err)
	target := &url.URL{Scheme: "http", Host: parsed.Host}
	proxy := httputil.NewSingleHostReverseProxy(target)
	rec := &sqldProxyRecorder{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/v2/pipeline") {
			body, readErr := io.ReadAll(req.Body)
			if readErr == nil {
				rec.recordBody(body)
				req.Body = io.NopCloser(bytes.NewReader(body))
			}
		}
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

func assertSQLDWarmReopenBudget(t *testing.T, ctx context.Context, proxyLibSQLURL string, rec *sqldProxyRecorder) {
	t.Helper()
	seedRoot := writeSQLDSharkConfig(t, proxyLibSQLURL, false)
	seedDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: seedRoot})
	require.NoError(t, err)
	require.NoError(t, seedDB.Close())

	rec.reset()
	warmRoot := writeSQLDSharkConfig(t, proxyLibSQLURL, true)
	warmDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: warmRoot})
	require.NoError(t, err)
	defer func() { _ = warmDB.Close() }()

	snap := rec.snapshot()
	schemaQueries := make([]string, 0, len(snap.queries))
	for _, q := range snap.queries {
		if strings.EqualFold(strings.TrimSpace(q), "SELECT 1") {
			continue
		}
		schemaQueries = append(schemaQueries, q)
	}
	assert.GreaterOrEqual(t, snap.schemaVersionHits, 1, "expected >= 1 schema_version query, got queries: %v", snap.queries)
	assert.LessOrEqual(t, len(schemaQueries), 2, "expected <= 2 schema/health queries in ApplySchemaIfNeeded, got: %v", schemaQueries)
	assert.Equal(t, 0, snap.ddlHits, "expected 0 DDL statements on warm reopen, got queries: %v", snap.queries)
}

func assertSQLDDualModeReconcile(t *testing.T, ctx context.Context) {
	t.Helper()
	for _, tc := range []struct {
		name           string
		skipMigrations bool
	}{
		{name: "skip_migrations_false", skipMigrations: false},
		{name: "skip_migrations_true", skipMigrations: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawDB, libsqlURL := startContractSQLD(t)
			require.NoError(t, db.ApplySchemaAndMigrations(rawDB))
			taskID := e43F02SeedInterveningLegacyTH(t, rawDB)
			assert.Equal(t, 4, e43Count(t, rawDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))

			projectRoot := writeSQLDSharkConfig(t, libsqlURL, tc.skipMigrations)
			first, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: projectRoot})
			require.NoError(t, err)
			e43F02AssertReconciled(t, first.DB, taskID)
			require.NoError(t, first.Close())

			retry, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: projectRoot})
			require.NoError(t, err)
			defer func() { _ = retry.Close() }()
			e43F02AssertReconciled(t, retry.DB, taskID)
		})
	}
}

// TestSQLD_TC002_I02_F03TursoWarmReopenAndReconcile verifies TC-F03-008
// (live pool limit), TC-F03-011 (warm reopen budget and dual-mode
// reconciliation), and I-02 through dbinit.Init against ephemeral sqld 0.24.32.
func TestSQLD_TC002_I02_F03TursoWarmReopenAndReconcile(t *testing.T) {
	ctx := context.Background()

	t.Run("LivePoolLimit_And_WarmReopen", func(t *testing.T) {
		_, libsqlURL := startContractSQLD(t)
		proxyURL, rec := startSQLDCountingProxy(t, libsqlURL)
		assertSQLDLivePoolLimit(t, ctx, proxyURL)
		assertSQLDWarmReopenBudget(t, ctx, proxyURL, rec)
	})

	t.Run("DualMode_Reconciliation", func(t *testing.T) {
		assertSQLDDualModeReconcile(t, ctx)
	})
}
