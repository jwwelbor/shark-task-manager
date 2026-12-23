package task

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMaxKeyTestDB(t *testing.T) *dbconn.DB {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return dbconn.NewDB(sqlDB)
}

func seedMaxKeyTestTasks(t *testing.T, ctx context.Context, conn *dbconn.DB, keys []string) {
	t.Helper()
	_, err := conn.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	var epicID int64
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT id FROM epics WHERE key = 'E01'`).Scan(&epicID))
	_, err = conn.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id) VALUES ('E01-F01', 'Feat', 'active', ?)`, epicID)
	require.NoError(t, err)
	var featureID int64
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT id FROM features WHERE key = 'E01-F01'`).Scan(&featureID))
	for _, key := range keys {
		_, err := conn.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, ?, 'T', 'todo', 5)`, featureID, key)
		require.NoError(t, err)
	}
}

func TestTaskRepository_MaxKeyByPrefixTx(t *testing.T) {
	ctx := context.Background()

	t.Run("nil_tx_returns_error", func(t *testing.T) {
		repo := NewTaskRepository(newMaxKeyTestDB(t))
		_, err := repo.MaxKeyByPrefixTx(ctx, nil, "T-E01-F01-")
		require.Error(t, err)
	})

	t.Run("no_matching_rows_returns_empty_nil", func(t *testing.T) {
		conn := newMaxKeyTestDB(t)
		tx, err := conn.BeginTxContext(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		got, err := NewTaskRepository(conn).MaxKeyByPrefixTx(ctx, tx, "T-E99-F99-")
		require.NoError(t, err)
		assert.Equal(t, "", got)
	})

	t.Run("returns_highest_matching_key", func(t *testing.T) {
		conn := newMaxKeyTestDB(t)
		seedMaxKeyTestTasks(t, ctx, conn, []string{"T-E01-F01-001", "T-E01-F01-012", "T-E01-F01-003", "T-E01-F02-099"})
		tx, err := conn.BeginTxContext(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		got, err := NewTaskRepository(conn).MaxKeyByPrefixTx(ctx, tx, "T-E01-F01-")
		require.NoError(t, err)
		assert.Equal(t, "T-E01-F01-012", got)
	})

	t.Run("wraps_database_error_with_ErrDatabaseFailure", func(t *testing.T) {
		conn := newMaxKeyTestDB(t)
		tx, err := conn.BeginTxContext(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(ctx, `DROP TABLE tasks`)
		require.NoError(t, err)
		_, err = NewTaskRepository(conn).MaxKeyByPrefixTx(ctx, tx, "T-E01-F01-")
		require.Error(t, err)
		assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
	})
}
