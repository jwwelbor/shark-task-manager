package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openFreshV37LocalReference(t *testing.T) map[string]string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "fresh-v37.db")
	sqlDB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return readSQLiteMasterEntries(t, sqlDB)
}

func connectTursoSim(t *testing.T, serverURL string) *sql.DB {
	t.Helper()
	drv := NewTursoDriver()
	require.NoError(t, drv.Connect(context.Background(), serverURL))
	t.Cleanup(func() { _ = drv.Close() })
	sqlDB, err := drv.GetSQLDB()
	require.NoError(t, err)
	return sqlDB
}

func TestTursoHTTPConn_V36ToV37MigrationAndFastPath(t *testing.T) {
	freshEntries := openFreshV37LocalReference(t)
	sim, _ := startTursoCloudSimulator(t)
	seedPopulatedV36Fixture(t, sim.db)

	sqlDB := connectTursoSim(t, sim.server.URL)

	applied, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err, "ApplySchemaIfNeeded must upgrade populated v36 over stateless Hrana v2")
	assert.True(t, applied)

	var ver int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&ver))
	assert.Equal(t, CurrentSchemaVersion, ver)

	upgradedEntries := readSQLiteMasterEntries(t, sqlDB)
	assertLegacyObjectsAbsent(t, upgradedEntries)
	var thCount, ehBackfilled int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&thCount))
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND to_status IN ('in_progress', 'review')`).Scan(&ehBackfilled))
	assert.Equal(t, 2, thCount)
	assert.Equal(t, 2, ehBackfilled)
	assertCompatViewsAndChangeCardFKs(t, sqlDB, upgradedEntries)
	assertIntegrityAndFKClean(t, sqlDB)

	require.Equal(t, len(freshEntries), len(upgradedEntries), "sqlite_master entry count mismatch")
	for name, wantSQL := range freshEntries {
		assert.Equal(t, wantSQL, upgradedEntries[name], "sqlite_master SQL mismatch for %s", name)
	}

	appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err, "second ApplySchemaIfNeeded fast path must succeed")
	assert.False(t, appliedAgain)
}

func TestTursoHTTPConn_V37MidMigrationRollbackRestoresFK(t *testing.T) {
	sim, _ := startTursoCloudSimulator(t)
	seedPopulatedV36Fixture(t, sim.db)
	_, err := sim.db.Exec(`CREATE TRIGGER abort_v37_sim BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'injected sim failure'); END`)
	require.NoError(t, err)

	sqlDB := connectTursoSim(t, sim.server.URL)

	applied, err := ApplySchemaIfNeeded(sqlDB)
	require.Error(t, err)
	assert.False(t, applied)
	assert.Contains(t, err.Error(), "injected sim failure")

	var ver int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&ver))
	assert.Equal(t, 36, ver, "failed migration must roll back to v36")

	var fk int
	require.NoError(t, sqlDB.QueryRow(`PRAGMA foreign_keys`).Scan(&fk))
	assert.Equal(t, 1, fk, "PRAGMA foreign_keys must remain ON after rollback")
}

func TestTursoHTTPConn_PooledAndConcurrentQueries(t *testing.T) {
	sim, _ := startTursoCloudSimulator(t)
	sqlDB := connectTursoSim(t, sim.server.URL)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))

	_, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Seed', 'active', 'medium')`)
	require.NoError(t, err)

	for i := 0; i < 25; i++ {
		var key string
		require.NoError(t, sqlDB.QueryRow(`SELECT key FROM epics WHERE key = 'E01'`).Scan(&key))
		assert.Equal(t, "E01", key)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 10)
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			tx, txErr := sqlDB.Begin()
			if txErr != nil {
				errCh <- txErr
				return
			}
			var count int
			if qErr := tx.QueryRow(`SELECT COUNT(*) FROM epics`).Scan(&count); qErr != nil {
				_ = tx.Rollback()
				errCh <- qErr
				return
			}
			if id%2 == 0 {
				if cErr := tx.Commit(); cErr != nil {
					errCh <- cErr
				}
				return
			}
			if rErr := tx.Rollback(); rErr != nil {
				errCh <- rErr
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Errorf("concurrent query/tx error: %v", e)
	}
}

