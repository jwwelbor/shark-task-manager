package db

import (
	"database/sql"
	"errors"
	"fmt"
)

// sqlExecutor abstracts *sql.DB and *sql.Tx so schema and migration helpers can
// inspect and mutate state using the caller's active transaction without
// deadlocking under single-connection pools.
type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

var (
	_ sqlExecutor = (*sql.DB)(nil)
	_ sqlExecutor = (*sql.Tx)(nil)
)

// namedSQL pairs a diagnostic label with a single SQL statement.
type namedSQL struct {
	name string
	sql  string
}

// tableExists reports whether the named table exists in sqlite_master.
func tableExists(exec sqlExecutor, name string) (bool, error) {
	var count int
	err := exec.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`,
		name,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check table %s existence: %w", name, err)
	}
	return count > 0, nil
}

// columnExists reports whether the named column exists on the given table.
func columnExists(exec sqlExecutor, table, column string) (bool, error) {
	var count int
	err := exec.QueryRow(
		`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`,
		table,
		column,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check %s.%s column: %w", table, column, err)
	}
	return count > 0, nil
}

// readTableCreateSQL returns the CREATE statement stored in sqlite_master for
// the named table, or "" if the table does not exist. Named distinctly from
// readTableSQL in db.go while db.go remains untouched until T-E43-F01-005.
func readTableCreateSQL(exec sqlExecutor, name string) (string, error) {
	var tableSQL string
	err := exec.QueryRow(
		`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type='table' AND name=?`,
		name,
	).Scan(&tableSQL)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to read %s schema: %w", name, err)
	}
	return tableSQL, nil
}

// execStatements executes each SQL statement individually so libSQL/Turso HTTP
// backends never receive packed multi-statement blocks.
func execStatements(exec sqlExecutor, stmts []namedSQL) error {
	for _, stmt := range stmts {
		if _, err := exec.Exec(stmt.sql); err != nil {
			return fmt.Errorf("failed to execute %s: %w", stmt.name, err)
		}
	}
	return nil
}
