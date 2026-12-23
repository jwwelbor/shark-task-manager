package test

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestIsSQLiteForeignKeyError(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "fk.db")
	database, err := sql.Open("sqlite", dbPath+"?_foreign_keys=on")
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })

	_, err = database.Exec(`
		PRAGMA foreign_keys = ON;
		CREATE TABLE parent (id INTEGER PRIMARY KEY);
		CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id));
	`)
	require.NoError(t, err)

	_, fkErr := database.Exec(`INSERT INTO child (parent_id) VALUES (999)`)
	require.Error(t, fkErr)

	var sqliteErr *sqlite.Error
	require.True(t, errors.As(fkErr, &sqliteErr))
	require.Equal(t, sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY, sqliteErr.Code())

	assert.True(t, isSQLiteForeignKeyError(fkErr))
	assert.True(t, isSQLiteForeignKeyError(fmt.Errorf("wrapped fk: %w", fkErr)))
	assert.False(t, isSQLiteForeignKeyError(errors.New("FOREIGN KEY constraint failed")))
	assert.False(t, isSQLiteForeignKeyError(nil))
}
