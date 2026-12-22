package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// knownRetiredColumnsByTable lists historical columns intentionally removed
// from baseline Schema v37 tables. Any other unmapped column triggers a
// fail-closed error in verifyNoUnexpectedColumnLoss before DROP TABLE.
var knownRetiredColumnsByTable = map[string][]string{
	"epics":    {"custom_folder_path"},
	"features": {"custom_folder_path"},
	"ideas":    {"order"},
	"bugs": {
		"priority", "reported_by", "assigned_to", "epic_id", "feature_id",
		"related_task_id", "steps_to_reproduce", "expected_behavior",
		"actual_behavior", "environment",
	},
}

// v37RepairAllowedMissingTables enumerates baseline tables that warm structural
// repair on an already-initialized v37 DB may recreate when absent (preserving
// partial-table repair tests). All other missing baseline tables fail closed
// rather than fabricating empty replacements that hide prior data.
var v37RepairAllowedMissingTables = map[string]bool{
	"task_history":               true,
	"entity_history":             true,
	"tasks":                      true,
	"advance_guard_consumptions": true,
}

func countExistingNonFTSBaselineTablesTx(tx *sql.Tx) (int, error) {
	count := 0
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_search_fts" {
			continue
		}
		tbl := strings.TrimPrefix(stmt.name, "table ")
		exists, err := tableExists(tx, tbl)
		if err != nil {
			return 0, fmt.Errorf("check %s existence: %w", tbl, err)
		}
		if exists {
			count++
		}
	}
	return count, nil
}

// ensureBaselineTableShapesV37Tx converges every non-FTS table in
// baselineTableStatements() to canonical Schema v37 DDL in dependency order.
// When allowCreateAllMissing is false on an initialized DB (>2 existing baseline
// tables), missing tables outside v37RepairAllowedMissingTables fail closed.
func createMissingBaselineTablesTx(tx *sql.Tx, allowCreateAllMissing bool) error {
	enforceAllowList := !allowCreateAllMissing
	if enforceAllowList {
		existing, err := countExistingNonFTSBaselineTablesTx(tx)
		if err != nil {
			return err
		}
		enforceAllowList = existing > 2
	}
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_search_fts" {
			continue
		}
		tbl := strings.TrimPrefix(stmt.name, "table ")
		liveSQL, err := readTableCreateSQL(tx, tbl)
		if err != nil {
			return fmt.Errorf("read %s schema: %w", tbl, err)
		}
		if liveSQL != "" {
			continue
		}
		if enforceAllowList && !v37RepairAllowedMissingTables[tbl] {
			return fmt.Errorf("refusing to fabricate empty replacement for missing v37 baseline table %s", tbl)
		}
		if _, err := tx.Exec(stmt.sql); err != nil {
			return fmt.Errorf("create baseline %s: %w", tbl, err)
		}
	}
	return nil
}

func ensureBaselineTableShapesV37Tx(tx *sql.Tx, allowCreateAllMissing bool) error {
	// Pass 1: create allowed missing non-FTS baseline tables before any table swap
	// so cross-table triggers referencing another missing table cannot break rename.
	if err := createMissingBaselineTablesTx(tx, allowCreateAllMissing); err != nil {
		return err
	}
	// Pass 2: converge any existing drifted table in dependency order.
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_search_fts" {
			continue
		}
		tbl := strings.TrimPrefix(stmt.name, "table ")
		liveSQL, err := readTableCreateSQL(tx, tbl)
		if err != nil {
			return fmt.Errorf("read %s schema: %w", tbl, err)
		}
		if normalizeCanonicalMasterSQL(liveSQL) == normalizeCanonicalMasterSQL(stmt.sql) {
			continue
		}
		if err := preserveRetiredColumnsBeforeSwapTx(tx, tbl); err != nil {
			return fmt.Errorf("preserve legacy %s data: %w", tbl, err)
		}
		if err := rebuildBaselineTableSwapWithAllowedDropsV37Tx(tx, tbl, stmt.sql, knownRetiredColumnsByTable[tbl]); err != nil {
			return fmt.Errorf("converge %s to canonical v37 DDL: %w", tbl, err)
		}
	}
	return nil
}

func preserveRetiredColumnsBeforeSwapTx(tx *sql.Tx, table string) error {
	switch table {
	case "ideas":
		return preserveIdeasOrderBeforeSwapTx(tx)
	case "bugs":
		return preserveBugsLinksBeforeSwapTx(tx)
	case "work_sessions":
		return preserveWorkSessionsEntityKeyBeforeSwapTx(tx)
	default:
		return nil
	}
}

