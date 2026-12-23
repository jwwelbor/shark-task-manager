package db

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func openExecutorTestDB(t *testing.T, maxOpenConns int) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "executor.db")
	sqlDB, err := sql.Open("sqlite", dbPath+"?_foreign_keys=on")
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(maxOpenConns)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB
}

func TestSQLExecutor_TableAndColumnInspectionOnDB(t *testing.T) {
	sqlDB := openExecutorTestDB(t, 1)
	_, err := sqlDB.Exec(`CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT)`)
	require.NoError(t, err)

	exists, err := tableExists(sqlDB, "widgets")
	require.NoError(t, err)
	assert.True(t, exists)

	missing, err := tableExists(sqlDB, "no_such_table")
	require.NoError(t, err)
	assert.False(t, missing)

	colOK, err := columnExists(sqlDB, "widgets", "name")
	require.NoError(t, err)
	assert.True(t, colOK)

	colMissing, err := columnExists(sqlDB, "widgets", "missing_col")
	require.NoError(t, err)
	assert.False(t, colMissing)

	colNoTable, err := columnExists(sqlDB, "no_such_table", "id")
	require.NoError(t, err)
	assert.False(t, colNoTable)

	createSQL, err := readTableCreateSQL(sqlDB, "widgets")
	require.NoError(t, err)
	assert.Contains(t, createSQL, "CREATE TABLE widgets")

	emptySQL, err := readTableCreateSQL(sqlDB, "no_such_table")
	require.NoError(t, err)
	assert.Empty(t, emptySQL)
}

func TestSQLExecutor_HelpersInsideTxWithMaxOpenConnsOne(t *testing.T) {
	sqlDB := openExecutorTestDB(t, 1)
	tx, err := sqlDB.Begin()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT)`)
	require.NoError(t, err)

	exists, err := tableExists(tx, "items")
	require.NoError(t, err)
	assert.True(t, exists)

	colOK, err := columnExists(tx, "items", "label")
	require.NoError(t, err)
	assert.True(t, colOK)

	createSQL, err := readTableCreateSQL(tx, "items")
	require.NoError(t, err)
	assert.Contains(t, createSQL, "CREATE TABLE items")

	require.NoError(t, tx.Commit())
}

func TestSQLExecutor_ExecStatementsSequentialAndErrorContext(t *testing.T) {
	sqlDB := openExecutorTestDB(t, 1)

	require.NoError(t, execStatements(sqlDB, nil))

	stmts := []namedSQL{
		{name: "create_items", sql: `CREATE TABLE items (id INTEGER PRIMARY KEY, updated_at INTEGER)`},
		{
			name: "create_trigger",
			sql: `CREATE TRIGGER items_touch AFTER INSERT ON items
BEGIN
	UPDATE items SET updated_at = 1 WHERE id = NEW.id;
END`,
		},
	}
	require.NoError(t, execStatements(sqlDB, stmts))

	_, err := sqlDB.Exec(`INSERT INTO items (id, updated_at) VALUES (1, 0)`)
	require.NoError(t, err)
	var updatedAt int
	require.NoError(t, sqlDB.QueryRow(`SELECT updated_at FROM items WHERE id = 1`).Scan(&updatedAt))
	assert.Equal(t, 1, updatedAt)

	err = execStatements(sqlDB, []namedSQL{
		{name: "bad_stmt", sql: `INVALID SQL SYNTAX`},
		{name: "after_bad", sql: `CREATE TABLE should_not_exist (id INTEGER PRIMARY KEY)`},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad_stmt")

	exists, checkErr := tableExists(sqlDB, "should_not_exist")
	require.NoError(t, checkErr)
	assert.False(t, exists)
}

func TestSQLExecutor_ErrorsPropagateOnClosedDB(t *testing.T) {
	sqlDB := openExecutorTestDB(t, 1)
	require.NoError(t, sqlDB.Close())

	_, err := tableExists(sqlDB, "widgets")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "widgets")

	_, err = columnExists(sqlDB, "widgets", "name")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "widgets.name")

	_, err = readTableCreateSQL(sqlDB, "widgets")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "widgets")
}
