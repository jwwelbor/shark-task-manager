package db

import (
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

// SQLiteImmediateDSN returns a modernc.org/sqlite DSN configured with foreign
// keys enabled on every pooled connection, immediate write-lock acquisition
// (_txlock=immediate), per-connection busy_timeout(5000), and canonical SQLite
// timestamp formatting (_time_format=sqlite).
func SQLiteImmediateDSN(filepath string) string {
	trimmed := strings.TrimSpace(filepath)
	if trimmed == "" {
		return ""
	}
	params := []struct {
		key, val string
	}{
		{"_foreign_keys", "on"},
		{"_txlock", "immediate"},
		{"_time_format", "sqlite"},
		{"_pragma", "busy_timeout(5000)"},
		{"_pragma", "foreign_keys(1)"},
	}
	dsn := filepath
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	for _, p := range params {
		if strings.Contains(dsn, p.key+"="+p.val) {
			continue
		}
		dsn += sep + p.key + "=" + p.val
		sep = "&"
	}
	return dsn
}

// InitImmediateDB initializes a local SQLite database using SQLiteImmediateDSN,
// configuring the connection pool (MaxOpenConns=25), PRAGMA settings (including
// busy_timeout=5000 and WAL), and schema migrations.
func InitImmediateDB(filepath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", SQLiteImmediateDSN(filepath))
	if err != nil {
		return nil, fmt.Errorf("failed to open immediate database: %w", err)
	}
	configureConnectionPool(db)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}
	if err := configureSQLite(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to configure SQLite: %w", err)
	}
	if _, err := ApplySchemaIfNeeded(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to apply schema: %w", err)
	}
	return db, nil
}
