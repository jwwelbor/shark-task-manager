package contracts

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
)

type e43F03QuerySnapshot struct {
	queries           []string
	ddlHits           int
	schemaVersionHits int
}

type e43F03QueryLog struct {
	mu                sync.Mutex
	queries           []string
	ddlHits           int
	schemaVersionHits int
}

func (l *e43F03QueryLog) record(query string) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return
	}
	upper := strings.ToUpper(trimmed)
	if strings.HasPrefix(upper, "PRAGMA ") {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.queries = append(l.queries, trimmed)
	if strings.HasPrefix(upper, "CREATE ") || strings.HasPrefix(upper, "ALTER ") || strings.HasPrefix(upper, "DROP ") {
		l.ddlHits++
	}
	if strings.Contains(upper, "SCHEMA_VERSION") {
		l.schemaVersionHits++
	}
}

func (l *e43F03QueryLog) snapshot() e43F03QuerySnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	cp := make([]string, len(l.queries))
	copy(cp, l.queries)
	return e43F03QuerySnapshot{
		queries:           cp,
		ddlHits:           l.ddlHits,
		schemaVersionHits: l.schemaVersionHits,
	}
}

type e43F03CountConnector struct {
	drv driver.Driver
	dsn string
	log *e43F03QueryLog
}

func (c e43F03CountConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &e43F03CountConn{Conn: conn, log: c.log}, nil
}

func (c e43F03CountConnector) Driver() driver.Driver { return c.drv }

type e43F03CountConn struct {
	driver.Conn
	log *e43F03QueryLog
}

func (c *e43F03CountConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.log.record(q)
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, q, args)
	}
	return nil, driver.ErrSkip
}

func (c *e43F03CountConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	c.log.record(q)
	if ec, ok := c.Conn.(driver.ExecerContext); ok {
		return ec.ExecContext(ctx, q, args)
	}
	return nil, driver.ErrSkip
}

func e43F03WriteSharkConfig(t *testing.T, dir, content string) string {
	t.Helper()
	cfgPath := filepath.Join(dir, ".sharkconfig.json")
	require.NoError(t, os.WriteFile(cfgPath, []byte(content), 0o644))
	return cfgPath
}

func e43F03SQLiteDriver(t *testing.T) driver.Driver {
	t.Helper()
	probe, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	drv := probe.Driver()
	_ = probe.Close()
	return drv
}

func assertF03LocalWarmReopenBudget(t *testing.T, ctx context.Context) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "warm.db")
	e43F03WriteSharkConfig(t, dir, fmt.Sprintf(`{"database":{"backend":"local","url":%q}}`, dbPath))

	seedDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: dir})
	require.NoError(t, err)
	require.NoError(t, seedDB.Close())

	drv := e43F03SQLiteDriver(t)
	log := &e43F03QueryLog{}
	restore := db.SetImmediateDBOpenerForTesting(func(dsn string) (*sql.DB, error) {
		return sql.OpenDB(e43F03CountConnector{drv: drv, dsn: dsn, log: log}), nil
	})
	defer restore()

	reopened, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: dir})
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	snap := log.snapshot()
	assert.GreaterOrEqual(t, snap.schemaVersionHits, 1, "expected >= 1 schema_version query, got queries: %v", snap.queries)
	assert.LessOrEqual(t, len(snap.queries), 2, "expected <= 2 non-PRAGMA queries in ApplySchemaIfNeeded, got: %v", snap.queries)
	assert.Equal(t, 0, snap.ddlHits, "expected 0 DDL statements on warm reopen, got queries: %v", snap.queries)
}

func assertF03ConfigLoaderEquivalence(t *testing.T, ctx context.Context) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "equiv.db")
	cfgPath := e43F03WriteSharkConfig(t, dir, fmt.Sprintf(`{"database":{"backend":"local","url":%q}}`, dbPath))

	cfgFallback, err := dbinit.LoadDatabaseConfig(cfgPath, dir, dbinit.LoadConfigOptions{FallbackOnLoadError: true})
	require.NoError(t, err)
	cfgStrict, err := dbinit.LoadDatabaseConfig(cfgPath, dir, dbinit.LoadConfigOptions{FallbackOnLoadError: false})
	require.NoError(t, err)
	assert.Equal(t, cfgFallback, cfgStrict)

	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: dir})
	require.NoError(t, err)
	require.NoError(t, repoDB.Close())

	cliDB, err := cli.InitializeDatabaseFromConfig(ctx, cfgPath)
	require.NoError(t, err)
	require.NoError(t, cliDB.Ping(ctx))
	require.NoError(t, cliDB.Close())
}

func assertF03EmbeddedReplicaRejected(t *testing.T, ctx context.Context) {
	t.Helper()
	cases := []struct {
		name     string
		backend  string
		override bool
	}{
		{name: "dbpath_unset", backend: "local", override: false},
		{name: "dbpath_set", backend: "local", override: true},
		{name: "backend_empty", backend: "", override: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "replica.db")
			e43F03WriteSharkConfig(t, dir, fmt.Sprintf(`{"database":{"backend":%q,"url":%q,"embedded_replica":true}}`, tc.backend, dbPath))
			opts := dbinit.Options{ProjectRoot: dir}
			if tc.override {
				opts.DBPath = filepath.Join(dir, "override.db")
			}
			repoDB, err := dbinit.Init(ctx, opts)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "embedded_replica")
			assert.Nil(t, repoDB)
		})
	}
}

// TestTC002_I02_F03DBInitWarmReopenAndEquivalence verifies I-02 / TC-F03-010 /
// TC-F03-012 and embedded_replica rejection through dbinit.Init.
// Do not call t.Parallel(): SetImmediateDBOpenerForTesting mutates a package-level var.
func TestTC002_I02_F03DBInitWarmReopenAndEquivalence(t *testing.T) {
	e43F02ClearDBEnv(t)
	ctx := context.Background()

	t.Run("LocalSQLite_WarmReopen_Budget", func(t *testing.T) {
		assertF03LocalWarmReopenBudget(t, ctx)
	})
	t.Run("ConfigLoader_Equivalence_Local", func(t *testing.T) {
		assertF03ConfigLoaderEquivalence(t, ctx)
	})
	t.Run("EmbeddedReplica_Rejected", func(t *testing.T) {
		assertF03EmbeddedReplicaRejected(t, ctx)
	})
}
