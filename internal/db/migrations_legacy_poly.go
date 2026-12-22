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
		if err := migrateOneLegacyDocTable(exec, m); err != nil {
			return err
		}
	}
	return nil
}

func migrateHistoryDataToPolymorphic(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_history")
	if err != nil || !exists {
		return err
	}
	forcedExpr, rejExpr, rejNorm, err := taskHistoryColumnExprs(exec)
	if err != nil {
		return err
	}
	var existingCount int
	if err := exec.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task'`).Scan(&existingCount); err != nil {
		return fmt.Errorf("failed to check existing entity_history data: %w", err)
	}
	if existingCount == 0 {
		q := fmt.Sprintf(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at)
			SELECT 'task', task_id, old_status, new_status, agent, notes, %s, %s, timestamp FROM task_history ORDER BY id ASC`, forcedExpr, rejExpr)
		if _, err := exec.Exec(q); err != nil {
			return fmt.Errorf("failed to copy task_history data: %w", err)
		}
		return nil
	}
	if _, err := exec.Exec(reconcileRemainingTaskHistorySQL(forcedExpr, rejExpr, rejNorm)); err != nil {
		return fmt.Errorf("failed to reconcile remaining task_history data: %w", err)
	}
	return nil
}

func verifyPolymorphicMigration(exec sqlExecutor) error {
	for _, m := range compatDocumentViews {
		if err := verifyDocTableMigration(exec, m); err != nil {
			return err
		}
	}
	return verifyTaskHistoryCount(exec)
}

func verifyTaskHistoryCount(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_history")
	if err != nil || !exists {
		return err
	}
	forcedExpr, rejExpr, rejNorm, err := taskHistoryColumnExprs(exec)
	if err != nil {
		return err
	}
	var missing int
	if err := exec.QueryRow(countRemainingTaskHistorySQL(forcedExpr, rejExpr, rejNorm)).Scan(&missing); err != nil {
		return fmt.Errorf("failed to verify task_history rows: %w", err)
	}
	if missing > 0 {
		return fmt.Errorf("verification failed: task_history has %d unmigrated row(s) missing from entity_history", missing)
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