func preserveIdeasOrderBeforeSwapTx(tx *sql.Tx) error {
	cols, err := readTableColumnSet(tx, "ideas")
	if err != nil || !cols["order"] {
		return err
	}
	if !cols["display_order"] {
		if err := addColumnsIfMissing(tx, []columnMigrationSpec{
			{"ideas", "display_order", "display_order INTEGER"},
		}); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`UPDATE ideas SET display_order = "order" WHERE display_order IS NULL AND "order" IS NOT NULL`)
	return err
}

func verifyNoNonDefaultRetiredBugDataTx(tx *sql.Tx, cols map[string]bool) error {
	if cols["priority"] {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM bugs WHERE priority IS NOT NULL AND priority <> 5`).Scan(&n); err != nil {
			return fmt.Errorf("check bugs.priority: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("cannot drop legacy bugs.priority: %d row(s) have non-default values", n)
		}
	}
	for _, col := range []string{"reported_by", "assigned_to", "steps_to_reproduce", "expected_behavior", "actual_behavior", "environment"} {
		if !cols[col] {
			continue
		}
		qCol := quoteSQLiteIdent(col)
		var n int
		if err := tx.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM bugs WHERE %s IS NOT NULL AND TRIM(%s) != ''`, qCol, qCol)).Scan(&n); err != nil {
			return fmt.Errorf("check bugs.%s: %w", col, err)
		}
		if n > 0 {
			return fmt.Errorf("cannot drop legacy bugs.%s: %d row(s) have non-empty values", col, n)
		}
	}
	return verifyNoDanglingRetiredBugFKsTx(tx, cols)
}

func verifyNoDanglingRetiredBugFKsTx(tx *sql.Tx, cols map[string]bool) error {
	for _, spec := range []struct{ fkCol, parentTbl string }{
		{"related_task_id", "tasks"},
		{"feature_id", "features"},
		{"epic_id", "epics"},
	} {
		if !cols[spec.fkCol] {
			continue
		}
		hasParent, err := tableExists(tx, spec.parentTbl)
		if err != nil {
			return fmt.Errorf("check parent table %s for bugs.%s: %w", spec.parentTbl, spec.fkCol, err)
		}
		qFK := quoteSQLiteIdent(spec.fkCol)
		q := fmt.Sprintf(`SELECT COUNT(*) FROM bugs b WHERE b.%s IS NOT NULL`, qFK)
		if hasParent {
			q = fmt.Sprintf(
				`SELECT COUNT(*) FROM bugs b WHERE b.%s IS NOT NULL AND NOT EXISTS (SELECT 1 FROM %s p WHERE p.id = b.%s)`,
				qFK, quoteSQLiteIdent(spec.parentTbl), qFK,
			)
		}
		var orphanCount int
		if err := tx.QueryRow(q).Scan(&orphanCount); err != nil {
			return fmt.Errorf("check dangling bugs.%s: %w", spec.fkCol, err)
		}
		if orphanCount > 0 {
			return fmt.Errorf("cannot drop legacy bugs.%s: %d row(s) reference missing %s", spec.fkCol, orphanCount, spec.parentTbl)
		}
	}
	return nil
}

func preserveBugsLinksBeforeSwapTx(tx *sql.Tx) error {
	cols, err := readTableColumnSet(tx, "bugs")
	if err != nil {
		return err
	}
	if err := verifyNoNonDefaultRetiredBugDataTx(tx, cols); err != nil {
		return err
	}
	if err := addColumnsIfMissing(tx, []columnMigrationSpec{
		{"bugs", "linked_entity_type", "linked_entity_type TEXT"},
		{"bugs", "linked_entity_key", "linked_entity_key TEXT"},
	}); err != nil {
		return err
	}
	hasRelTbl, err := tableExists(tx, "entity_relationships")
	if err != nil {
		return err
	}
	for _, spec := range []struct{ fkCol, targetType, parentTbl string }{
		{"related_task_id", "task", "tasks"},
		{"feature_id", "feature", "features"},
		{"epic_id", "epic", "epics"},
	} {
		if !cols[spec.fkCol] {
			continue
		}
		if err := backfillOneBugLegacyLinkTx(tx, spec.fkCol, spec.targetType, spec.parentTbl, hasRelTbl); err != nil {
			return err
		}
	}
	return nil
}

