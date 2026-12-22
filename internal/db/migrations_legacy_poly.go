package db

import (
	"database/sql"
	"fmt"
)

func migrateToPolymorphicTables(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin polymorphic tables migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := migrateToPolymorphicTablesExec(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit polymorphic tables migration: %w", err)
	}
	return nil
}

func migrateToPolymorphicTablesExec(exec sqlExecutor) error {
	exists, err := tableExists(exec, "entity_documents")
	if err != nil {
		return fmt.Errorf("failed to check entity_documents existence: %w", err)
	}
	if exists {
		var oldDocTablesExist int
		err := exec.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('epic_documents','feature_documents','task_documents','bug_documents','change_card_documents')`).Scan(&oldDocTablesExist)
		if err != nil {
			return fmt.Errorf("failed to check old table existence: %w", err)
		}
		if oldDocTablesExist == 0 {
			if err := createPolymorphicTables(exec); err != nil {
				return fmt.Errorf("create polymorphic tables: %w", err)
			}
			// Also backfill and verify task_history when entity_documents was pre-created
			// before v12 ran (R4-F4 destination-existence sibling sweep).
			if err := migrateHistoryDataToPolymorphic(exec); err != nil {
				return fmt.Errorf("migrate history data: %w", err)
			}
			if err := verifyTaskHistoryCount(exec); err != nil {
				return fmt.Errorf("verify polymorphic migration: %w", err)
			}
			return createPolymorphicCompatibilityViews(exec)
		}
	}
	steps := []struct {
		label string
		fn    func(sqlExecutor) error
	}{
		{"create polymorphic tables", createPolymorphicTables},
		{"migrate document data", migrateDocumentDataToPolymorphic},
		{"migrate history data", migrateHistoryDataToPolymorphic},
		{"verify polymorphic migration", verifyPolymorphicMigration},
		{"drop old document tables", dropOldDocumentAndHistoryTables},
	}
	for _, s := range steps {
		if err := s.fn(exec); err != nil {
			return fmt.Errorf("%s: %w", s.label, err)
		}
	}
	return nil
}

func createPolymorphicTables(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table entity_documents", `CREATE TABLE IF NOT EXISTS entity_documents (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
			entity_id INTEGER NOT NULL,
			document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
			link_type TEXT DEFAULT 'general',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(entity_type, entity_id, document_id)
		)`},
		{"index idx_entity_documents_lookup", `CREATE INDEX IF NOT EXISTS idx_entity_documents_lookup ON entity_documents(entity_type, entity_id)`},
		{"index idx_entity_documents_document", `CREATE INDEX IF NOT EXISTS idx_entity_documents_document ON entity_documents(document_id)`},
		{"table entity_history", `CREATE TABLE IF NOT EXISTS entity_history (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
			entity_id INTEGER NOT NULL, from_status TEXT, to_status TEXT NOT NULL,
			changed_by TEXT, notes TEXT, forced INTEGER NOT NULL DEFAULT 0,
			rejection_reason TEXT, changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`},
		{"index idx_entity_history_lookup", `CREATE INDEX IF NOT EXISTS idx_entity_history_lookup ON entity_history(entity_type, entity_id)`},
		{"index idx_entity_history_time", `CREATE INDEX IF NOT EXISTS idx_entity_history_time ON entity_history(changed_at)`},
		{"index idx_entity_history_entity_time", `CREATE INDEX IF NOT EXISTS idx_entity_history_entity_time ON entity_history(entity_type, entity_id, changed_at)`},
	})
}

func migrateDocumentDataToPolymorphic(exec sqlExecutor) error {
	for _, m := range compatDocumentViews {
		exists, err := tableExists(exec, m.viewName)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		linkExpr := "'general'"
		if m.viewName == "task_documents" {
			linkExpr = "COALESCE(link_type, 'general')"
		}
		query := fmt.Sprintf(`INSERT OR IGNORE INTO entity_documents (entity_type, entity_id, document_id, link_type, created_at)
			SELECT '%s', %s, document_id, %s, created_at
			FROM %s WHERE document_id IN (SELECT id FROM documents)`,
			m.entityType, m.idColumn, linkExpr, m.viewName)
		if _, err := exec.Exec(query); err != nil {
			return fmt.Errorf("failed to migrate %s data: %w", m.viewName, err)
		}
	}
	return nil
}

func migrateHistoryDataToPolymorphic(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_history")
	if err != nil || !exists {
		return err
	}
	hasRej, err := columnExists(exec, "task_history", "rejection_reason")
	if err != nil {
		return fmt.Errorf("failed to inspect task_history.rejection_reason: %w", err)
	}
	rejExpr := "NULL"
	rejNorm := "''"
	if hasRej {
		rejExpr = "rejection_reason"
		rejNorm = "COALESCE(rejection_reason, '')"
	}
	var existingCount int
	if err := exec.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task'`).Scan(&existingCount); err != nil {
		return fmt.Errorf("failed to check existing entity_history data: %w", err)
	}
	if existingCount == 0 {
		q := fmt.Sprintf(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at)
			SELECT 'task', task_id, old_status, new_status, agent, notes, COALESCE(forced, 0), %s, timestamp FROM task_history`, rejExpr)
		if _, err := exec.Exec(q); err != nil {
			return fmt.Errorf("failed to copy task_history data: %w", err)
		}
		return nil
	}
	if _, err := exec.Exec(reconcileRemainingTaskHistorySQL(rejExpr, rejNorm)); err != nil {
		return fmt.Errorf("failed to reconcile remaining task_history data: %w", err)
	}
	return nil
}

func reconcileRemainingTaskHistorySQL(rejExpr, rejNorm string) string {
	return fmt.Sprintf(`WITH th_rows AS (
		SELECT id, task_id, old_status, new_status, agent, notes, COALESCE(forced, 0) AS forced, %s AS rej_val, timestamp,
			COALESCE(old_status, '') AS norm_from, COALESCE(CAST(timestamp AS TEXT), '') AS norm_ts,
			COALESCE(agent, '') AS norm_by, COALESCE(notes, '') AS norm_notes,
			COALESCE(forced, 0) AS norm_forced, %s AS norm_rej,
			ROW_NUMBER() OVER (
				PARTITION BY task_id, COALESCE(old_status, ''), new_status, COALESCE(CAST(timestamp AS TEXT), ''),
					COALESCE(agent, ''), COALESCE(notes, ''), COALESCE(forced, 0), %s
				ORDER BY id ASC
			) AS rn
		FROM task_history
	),
	eh_rows AS (
		SELECT entity_id, COALESCE(from_status, '') AS norm_from, to_status,
			COALESCE(CAST(changed_at AS TEXT), '') AS norm_ts, COALESCE(changed_by, '') AS norm_by,
			COALESCE(notes, '') AS norm_notes, COALESCE(forced, 0) AS norm_forced, %s AS norm_rej,
			ROW_NUMBER() OVER (
				PARTITION BY entity_id, COALESCE(from_status, ''), to_status, COALESCE(CAST(changed_at AS TEXT), ''),
					COALESCE(changed_by, ''), COALESCE(notes, ''), COALESCE(forced, 0), %s
				ORDER BY id ASC
			) AS rn
		FROM entity_history
		WHERE entity_type = 'task'
	)
	INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at)
	SELECT 'task', t.task_id, t.old_status, t.new_status, t.agent, t.notes, t.forced, t.rej_val, t.timestamp
	FROM th_rows t
	LEFT JOIN eh_rows e
		ON e.entity_id = t.task_id AND e.norm_from = t.norm_from AND e.to_status = t.new_status
	   AND e.norm_ts = t.norm_ts AND e.norm_by = t.norm_by AND e.norm_notes = t.norm_notes
	   AND e.norm_forced = t.norm_forced AND e.norm_rej = t.norm_rej AND e.rn = t.rn
	WHERE e.entity_id IS NULL
	ORDER BY t.id ASC`, rejExpr, rejNorm, rejNorm, rejNorm, rejNorm)
}

func verifyPolymorphicMigration(exec sqlExecutor) error {
	for _, m := range compatDocumentViews {
		if err := verifyDocTableCount(exec, m.viewName, m.entityType); err != nil {
			return err
		}
	}
	return verifyTaskHistoryCount(exec)
}

func verifyDocTableCount(exec sqlExecutor, oldTable, entityType string) error {
	exists, err := tableExists(exec, oldTable)
	if err != nil || !exists {
		return err
	}
	var oldCount, newCount int
	if err := exec.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE document_id IN (SELECT id FROM documents)`, oldTable)).Scan(&oldCount); err != nil {
		return fmt.Errorf("failed to count %s rows: %w", oldTable, err)
	}
	if err := exec.QueryRow(`SELECT COUNT(*) FROM entity_documents WHERE entity_type=?`, entityType).Scan(&newCount); err != nil {
		return fmt.Errorf("failed to count entity_documents rows for %s: %w", entityType, err)
	}
	if newCount < oldCount {
		return fmt.Errorf("verification failed: %s had %d rows, entity_documents has %d for %s", oldTable, oldCount, newCount, entityType)
	}
	return nil
}

func verifyTaskHistoryCount(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_history")
	if err != nil || !exists {
		return err
	}
	var oldCount, newCount int
	if err := exec.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&oldCount); err != nil {
		return fmt.Errorf("failed to count task_history rows: %w", err)
	}
	if err := exec.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task'`).Scan(&newCount); err != nil {
		return fmt.Errorf("failed to count entity_history rows for task: %w", err)
	}
	if newCount < oldCount {
		return fmt.Errorf("verification failed: task_history had %d rows, entity_history has %d for task", oldCount, newCount)
	}
	return nil
}

func dropOldDocumentAndHistoryTables(exec sqlExecutor) error {
	for _, m := range compatDocumentViews {
		if _, err := exec.Exec("DROP TABLE IF EXISTS " + m.viewName); err != nil {
			return fmt.Errorf("failed to drop %s: %w", m.viewName, err)
		}
	}
	return createPolymorphicCompatibilityViews(exec)
}

func createPolymorphicCompatibilityViews(exec sqlExecutor) error {
	if err := execStatements(exec, baselineCompatViewStatements()); err != nil {
		return err
	}
	return execStatements(exec, baselineCompatTriggerStatements())
}
