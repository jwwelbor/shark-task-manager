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
	"task_history_exists",
	"rejection_reason_exists",
	"view_exists",
	"fts_exists",
	"legacy_rel_exists",
	"advance_guard_exists",
	"stale_old_fk_exists",
	"drifted_table_ddl",
	"unmigrated_task_history",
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

// schemaHealthQuery evaluates every structural and history reconciliation check
// ApplySchemaIfNeeded needs in a single round trip: presence of
// task_history/rejection_reason, the four built-in views, the search FTS
// table, all retired legacy tables, advance_guard_consumptions, and any
// unmatched task_history row (via UnmatchedTaskHistoryQuery).
//
// Kept separate from the schema_version read so a transient query/network error
// is surfaced to the caller rather than conflated with an uninitialized DB.
var schemaHealthQuery = `
	SELECT 'task_history_exists' AS k, name FROM sqlite_master WHERE type='table' AND name='task_history'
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
	SELECT 'stale_old_fk_exists', m.name FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f WHERE m.type='table' AND m.name IN (` + baselineHealthTableNamesSQL() + `) AND LOWER(f."table") LIKE '%\_old' ESCAPE '\'` + baselineTableShapeHealthSQL() + `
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
	staleOldFKExists      bool
	driftedTableDDL       bool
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
	case "stale_old_fk_exists":
		s.staleOldFKExists = true
	case "drifted_table_ddl":
		s.driftedTableDDL = true
	case "unmigrated_task_history":
		s.unmigratedTaskHistory = true
	}
}

func (s schemaHealthState) needsStructuralRepair() bool {
	return (s.taskHistoryExists && !s.rejectionReasonExists) ||
		s.viewCount < 4 ||
		!s.ftsExists ||
		s.legacyRelExists ||
		!s.advanceGuardExists ||
		s.staleOldFKExists ||
		s.driftedTableDDL
}

func (s schemaHealthState) needsRepair() bool {
	return s.needsStructuralRepair() || s.unmigratedTaskHistory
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

// isMissingReconcileTableError reports whether err indicates that one of the
// reconciliation source tables (task_history, entity_history, tasks) is absent
// on a partial-table fixture.
func isMissingReconcileTableError(err error) bool {
	tbl, ok := extractMissingTableName(err)
	if !ok {
		return false
	}
	switch tbl {
	case "task_history", "entity_history", "tasks":
		return true
	default:
		return false
	}
}

func scanIdentRef(s string) string {
	end := 0
	for end < len(s) {
		c := s[end]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' {
			end++
			continue
		}
		break
	}
	return s[:end]
}

// extractMissingColumnRef parses an unqualified or qualified column reference
// from a "no such column: [main.]<table>.<col>" or "no such column: <col>" error.
func extractMissingColumnRef(err error) (string, string, bool) {
	if err == nil {
		return "", "", false
	}
	msg := strings.ToLower(err.Error())
	const marker = "no such column: "
	idx := strings.Index(msg, marker)
	if idx < 0 {
		return "", "", false
	}
	ref := scanIdentRef(msg[idx+len(marker):])
	if ref == "" {
		return "", "", false
	}
	parts := strings.Split(ref, ".")
	if len(parts) == 1 {
		return "", parts[0], parts[0] != ""
	}
	if len(parts) == 2 {
		return parts[0], parts[1], parts[0] != "" && parts[1] != ""
	}
	if len(parts) == 3 && parts[0] == "main" {
		return parts[1], parts[2], parts[1] != "" && parts[2] != ""
	}
	return "", "", false
}

// isMissingRepairableColumnError reports whether err is specifically a missing
// task_history.rejection_reason column error (TC-008), without treating
// arbitrary missing columns or other tables' rejection_reason columns as
// repairable drift.
func isMissingRepairableColumnError(err error) bool {
	tbl, col, ok := extractMissingColumnRef(err)
	return ok && tbl == "task_history" && col == "rejection_reason"
}

// isRepairableTaskHistoryColumnDrift verifies that a missing rejection_reason
// column error originated from task_history rather than another table (such as
// entity_history). When a driver omits the table qualifier, it inspects schema
// metadata to confirm task_history exists without rejection_reason.
func isRepairableTaskHistoryColumnDrift(db *sql.DB, err error) bool {
	tbl, col, ok := extractMissingColumnRef(err)
	if !ok || col != "rejection_reason" {
		return false
	}
	if tbl == "task_history" {
		return true
	}
	if tbl != "" {
		return false
	}
	exists, tErr := tableExists(db, "task_history")
	if tErr != nil || !exists {
		return false
	}
	hasCol, cErr := columnExists(db, "task_history", "rejection_reason")
	if cErr != nil {
		return false
	}
	return !hasCol
}

// inspectSchemaHealth evaluates structural and history drift in a single query.
// Missing reconciliation tables or task_history.rejection_reason return
// missingTable=true with err=nil; all other errors are returned wrapped so
// callers never mistake transient failures for drift.
func inspectSchemaHealth(db *sql.DB) (schemaHealthState, bool, error) {
	rows, err := db.Query(schemaHealthQuery)
	if err != nil {
		if isMissingReconcileTableError(err) || isRepairableTaskHistoryColumnDrift(db, err) {
			return schemaHealthState{}, true, nil
		}
		return schemaHealthState{}, false, fmt.Errorf("failed to read schema health: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var state schemaHealthState
	for rows.Next() {
		var k, name string
		if err := rows.Scan(&k, &name); err != nil {
			return schemaHealthState{}, false, fmt.Errorf("failed to scan schema health row: %w", err)
		}
		state.record(k)
	}
	if err := rows.Err(); err != nil {
		return schemaHealthState{}, false, fmt.Errorf("error iterating schema health rows: %w", err)
	}
	return state, false, nil
}

// needsSchemaRepair evaluates structural and history drift in a single query.
// Missing reconciliation tables return (true, nil); all other errors are
// returned wrapped so callers never mistake transient failures for drift.
func needsSchemaRepair(db *sql.DB) (bool, error) {
	state, missingTable, err := inspectSchemaHealth(db)
	if err != nil {
		return false, err
	}
	return missingTable || state.needsRepair(), nil
}

// lookupSchemaVersion distinguishes an absent or empty schema_version table
// (found=false, err=nil) from transient/query/network failures (err!=nil).
func lookupSchemaVersion(exec sqlExecutor) (int, bool, error) {
	var version int
	err := exec.QueryRow(`SELECT version FROM schema_version ORDER BY version DESC LIMIT 1`).Scan(&version)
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
