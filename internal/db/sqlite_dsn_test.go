package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLiteImmediateDSN_CanonicalParams(t *testing.T) {
	t.Parallel()
	const full = "_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	cases := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"whitespace only", "   \t  ", ""},
		{"plain path", "/tmp/shark.db", "/tmp/shark.db?" + full},
		{"trimmed path", "  /tmp/shark.db  ", "/tmp/shark.db?" + full},
		{"existing mode param", "/tmp/shark.db?mode=rwc", "/tmp/shark.db?mode=rwc&" + full},
		{"already canonical", "/tmp/shark.db?" + full, "/tmp/shark.db?" + full},
		{"preserves explicit overrides", "/tmp/shark.db?_txlock=deferred&_time_format=unix&_pragma=busy_timeout(1000)",
			"/tmp/shark.db?_txlock=deferred&_time_format=unix&_pragma=busy_timeout(1000)&_foreign_keys=on&_pragma=foreign_keys(1)"},
		{"preserves uri fragment", "file:/tmp/shark.db?mode=rwc#frag", "file:/tmp/shark.db?mode=rwc&" + full + "#frag"},
		{"uppercase FILE uri with fragment", "FILE:/tmp/shark.db?mode=rwc#frag", "FILE:/tmp/shark.db?mode=rwc&" + full + "#frag"},
		{"literal hash in plain path", "/tmp/subtest#02/shark.db", "/tmp/subtest#02/shark.db?" + full},
		{"percent-encoded pragma", "/tmp/shark.db?_pragma=busy_timeout%281000%29",
			"/tmp/shark.db?_pragma=busy_timeout%281000%29&_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=foreign_keys(1)"},
		{"equals pragma delimiter", "/tmp/shark.db?_pragma=busy_timeout=1000",
			"/tmp/shark.db?_pragma=busy_timeout=1000&_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=foreign_keys(1)"},
		{"space pragma delimiter", "/tmp/shark.db?_pragma=busy_timeout 1000",
			"/tmp/shark.db?_pragma=busy_timeout 1000&_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=foreign_keys(1)"},
		{"foreign_keys off cross-marks pragma", "/tmp/shark.db?_foreign_keys=off",
			"/tmp/shark.db?_foreign_keys=off&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)"},
		{"pragma foreign_keys 0 cross-marks key", "/tmp/shark.db?_pragma=foreign_keys(0)",
			"/tmp/shark.db?_pragma=foreign_keys(0)&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)"},
		{"percent-encoded pragma foreign_keys 0", "/tmp/shark.db?_pragma=foreign_keys%280%29",
			"/tmp/shark.db?_pragma=foreign_keys%280%29&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, SQLiteImmediateDSN(tc.in))
		})
	}
}

func TestSQLiteImmediateDSN_LiveForeignKeysOverrides(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		query string
	}{
		{"_foreign_keys=off", "?_foreign_keys=off"},
		{"_pragma=foreign_keys(0)", "?_pragma=foreign_keys(0)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "fk-override.db")
			dsn := SQLiteImmediateDSN(dbPath + tc.query)
			sqlDB, err := sql.Open("sqlite", dsn)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() }) // teardown best-effort close

			var fk int
			require.NoError(t, sqlDB.QueryRow("PRAGMA foreign_keys;").Scan(&fk))
			assert.Equal(t, 0, fk)
		})
	}
}

func TestInitImmediateDB_SettingsAndSchemaVersion37(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "immediate.db")
	sqlDB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() }) // teardown best-effort close

	assert.Equal(t, 25, sqlDB.Stats().MaxOpenConnections)
	var schemaVer int
	require.NoError(t, sqlDB.QueryRow("SELECT MAX(version) FROM schema_version").Scan(&schemaVer))
	assert.Equal(t, CurrentSchemaVersion, schemaVer)

	assertPooledPragmas(t, sqlDB)
}

func TestInitImmediateDB_ErrorOnUnreachablePath(t *testing.T) {
	t.Parallel()
	_, err := InitImmediateDB(filepath.Join(t.TempDir(), "missing-dir", "shark.db"))
	require.Error(t, err)
}

func TestSQLiteImmediateDSN_ContentionProbeAndCounterfactual(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("InitImmediateDB_acquires_IMMEDIATE_write_lock_before_writing", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "probe-imm.db")
		dbA, err := InitImmediateDB(dbPath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = dbA.Close() }) // teardown best-effort close
		assertImmediateContentionProbe(t, ctx, dbPath, dbA)
	})

	t.Run("SQLiteDriver_Connect_acquires_IMMEDIATE_write_lock_before_writing", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "probe-driver.db")
		seedDB, err := InitImmediateDB(dbPath)
		require.NoError(t, err)
		require.NoError(t, seedDB.Close())

		driver := NewSQLiteDriver()
		require.NoError(t, driver.Connect(ctx, dbPath))
		t.Cleanup(func() { _ = driver.Close() }) // teardown best-effort close

		dbA, err := driver.GetSQLDB()
		require.NoError(t, err)
		assertPooledPragmas(t, dbA)
		assertImmediateContentionProbe(t, ctx, dbPath, dbA)
	})

	t.Run("counterfactual_deferred_txlock_allows_concurrent_BeginTx_before_write", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "probe-def.db")
		dbA, err := sql.Open("sqlite", SQLiteImmediateDSN(dbPath+"?_txlock=deferred"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = dbA.Close() }) // teardown best-effort close
		configureConnectionPool(dbA)
		require.NoError(t, dbA.PingContext(ctx))
		require.NoError(t, configureSQLite(dbA))
		_, err = ApplySchemaIfNeeded(dbA)
		require.NoError(t, err)

		dbB, err := InitImmediateDB(dbPath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = dbB.Close() }) // teardown best-effort close
		dbB.SetMaxOpenConns(1)
		_, err = dbB.ExecContext(ctx, "PRAGMA busy_timeout = 10;")
		require.NoError(t, err)

		txA, err := dbA.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = txA.Rollback() }() // test cleanup; runs before t.Cleanup closes dbA

		txB, err := dbB.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, txB.Rollback())
	})
}

func assertPooledPragmas(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	ctx := context.Background()
	conn1, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn1.Close() }() // test cleanup
	conn2, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn2.Close() }() // test cleanup

	for _, c := range []*sql.Conn{conn1, conn2} {
		var fk, busy int
		require.NoError(t, c.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&fk))
		require.NoError(t, c.QueryRowContext(ctx, "PRAGMA busy_timeout;").Scan(&busy))
		assert.Equal(t, 1, fk)
		assert.Equal(t, 5000, busy)
	}
}

func assertImmediateContentionProbe(t *testing.T, ctx context.Context, dbPath string, dbA *sql.DB) {
	t.Helper()
	dbB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbB.Close() }) // teardown best-effort close
	dbB.SetMaxOpenConns(1)
	_, err = dbB.ExecContext(ctx, "PRAGMA busy_timeout = 10;")
	require.NoError(t, err)

	txA, err := dbA.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = txA.Rollback() }() // test cleanup

	txB, err := dbB.BeginTx(ctx, nil)
	if txB != nil {
		_ = txB.Rollback() // best-effort cleanup on unexpected success
	}
	require.Error(t, err)
	assert.Contains(t, strings.ToUpper(err.Error()), "BUSY")
}
