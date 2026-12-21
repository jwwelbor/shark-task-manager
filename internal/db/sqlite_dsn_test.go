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
	assert.Equal(t, "", SQLiteImmediateDSN(""))
	assert.Equal(t, "/tmp/shark.db?_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", SQLiteImmediateDSN("/tmp/shark.db"))
	assert.Equal(t, "/tmp/shark.db?mode=rwc&_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", SQLiteImmediateDSN("/tmp/shark.db?mode=rwc"))
	assert.Equal(t, "/tmp/shark.db?_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", SQLiteImmediateDSN("/tmp/shark.db?_foreign_keys=on&_txlock=immediate&_time_format=sqlite&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"))
}

func TestInitImmediateDB_SettingsAndSchemaVersion36(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "immediate.db")
	sqlDB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	assert.Equal(t, 25, sqlDB.Stats().MaxOpenConnections)
	assert.Equal(t, 36, CurrentSchemaVersion)

	var fk, busy int
	require.NoError(t, sqlDB.QueryRow("PRAGMA foreign_keys;").Scan(&fk))
	require.NoError(t, sqlDB.QueryRow("PRAGMA busy_timeout;").Scan(&busy))
	assert.Equal(t, 1, fk)
	assert.Equal(t, 5000, busy)

	// Verify DSN-level _pragma settings apply to every new pooled connection (not only conn 1).
	ctx := context.Background()
	conn1, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn1.Close() }()
	conn2, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn2.Close() }()

	var fk2, busy2 int
	require.NoError(t, conn2.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&fk2))
	require.NoError(t, conn2.QueryRowContext(ctx, "PRAGMA busy_timeout;").Scan(&busy2))
	assert.Equal(t, 1, fk2)
	assert.Equal(t, 5000, busy2)
}

func TestSQLiteImmediateDSN_ContentionProbeAndCounterfactual(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("InitImmediateDB_acquires_IMMEDIATE_write_lock_before_writing", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "probe-imm.db")
		dbA, err := InitImmediateDB(dbPath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = dbA.Close() })

		assertImmediateContentionProbe(t, ctx, dbPath, dbA)
	})

	t.Run("SQLiteDriver_Connect_acquires_IMMEDIATE_write_lock_before_writing", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "probe-driver.db")
		seedDB, err := InitImmediateDB(dbPath)
		require.NoError(t, err)
		require.NoError(t, seedDB.Close())

		driver := NewSQLiteDriver()
		require.NoError(t, driver.Connect(ctx, dbPath))
		t.Cleanup(func() { _ = driver.Close() })

		dbA, err := driver.GetSQLDB()
		require.NoError(t, err)
		assertImmediateContentionProbe(t, ctx, dbPath, dbA)
	})

	t.Run("counterfactual_deferred_InitDB_allows_concurrent_BeginTx_before_write", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "probe-def.db")
		dbA, err := InitDB(dbPath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = dbA.Close() })

		dbB, err := InitImmediateDB(dbPath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = dbB.Close() })
		dbB.SetMaxOpenConns(1)
		_, err = dbB.ExecContext(ctx, "PRAGMA busy_timeout = 10;")
		require.NoError(t, err)

		txA, err := dbA.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = txA.Rollback() }()

		// Deferred txA has not acquired any write lock yet, so txB BeginTx succeeds.
		txB, err := dbB.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, txB.Rollback())
	})
}

func assertImmediateContentionProbe(t *testing.T, ctx context.Context, dbPath string, dbA *sql.DB) {
	t.Helper()
	dbB, err := InitImmediateDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbB.Close() })
	dbB.SetMaxOpenConns(1)
	_, err = dbB.ExecContext(ctx, "PRAGMA busy_timeout = 10;")
	require.NoError(t, err)

	txA, err := dbA.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = txA.Rollback() }()

	// txA has executed zero statements yet; with _txlock=immediate it already
	// holds the write lock, forcing SQLITE_BUSY on concurrent txB.BeginTx.
	txB, err := dbB.BeginTx(ctx, nil)
	if txB != nil {
		_ = txB.Rollback()
	}
	require.Error(t, err)
	assert.Contains(t, strings.ToUpper(err.Error()), "BUSY")
}
