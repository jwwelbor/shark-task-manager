package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"strings"

	_ "modernc.org/sqlite"
)

// SQLiteImmediateDSN returns a modernc.org/sqlite DSN configured with foreign
// keys enabled on every pooled connection, immediate write-lock acquisition
// (_txlock=immediate), per-connection busy_timeout(5000), and canonical SQLite
// timestamp formatting (_time_format=sqlite). Existing single-value overrides
// for _time_format and _txlock or existing busy_timeout/foreign_keys pragmas are
// preserved without duplicating keys.
func SQLiteImmediateDSN(filepath string) string {
	trimmed := strings.TrimSpace(filepath)
	if trimmed == "" {
		return ""
	}
	base := trimmed
	var fragment string
	hasFragment := false
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		base, fragment, hasFragment = strings.Cut(trimmed, "#")
	}
	pathPart, queryPart, _ := strings.Cut(base, "?")

	pairs, seenKeys, seenPragmas := parseDSNQuery(queryPart)

	defaults := []struct {
		key, val, pragma string
	}{
		{"_foreign_keys", "on", ""},
		{"_txlock", "immediate", ""},
		{"_time_format", "sqlite", ""},
		{"_pragma", "busy_timeout(5000)", "busy_timeout"},
		{"_pragma", "foreign_keys(1)", "foreign_keys"},
	}
	for _, p := range defaults {
		if (p.pragma != "" && seenPragmas[p.pragma]) || (p.pragma == "" && seenKeys[p.key]) {
			continue
		}
		pairs = append(pairs, p.key+"="+p.val)
	}

	dsn := pathPart + "?" + strings.Join(pairs, "&")
	if hasFragment {
		dsn += "#" + fragment
	}
	return dsn
}

func parseDSNQuery(queryPart string) ([]string, map[string]bool, map[string]bool) {
	var pairs []string
	seenKeys := make(map[string]bool)
	seenPragmas := make(map[string]bool)
	for _, tok := range strings.Split(queryPart, "&") {
		if tok == "" {
			continue
		}
		k, v, _ := strings.Cut(tok, "=")
		key, err := url.QueryUnescape(k)
		if err != nil {
			key = k
		}
		recordDSNToken(key, v, seenKeys, seenPragmas)
		pairs = append(pairs, tok)
	}
	return pairs, seenKeys, seenPragmas
}

func recordDSNToken(key, rawVal string, seenKeys, seenPragmas map[string]bool) {
	if key == "_pragma" {
		val, err := url.QueryUnescape(rawVal)
		if err != nil {
			val = rawVal
		}
		if name := pragmaName(val); name != "" {
			seenPragmas[name] = true
		}
		return
	}
	if key != "" {
		seenKeys[key] = true
	}
}

func pragmaName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexAny(s, "(= "); idx >= 0 {
		s = s[:idx]
	}
	return s
}

// InitImmediateDB initializes a local SQLite database using SQLiteImmediateDSN,
// configuring the connection pool (MaxOpenConns=25), PRAGMA settings (including
// busy_timeout=5000 and WAL), and schema migrations. This interim initializer
// avoids modifying legacy db.InitDB in db.go until E43 decomposes db.go.
func InitImmediateDB(filepath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", SQLiteImmediateDSN(filepath))
	if err != nil {
		return nil, fmt.Errorf("failed to open immediate database: %w", err)
	}
	configureConnectionPool(db)
	if err := db.Ping(); err != nil {
		_ = db.Close() // best-effort cleanup; original ping error takes precedence
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}
	if err := configureSQLite(db); err != nil {
		_ = db.Close() // best-effort cleanup; original configure error takes precedence
		return nil, fmt.Errorf("failed to configure SQLite: %w", err)
	}
	if _, err := ApplySchemaIfNeeded(db); err != nil {
		_ = db.Close() // best-effort cleanup; original schema error takes precedence
		return nil, fmt.Errorf("failed to apply schema: %w", err)
	}
	return db, nil
}
