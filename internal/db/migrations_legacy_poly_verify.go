package db

import (
	"fmt"
	"strings"
)

func requiredLegacyDocColumns(exec sqlExecutor, m compatDocViewDef) (map[string]bool, error) {
	cols, err := readTableColumnSet(exec, m.viewName)
	if err != nil {
		return nil, err
	}
	if !cols[strings.ToLower(m.idColumn)] || !cols["document_id"] {
		return nil, fmt.Errorf("verification failed: legacy %s missing required columns (%s, document_id)", m.viewName, m.idColumn)
	}
	return cols, nil
}

// checkLegacyDocNullsAndConflicts rejects NULL required keys unconditionally
// (NULL IN (...) evaluates to NULL and would otherwise be dropped silently) and
// rejects duplicate tuples with conflicting normalized link_type values.
func checkLegacyDocNullsAndConflicts(exec sqlExecutor, m compatDocViewDef, cols map[string]bool) error {
	qTbl := quoteSQLiteIdent(m.viewName)
	qIDCol := quoteSQLiteIdent(m.idColumn)
	var nullCount int
	nullQ := fmt.Sprintf(`SELECT COUNT(*) FROM %s src WHERE src.%s IS NULL OR src."document_id" IS NULL`, qTbl, qIDCol)
	if err := exec.QueryRow(nullQ).Scan(&nullCount); err != nil {
		return fmt.Errorf("check legacy %s nulls: %w", m.viewName, err)
	}
	if nullCount > 0 {
		return fmt.Errorf("verification failed: legacy %s contains %d row(s) with NULL %s or document_id", m.viewName, nullCount, m.idColumn)
	}
	if !cols["link_type"] {
		return nil
	}
	conflictQ := fmt.Sprintf(
		`SELECT COUNT(*) FROM (
			SELECT 1 FROM %s src
			WHERE src."document_id" IN (SELECT id FROM documents)
			GROUP BY src.%s, src."document_id"
			HAVING COUNT(DISTINCT COALESCE(NULLIF(src."link_type", ''), 'general')) > 1
		)`, qTbl, qIDCol,
	)
	var conflicts int
	if err := exec.QueryRow(conflictQ).Scan(&conflicts); err != nil {
		return fmt.Errorf("check legacy %s link_type conflicts: %w", m.viewName, err)
	}
	if conflicts > 0 {
		return fmt.Errorf("verification failed: legacy %s has %d tuple(s) with conflicting link_type", m.viewName, conflicts)
	}
	return nil
}

// migrateOneLegacyDocTable copies one legacy *_documents table into
// entity_documents. Rows with non-NULL IDs whose document_id no longer exists in
// documents are dangling pre-FK orphans and intentionally excluded. For an
// already-present (entity_type, entity_id, document_id), INSERT OR IGNORE keeps
// the destination created_at and any explicit non-'general' destination link_type.
func migrateOneLegacyDocTable(exec sqlExecutor, m compatDocViewDef) error {
	exists, err := tableExists(exec, m.viewName)
	if err != nil || !exists {
		return err
	}
	cols, err := requiredLegacyDocColumns(exec, m)
	if err != nil {
		return err
	}
	if err := checkLegacyDocNullsAndConflicts(exec, m, cols); err != nil {
		return err
	}
	linkExpr := "'general'"
	if cols["link_type"] {
		linkExpr = `COALESCE(NULLIF(src."link_type", ''), 'general')`
	}
	createdAtExpr := "CURRENT_TIMESTAMP"
	if cols["created_at"] {
		createdAtExpr = `COALESCE(src."created_at", CURRENT_TIMESTAMP)`
	}
	qTbl := quoteSQLiteIdent(m.viewName)
	qIDCol := quoteSQLiteIdent(m.idColumn)
	query := fmt.Sprintf(
		`INSERT OR IGNORE INTO entity_documents (entity_type, entity_id, document_id, link_type, created_at)
		 SELECT ?, src.%s, src."document_id", %s, %s
		 FROM %s src
		 WHERE src."document_id" IN (SELECT id FROM documents)`,
		qIDCol, linkExpr, createdAtExpr, qTbl,
	)
	if _, err := exec.Exec(query, m.entityType); err != nil {
		return fmt.Errorf("failed to migrate %s data: %w", m.viewName, err)
	}
	if cols["link_type"] {
		return reconcileLegacyDocLinkTypes(exec, m)
	}
	return nil
}

