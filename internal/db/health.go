package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// schemaHealthKeys enumerates every key emitted by schemaHealthQuery so
// exhaustiveness tests can confirm needsSchemaRepair handles each one.
var schemaHealthKeys = []string{
	"task_history_exists",
	"rejection_reason_exists",
	"view_exists",
	"fts_exists",
	"legacy_rel_exists",
	"advance_guard_exists",
	"unmigrated_task_history",
}

// schemaHealthQuery evaluates every structural and history reconciliation check
// ApplySchemaIfNeeded needs in a single round trip: presence of
// task_history/rejection_reason, the three display views, the search FTS
// table, legacy relationship tables, advance_guard_consumptions, and any
// unmatched task_history row (via UnmatchedTaskHistoryQuery).
//
// Kept separate from the schema_version read so a transient query/network error
// is surfaced to the caller rather than conflated with an uninitialized DB.
const schemaHealthQuery = `
	SELECT 'task_history_exists' AS k, name FROM sqlite_master WHERE type='table' AND name='task_history'
	UNION ALL
	SELECT 'rejection_reason_exists', name FROM pragma_table_info('task_history') WHERE name='rejection_reason'
	UNION ALL
	SELECT 'view_exists', name FROM sqlite_master WHERE type='view' AND name IN ('epic_display_data', 'feature_display_data', 'task_display_data')
	UNION ALL
	SELECT 'fts_exists', name FROM sqlite_master WHERE type='table' AND name='entity_search_fts'
	UNION ALL
	SELECT 'legacy_rel_exists', name FROM sqlite_master WHERE type='table' AND name IN ('task_relationships', 'feature_relationships', 'epic_relationships')
	UNION ALL
	SELECT 'advance_guard_exists', name FROM sqlite_master WHERE type='table' AND name='advance_guard_consumptions'
	UNION ALL
	SELECT 'unmigrated_task_history', CAST(th_id AS TEXT) FROM (
		SELECT th_id FROM (` + UnmatchedTaskHistoryQuery + `) LIMIT 1
	)
`

type schemaHealthState struct {
	taskHistoryExists     bool
	rejectionReasonExists bool
	viewCount             int
	ftsExists             bool
	legacyRelExists       bool
	advanceGuardExists    bool
	unmigratedTaskHistory bool
}

func (s *schemaHealthState) record(key string) {
	switch key {
	case "task_history_exists":
		s.taskHistoryExists = true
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
	case "unmigrated_task_history":
		s.unmigratedTaskHistory = true
	}
}

func (s schemaHealthState) needsRepair() bool {
	return (s.taskHistoryExists && !s.rejectionReasonExists) ||
		s.viewCount < 3 ||
		!s.ftsExists ||
		s.legacyRelExists ||
		!s.advanceGuardExists ||
		s.unmigratedTaskHistory
}

// isMissingReconcileTableError reports whether err indicates that one of the
// reconciliation source tables (task_history, entity_history, tasks) is absent
// on a partial-table fixture. String matching is required because modernc/sqlite
// and libsql-client-go (Hrana v2 HTTP) share no sentinel error type.
func isMissingReconcileTableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	const marker = "no such table: "
	idx := strings.Index(msg, marker)
	if idx < 0 {
		return false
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
	switch rest[:end] {
	case "task_history", "entity_history", "tasks":
		return true
	default:
		return false
	}
}

// needsSchemaRepair evaluates structural and history drift in a single query.
// Missing reconciliation tables return (true, nil); all other errors are
// returned wrapped so callers never mistake transient failures for drift.
func needsSchemaRepair(db *sql.DB) (bool, error) {
	rows, err := db.Query(schemaHealthQuery)
	if err != nil {
		if isMissingReconcileTableError(err) {
			return true, nil
		}
		return false, fmt.Errorf("failed to read schema health: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var state schemaHealthState
	for rows.Next() {
		var k, name string
		if err := rows.Scan(&k, &name); err != nil {
			return false, fmt.Errorf("failed to scan schema health row: %w", err)
		}
		state.record(k)
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("error iterating schema health rows: %w", err)
	}
	return state.needsRepair(), nil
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
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("failed to create schema_version table: %w", err)
	}

	_, err = db.Exec(`INSERT INTO schema_version (version) VALUES (?)`, version)
	if err != nil {
		return fmt.Errorf("failed to insert schema version: %w", err)
	}

	return nil
}
