package db

import (
	"database/sql"
	"fmt"
)

type columnMigrationSpec struct {
	table string
	name  string
	ddl   string
}

func addColumnsIfMissing(exec sqlExecutor, cols []columnMigrationSpec) error {
	for _, col := range cols {
		exists, err := columnExists(exec, col.table, col.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		stmt := fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s`, col.table, col.ddl)
		if _, err := exec.Exec(stmt); err != nil {
			return fmt.Errorf("failed to add %s to %s: %w", col.name, col.table, err)
		}
	}
	return nil
}

func migrateCorePreQuestionColumns(exec sqlExecutor) error {
	cols := []columnMigrationSpec{
		{"epics", "file_path", "file_path TEXT"},
		{"features", "file_path", "file_path TEXT"},
		{"features", "description", "description TEXT"},
		{"tasks", "file_path", "file_path TEXT"},
		{"tasks", "execution_order", "execution_order INTEGER NULL"},
		{"features", "execution_order", "execution_order INTEGER NULL"},
	}
	if err := addColumnsIfMissing(exec, cols); err != nil {
		return err
	}
	if exists, err := tableExists(exec, "task_history"); err != nil {
		return err
	} else if exists {
		return addColumnsIfMissing(exec, []columnMigrationSpec{
			{"task_history", "forced", "forced BOOLEAN DEFAULT FALSE"},
		})
	}
	return nil
}

func ensurePreQuestionIndexes(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"index idx_epics_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_epics_key ON epics(key)`},
		{"index idx_epics_status", `CREATE INDEX IF NOT EXISTS idx_epics_status ON epics(status)`},
		{"index idx_epics_file_path", `CREATE INDEX IF NOT EXISTS idx_epics_file_path ON epics(file_path)`},
		{"index idx_epics_slug", `CREATE INDEX IF NOT EXISTS idx_epics_slug ON epics(slug)`},
		{"index idx_features_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_features_key ON features(key)`},
		{"index idx_features_epic_id", `CREATE INDEX IF NOT EXISTS idx_features_epic_id ON features(epic_id)`},
		{"index idx_features_status", `CREATE INDEX IF NOT EXISTS idx_features_status ON features(status)`},
		{"index idx_features_file_path", `CREATE INDEX IF NOT EXISTS idx_features_file_path ON features(file_path)`},
		{"index idx_features_slug", `CREATE INDEX IF NOT EXISTS idx_features_slug ON features(slug)`},
		{"index idx_tasks_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_key ON tasks(key)`},
		{"index idx_tasks_feature_id", `CREATE INDEX IF NOT EXISTS idx_tasks_feature_id ON tasks(feature_id)`},
		{"index idx_tasks_status", `CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status)`},
		{"index idx_tasks_agent_type", `CREATE INDEX IF NOT EXISTS idx_tasks_agent_type ON tasks(agent_type)`},
		{"index idx_tasks_status_priority", `CREATE INDEX IF NOT EXISTS idx_tasks_status_priority ON tasks(status, priority)`},
		{"index idx_tasks_priority", `CREATE INDEX IF NOT EXISTS idx_tasks_priority ON tasks(priority)`},
		{"index idx_tasks_file_path", `CREATE INDEX IF NOT EXISTS idx_tasks_file_path ON tasks(file_path)`},
		{"index idx_tasks_slug", `CREATE INDEX IF NOT EXISTS idx_tasks_slug ON tasks(slug)`},
		{"index idx_ideas_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_ideas_key ON ideas(key)`},
		{"index idx_ideas_status", `CREATE INDEX IF NOT EXISTS idx_ideas_status ON ideas(status)`},
		{"index idx_ideas_created_date", `CREATE INDEX IF NOT EXISTS idx_ideas_created_date ON ideas(created_date DESC)`},
		{"index idx_ideas_priority", `CREATE INDEX IF NOT EXISTS idx_ideas_priority ON ideas(priority)`},
		{"trigger epics_updated_at", updatedAtTriggerSQL("epics")},
		{"trigger features_updated_at", updatedAtTriggerSQL("features")},
		{"trigger tasks_updated_at", updatedAtTriggerSQL("tasks")},
		{"trigger ideas_updated_at", updatedAtTriggerSQL("ideas")},
	})
}

func migrateSlugColumns(exec sqlExecutor) error {
	return addColumnsIfMissing(exec, []columnMigrationSpec{
		{"epics", "slug", "slug TEXT"},
		{"features", "slug", "slug TEXT"},
		{"tasks", "slug", "slug TEXT"},
	})
}

func migrateDocumentTables(exec sqlExecutor) error {
	entityDocsExists, err := tableExists(exec, "entity_documents")
	if err != nil {
		return fmt.Errorf("failed to check entity_documents existence: %w", err)
	}
	if entityDocsExists {
		docsExist, err := tableExists(exec, "documents")
		if err != nil {
			return fmt.Errorf("failed to check documents table: %w", err)
		}
		if !docsExist {
			return fmt.Errorf("documents table not created")
		}
		return execStatements(exec, []namedSQL{
			{"index idx_documents_title", `CREATE INDEX IF NOT EXISTS idx_documents_title ON documents(title)`},
			{"index idx_documents_file_path", `CREATE INDEX IF NOT EXISTS idx_documents_file_path ON documents(file_path)`},
		})
	}
	var tablesExist int
	err = exec.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master
		WHERE type='table' AND name IN ('documents', 'epic_documents', 'feature_documents', 'task_documents')
	`).Scan(&tablesExist)
	if err != nil {
		return fmt.Errorf("failed to check document tables: %w", err)
	}
	if tablesExist != 4 {
		return fmt.Errorf("document tables not created: expected 4 tables, found %d", tablesExist)
	}
	return nil
}

func migrateCompletionMetadata(exec sqlExecutor) error {
	cols := []columnMigrationSpec{
		{"tasks", "completed_by", "completed_by TEXT"},
		{"tasks", "completion_notes", "completion_notes TEXT"},
		{"tasks", "files_changed", "files_changed TEXT"},
		{"tasks", "tests_passed", "tests_passed BOOLEAN DEFAULT 0"},
		{"tasks", "verification_status", "verification_status TEXT CHECK(verification_status IN ('pending', 'verified', 'needs_rework')) DEFAULT 'pending'"},
		{"tasks", "time_spent_minutes", "time_spent_minutes INTEGER"},
	}
	if err := addColumnsIfMissing(exec, cols); err != nil {
		return err
	}
	return execStatements(exec, []namedSQL{
		{"index idx_tasks_completed_by", `CREATE INDEX IF NOT EXISTS idx_tasks_completed_by ON tasks(completed_by)`},
		{"index idx_tasks_verification_status", `CREATE INDEX IF NOT EXISTS idx_tasks_verification_status ON tasks(verification_status)`},
	})
}

func migrateDropTaskCriteria(exec sqlExecutor) error {
	_, err := exec.Exec("DROP TABLE IF EXISTS task_criteria")
	return err
}

func migrateWorkSessionsAndContext(exec sqlExecutor) error {
	exists, err := tableExists(exec, "work_sessions")
	if err != nil {
		return fmt.Errorf("failed to check work_sessions table: %w", err)
	}
	if !exists {
		if err := createLegacyWorkSessionsTable(exec); err != nil {
			return err
		}
	}
	return addColumnsIfMissing(exec, []columnMigrationSpec{
		{"tasks", "context_data", "context_data TEXT"},
	})
}

func createLegacyWorkSessionsTable(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table work_sessions", `CREATE TABLE work_sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			agent_id TEXT,
			started_at TIMESTAMP NOT NULL,
			ended_at TIMESTAMP,
			outcome TEXT CHECK (outcome IN ('completed', 'paused', 'blocked')),
			session_notes TEXT,
			context_snapshot TEXT,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`},
		{"index idx_work_sessions_task_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_task_id ON work_sessions(task_id)`},
		{"index idx_work_sessions_agent_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_agent_id ON work_sessions(agent_id)`},
		{"index idx_work_sessions_started_at", `CREATE INDEX IF NOT EXISTS idx_work_sessions_started_at ON work_sessions(started_at)`},
		{"index idx_work_sessions_active", `CREATE INDEX IF NOT EXISTS idx_work_sessions_active ON work_sessions(task_id, ended_at) WHERE ended_at IS NULL`},
	})
}

