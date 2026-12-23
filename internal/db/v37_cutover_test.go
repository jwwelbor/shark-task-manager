package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openUpgradedV36ViaSeam(t *testing.T, seam func(*sql.DB) error) *sql.DB {
	t.Helper()
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	require.NoError(t, seam(sqlDB))
	return sqlDB
}

func assertMasterMapsIdentical(t *testing.T, fresh, upgraded map[string]string) {
	t.Helper()
	for k, fSQL := range fresh {
		uSQL, ok := upgraded[k]
		if !ok {
			t.Errorf("object %s present in fresh v37 but missing in upgraded v36", k)
			continue
		}
		if fSQL != uSQL {
			t.Errorf("SQL mismatch for %s:\n  fresh:    %s\n  upgraded: %s", k, fSQL, uSQL)
		}
	}
	for k := range upgraded {
		if _, ok := fresh[k]; !ok {
			t.Errorf("object %s present in upgraded v36 but missing in fresh v37", k)
		}
	}
}

func TestV37Parity_FreshVsUpgradedV36(t *testing.T) {
	freshDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "fresh.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = freshDB.Close() })
	freshMaster := readSQLiteMasterEntries(t, freshDB)

	t.Run("via_ApplySchemaAndMigrations", func(t *testing.T) {
		upDB := openUpgradedV36ViaSeam(t, ApplySchemaAndMigrations)
		upMaster := readSQLiteMasterEntries(t, upDB)
		assertMasterMapsIdentical(t, freshMaster, upMaster)
		assertLegacyObjectsAbsent(t, upMaster)
		assertIntegrityAndFKClean(t, upDB)

		var maxVer, thCount, ehCols int
		require.NoError(t, upDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
		require.NoError(t, upDB.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&thCount))
		require.NoError(t, upDB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('entity_history')`).Scan(&ehCols))
		assert.Equal(t, 37, maxVer)
		assert.Equal(t, 2, thCount, "original task_history rows must remain unmodified")
		assert.Equal(t, 10, ehCols, "entity_history must retain exactly 10 columns")

		require.NoError(t, ApplySchemaAndMigrations(upDB))
		assertMasterMapsIdentical(t, upMaster, readSQLiteMasterEntries(t, upDB))
	})

	t.Run("via_ApplySchemaIfNeeded", func(t *testing.T) {
		upDB := openUpgradedV36ViaSeam(t, func(d *sql.DB) error {
			applied, aErr := ApplySchemaIfNeeded(d)
			require.True(t, applied, "ApplySchemaIfNeeded must upgrade v36 to v37")
			return aErr
		})
		assertMasterMapsIdentical(t, freshMaster, readSQLiteMasterEntries(t, upDB))
		assertIntegrityAndFKClean(t, upDB)

		applied, aErr := ApplySchemaIfNeeded(upDB)
		require.NoError(t, aErr)
		assert.False(t, applied, "healthy upgraded v37 must skip repair")
	})
}

func TestTC006a_ChangeCardsFKRebuildViaApplySchemaAndMigrations(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	t1, t2 := seedChangeCardIsolationRows(t, sqlDB)
	_, err := sqlDB.Exec(`CREATE VIEW custom_cc_view AS SELECT id, key FROM change_cards`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	assertChangeCardsSchemaAndViews(t, sqlDB)
	assertChangeCardFKDeleteIsolation(t, sqlDB, t1, t2)

	var maxVer int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	assert.Equal(t, 37, maxVer)
}

type dsnOpenConnector struct {
	drv     driver.Driver
	dsn     string
	queries *atomic.Int64
	failFn  func(query string) error
}

func (c dsnOpenConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &interceptConn{Conn: conn, queries: c.queries, failFn: c.failFn}, nil
}

func (c dsnOpenConnector) Driver() driver.Driver { return c.drv }

type interceptConn struct {
	driver.Conn
	queries *atomic.Int64
	failFn  func(query string) error
}

func (c *interceptConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.queries != nil {
		c.queries.Add(1)
	}
	if c.failFn != nil {
		if err := c.failFn(query); err != nil {
			return nil, err
		}
	}
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func (c *interceptConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.queries != nil {
		c.queries.Add(1)
	}
	if c.failFn != nil {
		if err := c.failFn(query); err != nil {
			return nil, err
		}
	}
	if ec, ok := c.Conn.(driver.ExecerContext); ok {
		return ec.ExecContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func openInterceptedSQLite(t *testing.T, dbPath string, failFn func(string) error) (*sql.DB, *atomic.Int64) {
	t.Helper()
	probe, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	drv := probe.Driver()
	_ = probe.Close()

	var count atomic.Int64
	sqlDB := sql.OpenDB(dsnOpenConnector{
		drv:     drv,
		dsn:     SQLiteImmediateDSN(dbPath),
		queries: &count,
		failFn:  failFn,
	})
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, &count
}

func TestApplySchemaAndMigrations_MaxOpenConnsOneNoDeadlock(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "maxone.db")
	seedDB := openRawTempSQLiteAtPath(t, dbPath)
	seedPopulatedV36Fixture(t, seedDB)
	require.NoError(t, seedDB.Close())

	oneDB, count := openInterceptedSQLite(t, dbPath, nil)
	oneDB.SetMaxOpenConns(1)
	oneDB.SetMaxIdleConns(1)

	done := make(chan error, 1)
	go func() { done <- ApplySchemaAndMigrations(oneDB) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("ApplySchemaAndMigrations deadlocked under MaxOpenConns(1)")
	}
	assert.Equal(t, 1, oneDB.Stats().MaxOpenConnections, "MaxOpenConns must remain 1 (no uncapping to 0)")

	count.Store(0)
	applied, err := ApplySchemaIfNeeded(oneDB)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.LessOrEqual(t, count.Load(), int64(2), "healthy warm ApplySchemaIfNeeded must use <= 2 SQL queries")
}

func openRawTempSQLiteAtPath(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	sqlDB, err := sql.Open("sqlite", dbPath+"?_foreign_keys=on")
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	_, err = sqlDB.Exec("PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	return sqlDB
}

func TestTC011_LegacyV34RunsOnlyLaterMigrations(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	_, err := sqlDB.Exec(`DELETE FROM schema_version`)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(sqlDB, 34))
	_, err = sqlDB.Exec(`DROP TABLE IF EXISTS sprint_admission_overrides`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`DROP TABLE IF EXISTS sprint_goal_reviews`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	for _, tbl := range []string{"sprint_admission_overrides", "sprint_goal_reviews"} {
		exists, tErr := tableExists(sqlDB, tbl)
		require.NoError(t, tErr)
		assert.True(t, exists, "v35 table %s must be created when upgrading from v34", tbl)
	}
	var maxVer int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	assert.Equal(t, 37, maxVer)
}

func TestSchemaV37_ExhaustivenessGuards(t *testing.T) {
	require.NotEmpty(t, versionedMigrations)
	prev := 0
	for _, m := range versionedMigrations {
		assert.Greater(t, m.version, prev, "versionedMigrations must be strictly ascending: v%d (%s)", m.version, m.name)
		assert.NotEmpty(t, m.name)
		assert.NotNil(t, m.up)
		prev = m.version
	}
	assert.Equal(t, CurrentSchemaVersion, prev, "final versioned migration must equal CurrentSchemaVersion")

	for _, key := range schemaHealthKeys {
		assert.True(t, strings.Contains(schemaHealthQuery, "'"+key+"'"), "schemaHealthQuery missing key %q", key)
		var state schemaHealthState
		state.record(key)
		assert.NotEqual(t, schemaHealthState{}, state, "needsSchemaRepair state.record must handle key %q", key)
	}
	assert.True(t, (schemaHealthState{unmigratedTaskHistory: true}).needsRepair())

	fresh := openBaselineV37DB(t)
	sigMap := make(map[string]string, len(baselineTableColumnSignatures))
	for _, ts := range baselineTableColumnSignatures {
		sigMap[ts.table] = ts.sig
	}
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_search_fts" {
			continue
		}
		tbl := strings.TrimPrefix(stmt.name, "table ")
		want, ok := sigMap[tbl]
		require.True(t, ok, "baselineTableColumnSignatures missing %q", tbl)
		var got string
		err := fresh.QueryRow(
			`SELECT COALESCE(group_concat(cid || ':' || LOWER(name) || ':' || "notnull" || ':' || pk, ','), '')
			 FROM (SELECT cid, name, "notnull", pk FROM pragma_table_info(?) ORDER BY cid)`, tbl,
		).Scan(&got)
		require.NoError(t, err, "query signature for %s", tbl)
		assert.Equal(t, want, got, "signature drift for %s", tbl)
	}
	state, missingTable, err := inspectSchemaHealth(fresh)
	require.NoError(t, err)
	assert.False(t, missingTable, "fresh baseline v37 must not report missing table")
	assert.False(t, state.driftedTableDDL, "fresh baseline v37 must not report drifted_table_ddl")
	assert.False(t, state.needsRepair(), "fresh baseline v37 must be healthy")

	assertBaselineArtifactTargetsExhaustive(t)
}

func assertBaselineArtifactTargetsExhaustive(t *testing.T) {
	t.Helper()
	artifactTables := expectedBaselineArtifactTables()
	baselineTbls := nonFTSBaselineTableSet()
	compatViews := make(map[string]bool, len(baselineCompatViewStatements()))
	for _, v := range baselineCompatViewStatements() {
		compatViews[strings.ToLower(strings.TrimPrefix(v.name, "view "))] = true
	}
	assert.Equal(t, len(baselineIndexStatements())+len(baselineTriggerStatements()), len(artifactTables))
	for key, tbl := range artifactTables {
		ok := baselineTbls[tbl] || (strings.HasPrefix(key, "trigger:") && compatViews[tbl])
		assert.True(t, ok, "artifact %s maps to non-baseline target %q", key, tbl)
	}
	for _, tbl := range append(append([]string(nil), legacyV36TablesToDrop...), "task_search_fts") {
		assert.Contains(t, schemaHealthQuery, "'"+tbl+"'", "schemaHealthQuery missing retired table %q", tbl)
	}
}
