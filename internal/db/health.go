package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// schemaHealthKeys enumerates every key emitted by schemaHealthQuery so
// exhaustiveness tests can confirm needsSchemaRepair handles each one.
var schemaHealthKeys = []string{
	"history_table_exists",
	"rejection_reason_exists",
	"view_exists",
	"fts_exists",
	"legacy_rel_exists",
	"advance_guard_exists",
	"stale_old_fk_exists",
	"drifted_table_ddl",
}

// retiredLegacyHealthTablesSQL builds the single-quoted SQL IN list for all
// retired legacy tables tracked in legacyV36TablesToDrop plus task_search_fts
// so schemaHealthQuery never drifts from the retirement contract.
func retiredLegacyHealthTablesSQL() string {
	tables := append(append([]string(nil), legacyV36TablesToDrop...), "task_search_fts")
	quoted := make([]string, len(tables))
	for i, tbl := range tables {
		quoted[i] = "'" + strings.ReplaceAll(tbl, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// schemaHealthQuery evaluates every structural check ApplySchemaAndMigrations
// needs in a single round trip: presence of the three tables history repair
// reads, task_history.rejection_reason, the four built-in views, the search FTS
// table, all retired legacy tables, and advance_guard_consumptions. It runs on
// every command, so it must read only schema metadata, never table rows.
//
// Kept separate from the schema_version read so a transient query/network error
// is surfaced to the caller rather than conflated with an uninitialized DB.
var schemaHealthQuery = `
	SELECT 'history_table_exists' AS k, name FROM sqlite_master WHERE type='table' AND name IN ('task_history', 'entity_history', 'tasks')
	UNION ALL
	SELECT 'rejection_reason_exists', name FROM pragma_table_info('task_history') WHERE name='rejection_reason'
	UNION ALL
	SELECT 'view_exists', name FROM sqlite_master WHERE type='view' AND name IN ('epic_display_data', 'feature_display_data', 'task_display_data', 'viewer_task_relationships')
	UNION ALL
	SELECT 'fts_exists', name FROM sqlite_master WHERE type='table' AND name='entity_search_fts'
	UNION ALL
	SELECT 'legacy_rel_exists', name FROM sqlite_master WHERE type='table' AND name IN (` + retiredLegacyHealthTablesSQL() + `)
	UNION ALL
	SELECT 'advance_guard_exists', name FROM sqlite_master WHERE type='table' AND name='advance_guard_consumptions'
	UNION ALL
	SELECT 'stale_old_fk_exists', m.name FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f WHERE m.type='table' AND m.name IN (` + baselineHealthTableNamesSQL() + `) AND LOWER(f."table") LIKE '%\_old' ESCAPE '\'` + baselineTableShapeHealthSQL()

type schemaHealthState struct {
	historyTableCount     int
	rejectionReasonExists bool
	viewCount             int
	ftsExists             bool
	legacyRelExists       bool
	advanceGuardExists    bool
	staleOldFKExists      bool
	driftedTableDDL       bool
}

func (s *schemaHealthState) record(key string) {
	switch key {
	case "history_table_exists":
		s.historyTableCount++
	case "rejection_reason_exists":
		s.rejectionReasonExists = true
	case "view_exists":
		s.viewCount++
	case "fts_exists":
		s.ftsExists = true
	case "legacy_rel_exists":
		s.legacyRelExists = true
	case "advance_guard_exists":
		s.advanceGuardExists = true
	case "stale_old_fk_exists":
		s.staleOldFKExists = true
	case "drifted_table_ddl":
		s.driftedTableDDL = true
	}
}

func (s schemaHealthState) needsRepair() bool {
	return s.historyTableCount < 3 ||
		!s.rejectionReasonExists ||
		s.viewCount < 4 ||
		!s.ftsExists ||
		s.legacyRelExists ||
		!s.advanceGuardExists ||
		s.staleOldFKExists ||
		s.driftedTableDDL
}

// extractMissingTableName parses the unqualified table identifier from a
// "no such table: [main.]<name>" error emitted by modernc/sqlite or
// libsql-client-go (Hrana v2 HTTP), which share no sentinel error type.
func extractMissingTableName(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	msg := strings.ToLower(err.Error())
	const marker = "no such table: "
	idx := strings.Index(msg, marker)
	if idx < 0 {
		return "", false
	}
	rest := strings.TrimPrefix(msg[idx+len(marker):], "main.")
	end := 0
	for end < len(rest) {
		c := rest[end]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			end++
			continue
		}
		break
	}
	if end == 0 {
		return "", false
	}
	return rest[:end], true
}

// inspectSchemaHealth evaluates structural drift in a single query. Errors are
// returned wrapped so callers never mistake transient failures for drift.
func inspectSchemaHealth(db *sql.DB) (schemaHealthState, error) {
	rows, err := db.Query(schemaHealthQuery)
	if err != nil {
		return schemaHealthState{}, fmt.Errorf("failed to read schema health: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var state schemaHealthState
	for rows.Next() {
		var k, name string
		if err := rows.Scan(&k, &name); err != nil {
			return schemaHealthState{}, fmt.Errorf("failed to scan schema health row: %w", err)
		}
		state.record(k)
	}
	if err := rows.Err(); err != nil {
		return schemaHealthState{}, fmt.Errorf("error iterating schema health rows: %w", err)
	}
	return state, nil
}

// needsSchemaRepair reports whether a current-version database has drifted from
// the baseline structure.
func needsSchemaRepair(db *sql.DB) (bool, error) {
	state, err := inspectSchemaHealth(db)
	if err != nil {
		return false, err
	}
	return state.needsRepair(), nil
}

// lookupSchemaVersion distinguishes an absent or empty schema_version table
// (found=false, err=nil) from transient/query/network failures (err!=nil).
//
// Every upgrade appends a row, so the table holds many. Reading newest-first and
// stopping at the first current version costs one row; the version filter skips
// lower versions that an older build may have appended later.
func lookupSchemaVersion(exec sqlExecutor) (int, bool, error) {
	var version int
	err := exec.QueryRow(`SELECT version FROM schema_version WHERE version >= ? ORDER BY rowid DESC LIMIT 1`, CurrentSchemaVersion).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		err = exec.QueryRow(`SELECT version FROM schema_version ORDER BY version DESC LIMIT 1`).Scan(&version)
	}
	if err == nil {
		return version, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if tbl, ok := extractMissingTableName(err); ok && tbl == "schema_version" {
		return 0, false, nil
	}
	return 0, false, fmt.Errorf("failed to read schema version: %w", err)
}

// getSchemaVersion reads the current schema version from the database.
// Returns an error if the schema_version table doesn't exist or has no rows.
func getSchemaVersion(db *sql.DB) (int, error) {
	var version int
	err := db.QueryRow(`SELECT version FROM schema_version ORDER BY version DESC LIMIT 1`).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("failed to read schema version: %w", err)
	}
	return version, nil
}

// setSchemaVersion records the current schema version in the database.
// Creates the schema_version table if it doesn't exist.
func setSchemaVersion(db *sql.DB, version int) error {
	return setSchemaVersionExec(db, version)
}

func setSchemaVersionExec(exec sqlExecutor, version int) error {
	_, err := exec.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("failed to create schema_version table: %w", err)
	}
	_, err = exec.Exec(`INSERT INTO schema_version (version) VALUES (?)`, version)
	if err != nil {
		return fmt.Errorf("failed to insert schema version: %w", err)
	}
	return nil
}

// setSchemaVersionIfNeededExec records version only when no stored version >= version exists.
func setSchemaVersionIfNeededExec(exec sqlExecutor, version int) error {
	_, err := exec.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("failed to create schema_version table: %w", err)
	}
	var maxVer int
	if err := exec.QueryRow(`SELECT COALESCE(MAX(version), -1) FROM schema_version`).Scan(&maxVer); err != nil {
		return fmt.Errorf("failed to read max schema version: %w", err)
	}
	if maxVer >= version {
		return nil
	}
	_, err = exec.Exec(`INSERT INTO schema_version (version) VALUES (?)`, version)
	if err != nil {
		return fmt.Errorf("failed to insert schema version: %w", err)
	}
	return nil
}