func reconcileLegacyDocLinkTypes(exec sqlExecutor, m compatDocViewDef) error {
	qTbl := quoteSQLiteIdent(m.viewName)
	qIDCol := quoteSQLiteIdent(m.idColumn)
	query := fmt.Sprintf(
		`UPDATE entity_documents
		 SET link_type = (
			SELECT MIN(src."link_type")
			FROM %s src
			WHERE src.%s = entity_documents.entity_id
			  AND src."document_id" = entity_documents.document_id
			  AND src."document_id" IN (SELECT id FROM documents)
			  AND COALESCE(NULLIF(src."link_type", ''), 'general') <> 'general'
		 )
		 WHERE entity_documents.entity_type = ?
		   AND COALESCE(NULLIF(entity_documents.link_type, ''), 'general') = 'general'
		   AND EXISTS (
			SELECT 1 FROM %s src
			WHERE src.%s = entity_documents.entity_id
			  AND src."document_id" = entity_documents.document_id
			  AND src."document_id" IN (SELECT id FROM documents)
			  AND COALESCE(NULLIF(src."link_type", ''), 'general') <> 'general'
		   )`,
		qTbl, qIDCol, qTbl, qIDCol,
	)
	if _, err := exec.Exec(query, m.entityType); err != nil {
		return fmt.Errorf("reconcile %s link_type: %w", m.viewName, err)
	}
	return nil
}

func verifyDocTableMigration(exec sqlExecutor, m compatDocViewDef) error {
	exists, err := tableExists(exec, m.viewName)
	if err != nil || !exists {
		return err
	}
	cols, err := requiredLegacyDocColumns(exec, m)
	if err != nil {
		return err
	}
	if err := checkLegacyDocNullsAndConflicts(exec, m, cols); err != nil {
		return err
	}
	qTbl := quoteSQLiteIdent(m.viewName)
	qIDCol := quoteSQLiteIdent(m.idColumn)
	var missing int
	missingQ := fmt.Sprintf(
		`SELECT COUNT(*) FROM %s src
		 WHERE src."document_id" IN (SELECT id FROM documents)
		   AND NOT EXISTS (
			SELECT 1 FROM entity_documents ed
			WHERE ed.entity_type = ? AND ed.entity_id = src.%s AND ed.document_id = src."document_id"
		   )`,
		qTbl, qIDCol,
	)
	if err := exec.QueryRow(missingQ, m.entityType).Scan(&missing); err != nil {
		return fmt.Errorf("verify %s associations: %w", m.viewName, err)
	}
	if missing > 0 {
		return fmt.Errorf("verification failed: %s has %d unmigrated row(s) missing from entity_documents for %s", m.viewName, missing, m.entityType)
	}
	if !cols["link_type"] {
		return nil
	}
	return verifyDocTableLinkTypes(exec, m, qTbl, qIDCol)
}

func verifyDocTableLinkTypes(exec sqlExecutor, m compatDocViewDef, qTbl, qIDCol string) error {
	var linkMissing int
	linkQ := fmt.Sprintf(
		`SELECT COUNT(*) FROM %s src
		 WHERE src."document_id" IN (SELECT id FROM documents)
		   AND COALESCE(NULLIF(src."link_type", ''), 'general') <> 'general'
		   AND EXISTS (
			SELECT 1 FROM entity_documents ed
			WHERE ed.entity_type = ? AND ed.entity_id = src.%s AND ed.document_id = src."document_id"
			  AND COALESCE(NULLIF(ed.link_type, ''), 'general') = 'general'
		   )`,
		qTbl, qIDCol,
	)
	if err := exec.QueryRow(linkQ, m.entityType).Scan(&linkMissing); err != nil {
		return fmt.Errorf("verify %s link_type reconciliation: %w", m.viewName, err)
	}
	if linkMissing > 0 {
		return fmt.Errorf("verification failed: %s has %d row(s) whose explicit link_type was not reconciled in entity_documents for %s", m.viewName, linkMissing, m.entityType)
	}
	return nil
}