func migrateStatusOverrideColumn(exec sqlExecutor) error {
	exists, err := columnExists(exec, "features", "status_override")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"add features.status_override", `ALTER TABLE features ADD COLUMN status_override BOOLEAN DEFAULT 0`})
	}
	stmts = append(stmts, namedSQL{"index idx_features_status_override", `CREATE INDEX IF NOT EXISTS idx_features_status_override ON features(status_override)`})
	return execStatements(exec, stmts)
}

func migrateIdeasOrderColumnTx(tx *sql.Tx) error {
	exists, err := tableExists(tx, "ideas")
	if err != nil || !exists {
		return err
	}
	hasOrder, err := columnExists(tx, "ideas", "order")
	if err != nil {
		return err
	}
	hasDisplayOrder, err := columnExists(tx, "ideas", "display_order")
	if err != nil {
		return err
	}
	if !hasOrder {
		return nil
	}
	if hasDisplayOrder {
		_, err := tx.Exec(`UPDATE ideas SET display_order = "order" WHERE display_order IS NULL AND "order" IS NOT NULL`)
		return err
	}
	return rebuildIdeasWithDisplayOrderTx(tx)
}

func rebuildIdeasWithDisplayOrder(db *sql.DB) error {
	return withMigrationTx(db, rebuildIdeasWithDisplayOrderTx)
}