func backfillOneBugLegacyLinkTx(tx *sql.Tx, fkCol, targetType, parentTbl string, hasRelTbl bool) error {
	hasParent, err := tableExists(tx, parentTbl)
	if err != nil || !hasParent {
		return err
	}
	qFK := quoteSQLiteIdent(fkCol)
	qParent := quoteSQLiteIdent(parentTbl)
	updQ := fmt.Sprintf(
		`UPDATE bugs SET linked_entity_type = ?, linked_entity_key = (SELECT p.key FROM %s p WHERE p.id = bugs.%s)
		 WHERE bugs.%s IS NOT NULL
		   AND TRIM(COALESCE(bugs.linked_entity_type, '')) = ''
		   AND TRIM(COALESCE(bugs.linked_entity_key, '')) = ''
		   AND EXISTS (SELECT 1 FROM %s p WHERE p.id = bugs.%s)`,
		qParent, qFK, qFK, qParent, qFK,
	)
	if _, err := tx.Exec(updQ, targetType); err != nil {
		return fmt.Errorf("backfill bugs.%s link: %w", fkCol, err)
	}
	if !hasRelTbl {
		return nil
	}
	relQ := fmt.Sprintf(
		`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		 SELECT 'bug', b.id, ?, b.%s, 'related_to' FROM bugs b
		 WHERE b.%s IS NOT NULL AND EXISTS (SELECT 1 FROM %s p WHERE p.id = b.%s)`,
		qFK, qFK, qParent, qFK,
	)
	if _, err := tx.Exec(relQ, targetType); err != nil {
		return fmt.Errorf("backfill bugs.%s entity_relationships: %w", fkCol, err)
	}
	return nil
}

func preserveWorkSessionsEntityKeyBeforeSwapTx(tx *sql.Tx) error {
	cols, err := readTableColumnSet(tx, "work_sessions")
	if err != nil || !cols["task_id"] || !cols["entity_key"] {
		return err
	}
	hasTasks, err := tableExists(tx, "tasks")
	if err != nil || !hasTasks {
		return err
	}
	_, err = tx.Exec(`UPDATE work_sessions SET entity_key = (SELECT t.key FROM tasks t WHERE t.id = work_sessions.task_id) WHERE COALESCE(entity_type, 'task') = 'task' AND entity_key IS NULL AND task_id IS NOT NULL`)
	return err
}

func withStashedReferencingTriggersTx(tx *sql.Tx, table string, fn func() error) error {
	rows, err := tx.Query(
		`SELECT name, sql FROM sqlite_master
		 WHERE type = 'trigger' AND COALESCE(sql, '') != ''
		   AND (LOWER(tbl_name) = LOWER(?) OR LOWER(sql) LIKE '%' || LOWER(?) || '%')
		 ORDER BY rowid ASC`,
		table, table,
	)
	if err != nil {
		return fmt.Errorf("list triggers referencing %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	var triggers []stashedSQLObject
	for rows.Next() {
		var trig stashedSQLObject
		if err := rows.Scan(&trig.name, &trig.sql); err != nil {
			return fmt.Errorf("scan trigger referencing %s: %w", table, err)
		}
		triggers = append(triggers, trig)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate triggers referencing %s: %w", table, err)
	}
	for i := len(triggers) - 1; i >= 0; i-- {
		if _, err := tx.Exec("DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(triggers[i].name)); err != nil {
			return fmt.Errorf("drop trigger %s: %w", triggers[i].name, err)
		}
	}
	if err := fn(); err != nil {
		return err
	}
	return restoreStashedTriggersTx(tx, triggers)
}

func rebuildBaselineTableSwapWithAllowedDropsV37Tx(tx *sql.Tx, table, baselineSQL string, allowedDrops []string) error {
	var fkEnabled int
	if err := tx.QueryRow(`PRAGMA foreign_keys`).Scan(&fkEnabled); err != nil {
		return fmt.Errorf("check PRAGMA foreign_keys before swapping %s: %w", table, err)
	}
	if fkEnabled != 0 {
		return fmt.Errorf("refusing to drop/swap %s while PRAGMA foreign_keys = %d", table, fkEnabled)
	}
	newTable := table + "_new"
	newCreateSQL := strings.Replace(baselineSQL, "CREATE TABLE IF NOT EXISTS "+table, "CREATE TABLE "+newTable, 1)
	if newCreateSQL == baselineSQL {
		return fmt.Errorf("rewrite baseline DDL for %s", table)
	}
	return withStashedViewsTx(tx, func() error {
		return withStashedReferencingTriggersTx(tx, table, func() error {
			return withPreservedSequenceTx(tx, table, func() error {
				// Drop table before rename so SQLite never rewrites child FK targets to *_old.
				if err := execStatements(tx, []namedSQL{
					{"drop stale " + newTable, "DROP TABLE IF EXISTS " + newTable},
					{"create " + newTable, newCreateSQL},
				}); err != nil {
					return err
				}
				if err := verifyNoUnexpectedColumnLoss(tx, table, newTable, allowedDrops); err != nil {
					return err
				}
				copySQL, err := buildIntersectingCopySQL(tx, table, newTable)
				if err != nil {
					return err
				}
				return execStatements(tx, []namedSQL{
					{"copy " + table + " rows", copySQL},
					{"drop old " + table, "DROP TABLE " + table},
					{"rename " + newTable, "ALTER TABLE " + newTable + " RENAME TO " + table},
				})
			})
		})
	})
}