func taskHistoryColumnExprs(exec sqlExecutor) (forcedExpr, rejExpr, rejNorm string, err error) {
	cols, err := readTableColumnSet(exec, "task_history")
	if err != nil {
		return "", "", "", fmt.Errorf("inspect task_history columns: %w", err)
	}
	forcedExpr = "0"
	if cols["forced"] {
		forcedExpr = "COALESCE(forced, 0)"
	}
	rejExpr = "NULL"
	rejNorm = "''"
	if cols["rejection_reason"] {
		rejExpr = "rejection_reason"
		rejNorm = "COALESCE(rejection_reason, '')"
	}
	return forcedExpr, rejExpr, rejNorm, nil
}

func taskHistoryRemainingCTE(forcedExpr, rejExpr, rejNorm string) string {
	return fmt.Sprintf(`WITH th_rows AS (
		SELECT id, task_id, old_status, new_status, agent, notes, %s AS forced, %s AS rej_val, timestamp,
			COALESCE(old_status, '') AS norm_from, COALESCE(CAST(timestamp AS TEXT), '') AS norm_ts,
			COALESCE(agent, '') AS norm_by, COALESCE(notes, '') AS norm_notes,
			%s AS norm_forced, %s AS norm_rej,
			ROW_NUMBER() OVER (
				PARTITION BY task_id, COALESCE(old_status, ''), new_status, COALESCE(CAST(timestamp AS TEXT), ''),
					COALESCE(agent, ''), COALESCE(notes, ''), %s, %s
				ORDER BY id ASC
			) AS rn
		FROM task_history
	),
	eh_rows AS (
		SELECT entity_id, COALESCE(from_status, '') AS norm_from, to_status,
			COALESCE(CAST(changed_at AS TEXT), '') AS norm_ts, COALESCE(changed_by, '') AS norm_by,
			COALESCE(notes, '') AS norm_notes, COALESCE(forced, 0) AS norm_forced, COALESCE(rejection_reason, '') AS norm_rej,
			ROW_NUMBER() OVER (
				PARTITION BY entity_id, COALESCE(from_status, ''), to_status, COALESCE(CAST(changed_at AS TEXT), ''),
					COALESCE(changed_by, ''), COALESCE(notes, ''), COALESCE(forced, 0), COALESCE(rejection_reason, '')
				ORDER BY id ASC
			) AS rn
		FROM entity_history
		WHERE entity_type = 'task'
	)`, forcedExpr, rejExpr, forcedExpr, rejNorm, forcedExpr, rejNorm)
}

func reconcileRemainingTaskHistorySQL(forcedExpr, rejExpr, rejNorm string) string {
	return taskHistoryRemainingCTE(forcedExpr, rejExpr, rejNorm) + `
	INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at)
	SELECT 'task', t.task_id, t.old_status, t.new_status, t.agent, t.notes, t.forced, t.rej_val, t.timestamp
	FROM th_rows t
	LEFT JOIN eh_rows e
		ON e.entity_id = t.task_id AND e.norm_from = t.norm_from AND e.to_status = t.new_status
	   AND e.norm_ts = t.norm_ts AND e.norm_by = t.norm_by AND e.norm_notes = t.norm_notes
	   AND e.norm_forced = t.norm_forced AND e.norm_rej = t.norm_rej AND e.rn = t.rn
	WHERE e.entity_id IS NULL
	ORDER BY t.id ASC`
}

func countRemainingTaskHistorySQL(forcedExpr, rejExpr, rejNorm string) string {
	return taskHistoryRemainingCTE(forcedExpr, rejExpr, rejNorm) + `
	SELECT COUNT(*)
	FROM th_rows t
	LEFT JOIN eh_rows e
		ON e.entity_id = t.task_id AND e.norm_from = t.norm_from AND e.to_status = t.new_status
	   AND e.norm_ts = t.norm_ts AND e.norm_by = t.norm_by AND e.norm_notes = t.norm_notes
	   AND e.norm_forced = t.norm_forced AND e.norm_rej = t.norm_rej AND e.rn = t.rn
	WHERE e.entity_id IS NULL`
}