func rebuildIdeasWithDisplayOrderTx(tx *sql.Tx) error {
	cols, err := readTableColumnSet(tx, "ideas")
	if err != nil {
		return err
	}
	sizeCol := ""
	copySizeCol := ""
	copySizeExpr := ""
	if cols["size"] {
		sizeCol = ", size INTEGER NULL"
		copySizeCol = ", size"
		copySizeExpr = ", size"
	}
	stmts := []namedSQL{
		{"create ideas_new", `CREATE TABLE ideas_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, description TEXT,
			created_date TIMESTAMP NOT NULL,
			priority INTEGER CHECK (priority >= 1 AND priority <= 10),
			display_order INTEGER, notes TEXT, related_docs TEXT, dependencies TEXT,
			status TEXT NOT NULL CHECK (status IN ('new', 'on_hold', 'converted', 'archived')) DEFAULT 'new',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			converted_to_type TEXT CHECK (converted_to_type IN ('epic', 'feature', 'task')),
			converted_to_key TEXT, converted_at TIMESTAMP` + sizeCol + `
		)`},
		{"copy ideas rows", `INSERT INTO ideas_new (
			id, key, title, description, created_date, priority, display_order,
			notes, related_docs, dependencies, status, created_at, updated_at,
			converted_to_type, converted_to_key, converted_at` + copySizeCol + `
		) SELECT id, key, title, description, created_date, priority, "order",
			notes, related_docs, dependencies, status, created_at, updated_at,
			converted_to_type, converted_to_key, converted_at` + copySizeExpr + ` FROM ideas`},
		{"drop old ideas", `DROP TABLE ideas`},
		{"rename ideas_new", `ALTER TABLE ideas_new RENAME TO ideas`},
		{"index idx_ideas_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_ideas_key ON ideas(key)`},
		{"index idx_ideas_status", `CREATE INDEX IF NOT EXISTS idx_ideas_status ON ideas(status)`},
		{"index idx_ideas_created_date", `CREATE INDEX IF NOT EXISTS idx_ideas_created_date ON ideas(created_date DESC)`},
		{"index idx_ideas_priority", `CREATE INDEX IF NOT EXISTS idx_ideas_priority ON ideas(priority)`},
		{"trigger ideas_updated_at", updatedAtTriggerSQL("ideas")},
	}
	return withStashedViewsTx(tx, func() error {
		return withPreservedSequenceTx(tx, "ideas", func() error {
			return execStatements(tx, stmts)
		})
	})
}

func migrateDropCustomFolderPath(db *sql.DB) error {
	return withMigrationTx(db, migrateDropCustomFolderPathTx)
}

func migrateDropCustomFolderPathTx(tx *sql.Tx) error {
	return withStashedViewsTx(tx, func() error {
		return dropCustomFolderPathColsTx(tx)
	})
}

func dropCustomFolderPathColsTx(tx *sql.Tx) error {
	for _, spec := range []struct{ table, index string }{
		{"epics", "idx_epics_custom_folder_path"},
		{"features", "idx_features_custom_folder_path"},
	} {
		exists, err := columnExists(tx, spec.table, "custom_folder_path")
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		stmts := []namedSQL{
			{"drop " + spec.index, "DROP INDEX IF EXISTS " + spec.index},
			{"drop custom_folder_path from " + spec.table, "ALTER TABLE " + spec.table + " DROP COLUMN custom_folder_path"},
		}
		if err := execStatements(tx, stmts); err != nil {
			return err
		}
	}
	return nil
}

func migrateTaskNotesMetadata(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_notes")
	if err != nil || !exists {
		return err
	}
	if err := addColumnsIfMissing(exec, []columnMigrationSpec{
		{"task_notes", "metadata", "metadata TEXT"},
	}); err != nil {
		return err
	}
	_, err = exec.Exec(`CREATE INDEX IF NOT EXISTS idx_task_notes_type_task ON task_notes(note_type, task_id)`)
	if err != nil {
		return fmt.Errorf("failed to create index on task_notes(note_type, task_id): %w", err)
	}
	return nil
}

func migrateTaskHistoryRejectionReason(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_history")
	if err != nil || !exists {
		return err
	}
	if err := addColumnsIfMissing(exec, []columnMigrationSpec{
		{"task_history", "rejection_reason", "rejection_reason TEXT"},
	}); err != nil {
		return err
	}
	_, err = exec.Exec(`CREATE INDEX IF NOT EXISTS idx_task_history_rejection_reason ON task_history(rejection_reason) WHERE rejection_reason IS NOT NULL`)
	if err != nil {
		return fmt.Errorf("failed to create index on task_history(rejection_reason): %w", err)
	}
	return nil
}

func migrateTaskDocumentsLinkType(exec sqlExecutor) error {
	exists, err := tableExists(exec, "task_documents")
	if err != nil || !exists {
		return err
	}
	if err := addColumnsIfMissing(exec, []columnMigrationSpec{
		{"task_documents", "link_type", "link_type TEXT DEFAULT 'general'"},
	}); err != nil {
		return err
	}
	_, err = exec.Exec(`CREATE INDEX IF NOT EXISTS idx_task_documents_link_type ON task_documents(link_type)`)
	if err != nil {
		return fmt.Errorf("failed to create index on task_documents(link_type): %w", err)
	}
	return nil
}