func TestTursoHTTPConn_PinnedConnFKOffWorkflow(t *testing.T) {
	sim, _ := startTursoCloudSimulator(t)
	_, err := sim.db.Exec(`
		CREATE TABLE parent_t (id INTEGER PRIMARY KEY);
		CREATE TABLE child_t (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent_t(id));
	`)
	require.NoError(t, err)

	sqlDB := connectTursoSim(t, sim.server.URL)
	ctx := context.Background()
	conn, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	var fk int
	require.NoError(t, conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk))
	assert.Equal(t, 1, fk)

	stmt, err := conn.PrepareContext(ctx, `SELECT COUNT(*) FROM parent_t`)
	require.NoError(t, err)
	var cnt int
	require.NoError(t, stmt.QueryRowContext(ctx).Scan(&cnt))
	assert.Equal(t, 0, cnt)
	require.NoError(t, stmt.Close())

	_, err = conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)

	require.NoError(t, conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk))
	assert.Equal(t, 0, fk)

	_, err = conn.ExecContext(ctx, `INSERT INTO child_t (id, parent_id) VALUES (?, ?)`, 1, 999)
	require.NoError(t, err, "parameterized orphan insert must succeed while FK=OFF on pinned conn")

	_, err = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	require.NoError(t, err)

	require.NoError(t, conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk))
	assert.Equal(t, 1, fk)
}

func TestTursoHTTPConn_PragmaHelpers(t *testing.T) {
	isToggle, enable := parseSinglePragmaForeignKeysToggle("  pragma  foreign_keys = OFF ; ")
	assert.True(t, isToggle)
	assert.False(t, enable)

	isToggle, enable = parseSinglePragmaForeignKeysToggle("PRAGMA foreign_keys = 1")
	assert.True(t, isToggle)
	assert.True(t, enable)

	isToggle, _ = parseSinglePragmaForeignKeysToggle("PRAGMA foreign_keys = OFF; SELECT 1")
	assert.False(t, isToggle)

	assert.True(t, isSinglePragmaForeignKeysRead(" PRAGMA foreign_keys; "))
	assert.False(t, isSinglePragmaForeignKeysRead("PRAGMA foreign_keys = OFF"))
	assert.False(t, isSinglePragmaForeignKeysRead("PRAGMA foreign_keys; SELECT 1"))
}

func TestTursoHTTPConn_InvalidAfterFailedCommitAndNoMidTxRetry(t *testing.T) {
	sim, _ := startTursoCloudSimulator(t)
	_, err := sim.db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)

	sqlDB := connectTursoSim(t, sim.server.URL)
	ctx := context.Background()
	conn, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	tx, err := conn.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO items (id) VALUES (1)`)
	require.NoError(t, err)

	// Expire active server baton mid-transaction: statement must fail without retry.
	sim.closeAllStreams()
	_, err = tx.ExecContext(ctx, `INSERT INTO items (id) VALUES (2)`)
	require.Error(t, err)
	require.Error(t, tx.Commit())

	err = conn.PingContext(ctx)
	require.ErrorIs(t, err, sql.ErrConnDone)

	// Direct checkReady guard also refuses reuse after invalidation (e.g. non-ErrBadConn COMMIT failure).
	inv := &tursoHTTPConn{invalid: true}
	require.ErrorIs(t, inv.Ping(ctx), sql.ErrConnDone)
	inv.inner = nil
	inv.closed = false
	require.ErrorIs(t, inv.checkReady(), sql.ErrConnDone)
	inv.inner = fakeDriverConn{}
	require.ErrorIs(t, inv.checkReady(), driver.ErrBadConn)

	// Pool recovers on a fresh connection and neither row persisted.
	var count int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&count))
	assert.Equal(t, 0, count)
}

type fakeDriverConn struct{ driver.Conn }
