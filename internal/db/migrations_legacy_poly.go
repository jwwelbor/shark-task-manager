package db

import (
	"database/sql"
	"fmt"
)

func migrateToPolymorphicTables(db *sql.DB) error {
	exists, err := tableExists(db, "entity_documents")
	if err != nil {
		return fmt.Errorf("failed to check entity_documents existence: %w", err)
	}
	if exists {
		var oldDocTablesExist int
		err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('epic_documents','feature_documents','task_documents','bug_documents','change_card_documents')`).Scan(&oldDocTablesExist)
		if err != nil {
			return fmt.Errorf("failed to check old table existence: %w", err)
		}
		if oldDocTablesExist == 0 {
			if err := createPolymorphicTables(db); err != nil {
				return fmt.Errorf("create polymorphic tables: %w", err)
			}
			return createPolymorphicCompatibilityViews(db)
		}
	}
	steps := []struct {
		label string
		fn    func(*sql.DB) error
	}{
		{"create polymorphic tables", createPolymorphicTables},
		{"migrate document data", migrateDocumentDataToPolymorphic},
		{"migrate history data", migrateHistoryDataToPolymorphic},
		{"verify polymorphic migration", verifyPolymorphicMigration},
		{"drop old document tables", dropOldDocumentAndHistoryTables},
	}
	for _, s := range steps {
		if err := s.fn(db); err != nil {
			return fmt.Errorf("%s: %w", s.label, err)
		}
	}
	return nil
}

func createPolymorphicTables(db *sql.DB) error {
	return execStatements(db, []namedSQL{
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

func migrateDocumentDataToPolymorphic(db *sql.DB) error {
	for _, m := range compatDocumentViews {
		exists, err := tableExists(db, m.viewName)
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
		if _, err := db.Exec(query); err != nil {
			return fmt.Errorf("failed to migrate %s data: %w", m.viewName, err)
		}
	}
	return nil
}

func migrateHistoryDataToPolymorphic(db *sql.DB) error {
	exists, err := tableExists(db, "task_history")
	if err != nil || !exists {
		return err
	}
	var existingCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task'`).Scan(&existingCount); err != nil {
		return fmt.Errorf("failed to check existing entity_history data: %w", err)
	}
	if existingCount > 0 {
		return nil
	}
	_, err = db.Exec(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at)
		SELECT 'task', task_id, old_status, new_status, agent, notes, COALESCE(forced, 0), rejection_reason, timestamp FROM task_history`)
	if err != nil {
		return fmt.Errorf("failed to copy task_history data: %w", err)
	}
	return nil
}

func verifyPolymorphicMigration(db *sql.DB) error {
	for _, m := range compatDocumentViews {
		if err := verifyDocTableCount(db, m.viewName, m.entityType); err != nil {
			return err
		}
	}
	return verifyTaskHistoryCount(db)
}

func verifyDocTableCount(db *sql.DB, oldTable, entityType string) error {
	exists, err := tableExists(db, oldTable)
	if err != nil || !exists {
		return err
	}
	var oldCount, newCount int
	if err := db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE document_id IN (SELECT id FROM documents)`, oldTable)).Scan(&oldCount); err != nil {
		return fmt.Errorf("failed to count %s rows: %w", oldTable, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM entity_documents WHERE entity_type=?`, entityType).Scan(&newCount); err != nil {
		return fmt.Errorf("failed to count entity_documents rows for %s: %w", entityType, err)
	}
	if newCount < oldCount {
		return fmt.Errorf("verification failed: %s had %d rows, entity_documents has %d for %s", oldTable, oldCount, newCount, entityType)
	}
	return nil
}

func verifyTaskHistoryCount(db *sql.DB) error {
	exists, err := tableExists(db, "task_history")
	if err != nil || !exists {
		return err
	}
	var oldCount, newCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&oldCount); err != nil {
		return fmt.Errorf("failed to count task_history rows: %w", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task'`).Scan(&newCount); err != nil {
		return fmt.Errorf("failed to count entity_history rows for task: %w", err)
	}
	if newCount < oldCount {
		return fmt.Errorf("verification failed: task_history had %d rows, entity_history has %d for task", oldCount, newCount)
	}
	return nil
}

func dropOldDocumentAndHistoryTables(db *sql.DB) error {
	for _, m := range compatDocumentViews {
		if _, err := db.Exec("DROP TABLE IF EXISTS " + m.viewName); err != nil {
			return fmt.Errorf("failed to drop %s: %w", m.viewName, err)
		}
	}
	return createPolymorphicCompatibilityViews(db)
}

func createPolymorphicCompatibilityViews(db *sql.DB) error {
	if err := execStatements(db, baselineCompatViewStatements()); err != nil {
		return err
	}
	return execStatements(db, baselineCompatTriggerStatements())
}
