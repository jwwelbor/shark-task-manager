package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// MigrateFixFeaturesOldForeignKeys fixes foreign key constraints in tasks and
// feature_documents that incorrectly reference "features_old", as well as
// epic_documents, task_documents, and task_relationships referencing "*_old".
func MigrateFixFeaturesOldForeignKeys(db *sql.DB) error {
	return runWithFKOffTx(db, false, migrateFixFeaturesOldForeignKeysTx)
}

func migrateFixFeaturesOldForeignKeysTx(tx *sql.Tx) error {
	needed, err := anyLegacyOldFKFixNeededExec(tx)
	if err != nil {
		return err
	}
	if !needed {
		return nil
	}

	steps := []struct {
		label string
		fn    func(*sql.Tx) error
	}{
		{"features table", fixFeaturesEpicsOldFKTx},
		{"tasks table", fixTasksFeaturesOldFKTx},
		{"feature_documents table", fixFeatureDocumentsFeaturesOldFKTx},
		{"epic_documents table", fixEpicDocumentsEpicsOldFKTx},
		{"task_documents table", fixTaskDocumentsTasksOldFKTx},
		{"task_relationships table", fixTaskRelationshipsTasksOldFKTx},
	}
	for _, step := range steps {
		if err := step.fn(tx); err != nil {
			return fmt.Errorf("failed to fix %s foreign keys: %w", step.label, err)
		}
	}
	return nil
}

func anyLegacyOldFKFixNeededExec(exec sqlExecutor) (bool, error) {
	checks := []struct {
		label string
		fn    func(sqlExecutor) (bool, error)
	}{
		{"features_epics_old", needsFeaturesEpicsOldFKFixExec},
		{"features_old", needsFeaturesOldFKFixExec},
		{"epic_documents", needsEpicDocumentsFKFixExec},
		{"task_documents", needsTaskDocumentsFKFixExec},
		{"task_relationships", needsTaskRelationshipsFKFixExec},
	}
	for _, check := range checks {
		needed, err := check.fn(exec)
		if err != nil {
			return false, fmt.Errorf("failed to check if %s FK fix needed: %w", check.label, err)
		}
		if needed {
			return true, nil
		}
	}
	return false, nil
}

func needsFeaturesEpicsOldFKFixExec(exec sqlExecutor) (bool, error) {
	return tableHasSQLSubstring(exec, "features", "epics_old")
}

// needsFeaturesOldFKFixExec checks if tasks or feature_documents tables reference features_old.
func needsFeaturesOldFKFixExec(exec sqlExecutor) (bool, error) {
	for _, table := range []string{"tasks", "feature_documents"} {
		found, err := tableHasSQLSubstring(exec, table, "features_old")
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}

// needsEpicDocumentsFKFixExec checks if epic_documents table references epics_old.
func needsEpicDocumentsFKFixExec(exec sqlExecutor) (bool, error) {
	return tableHasSQLSubstring(exec, "epic_documents", "epics_old")
}

// needsTaskDocumentsFKFixExec checks if task_documents table references tasks_old.
func needsTaskDocumentsFKFixExec(exec sqlExecutor) (bool, error) {
	return tableHasSQLSubstring(exec, "task_documents", "tasks_old")
}

// needsTaskRelationshipsFKFixExec checks if task_relationships table references tasks_old.
func needsTaskRelationshipsFKFixExec(exec sqlExecutor) (bool, error) {
	return tableHasSQLSubstring(exec, "task_relationships", "tasks_old")
}

// needsTaskNotesFKFixExec checks if task_notes table references tasks_old.
func needsTaskNotesFKFixExec(exec sqlExecutor) (bool, error) {
	return tableHasSQLSubstring(exec, "task_notes", "tasks_old")
}

// needsWorkSessionsFKFixExec checks if work_sessions table references tasks_old.
func needsWorkSessionsFKFixExec(exec sqlExecutor) (bool, error) {
	return tableHasSQLSubstring(exec, "work_sessions", "tasks_old")
}

// fixTasksFeaturesOldFKTx recreates tasks table with correct foreign key.
func fixTasksFeaturesOldFKTx(tx *sql.Tx) error {
	spec, err := statusConstraintTasksRebuildSpecForTx(tx)
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, "features_old", true, spec)
}

// fixFeatureDocumentsFeaturesOldFKTx recreates feature_documents table with correct foreign key.
func fixFeatureDocumentsFeaturesOldFKTx(tx *sql.Tx) error {
	return rebuildTableWithGuardTx(tx, "features_old", false, featureDocumentsRebuildSpec())
}

// fixEpicDocumentsEpicsOldFKTx recreates epic_documents table with correct foreign key.
func fixEpicDocumentsEpicsOldFKTx(tx *sql.Tx) error {
	return rebuildTableWithGuardTx(tx, "epics_old", false, epicDocumentsRebuildSpec())
}

// fixTaskDocumentsTasksOldFKTx recreates task_documents table with correct foreign key.
func fixTaskDocumentsTasksOldFKTx(tx *sql.Tx) error {
	exists, err := tableExists(tx, "task_documents")
	if err != nil || !exists {
		return err
	}
	spec, err := taskDocumentsRebuildSpecForTx(tx)
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, "tasks_old", false, spec)
}

// fixTaskRelationshipsTasksOldFKTx recreates task_relationships table with correct foreign keys.
func fixTaskRelationshipsTasksOldFKTx(tx *sql.Tx) error {
	return rebuildTableWithGuardTx(tx, "tasks_old", false, taskRelationshipsRebuildSpec())
}

// fixTaskNotesTasksOldFKTx fixes the task_notes table's foreign key
// that incorrectly references "tasks_old" instead of "tasks".
func fixTaskNotesTasksOldFKTx(tx *sql.Tx) error {
	spec, err := taskNotesRebuildSpecForTx(tx)
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, "tasks_old", true, spec)
}

// fixWorkSessionsTasksOldFKTx fixes the work_sessions table's foreign key
// that incorrectly references "tasks_old" instead of "tasks".
func fixWorkSessionsTasksOldFKTx(tx *sql.Tx) error {
	spec, err := workSessionsRebuildSpecForTx(tx)
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, "tasks_old", true, spec)
}

func featureDocumentsRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:    "feature_documents",
		oldTable: "feature_documents_old",
		createSQL: `
CREATE TABLE feature_documents (
    feature_id INTEGER NOT NULL,
    document_id INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (feature_id, document_id),
    FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE,
    FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE
);`,
		copySQL:     "",
		dynamicCopy: true,
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_feature_documents_feature_id ON feature_documents(feature_id);`,
			`CREATE INDEX IF NOT EXISTS idx_feature_documents_document_id ON feature_documents(document_id);`,
		},
	}
}

func epicDocumentsRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:    "epic_documents",
		oldTable: "epic_documents_old",
		createSQL: `
CREATE TABLE epic_documents (
    epic_id INTEGER NOT NULL,
    document_id INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (epic_id, document_id),
    FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE,
    FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE
);`,
		copySQL:     "",
		dynamicCopy: true,
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_epic_documents_epic_id ON epic_documents(epic_id);`,
			`CREATE INDEX IF NOT EXISTS idx_epic_documents_document_id ON epic_documents(document_id);`,
		},
	}
}

func taskDocumentsRebuildSpecForTx(tx *sql.Tx) (tableRebuildSpec, error) {
	cols, err := readTableColumnSet(tx, "task_documents")
	if err != nil {
		return tableRebuildSpec{}, fmt.Errorf("inspect task_documents columns: %w", err)
	}
	opt := appendOptionalColDDL(cols, []optionalColSpec{
		{"link_type", "link_type TEXT DEFAULT 'general'", `CREATE INDEX IF NOT EXISTS idx_task_documents_link_type ON task_documents(link_type);`},
	})
	indexes := append([]string{
		`CREATE INDEX IF NOT EXISTS idx_task_documents_task_id ON task_documents(task_id);`,
		`CREATE INDEX IF NOT EXISTS idx_task_documents_document_id ON task_documents(document_id);`,
	}, opt.indexes...)
	return tableRebuildSpec{
		table:       "task_documents",
		oldTable:    "task_documents_old",
		dynamicCopy: true,
		createSQL: `
CREATE TABLE task_documents (
    task_id INTEGER NOT NULL,
    document_id INTEGER NOT NULL,` + opt.ddl + `
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (task_id, document_id),
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE,
    FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE
);`,
		indexes: indexes,
	}, nil
}

func taskRelationshipsRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:    "task_relationships",
		oldTable: "task_relationships_old",
		createSQL: `
CREATE TABLE task_relationships (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    from_task_id INTEGER NOT NULL,
    to_task_id INTEGER NOT NULL,
    relationship_type TEXT CHECK (relationship_type IN (
        'depends_on',
        'blocks',
        'related_to',
        'follows',
        'spawned_from',
        'duplicates',
        'references'
    )) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    FOREIGN KEY (from_task_id) REFERENCES tasks(id) ON DELETE CASCADE,
    FOREIGN KEY (to_task_id) REFERENCES tasks(id) ON DELETE CASCADE,
    UNIQUE(from_task_id, to_task_id, relationship_type)
);`,
		copySQL:     "",
		dynamicCopy: true,
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_from ON task_relationships(from_task_id);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_to ON task_relationships(to_task_id);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_type ON task_relationships(relationship_type);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_from_type ON task_relationships(from_task_id, relationship_type);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_to_type ON task_relationships(to_task_id, relationship_type);`,
		},
	}
}

func taskNotesRebuildSpecForTx(tx *sql.Tx) (tableRebuildSpec, error) {
	cols, err := readTableColumnSet(tx, "task_notes")
	if err != nil {
		return tableRebuildSpec{}, fmt.Errorf("inspect task_notes columns: %w", err)
	}
	opt := appendOptionalColDDL(cols, []optionalColSpec{
		{"metadata", "metadata TEXT", `CREATE INDEX IF NOT EXISTS idx_task_notes_type_task ON task_notes(note_type, task_id);`},
	})
	return tableRebuildSpec{
		table:       "task_notes",
		oldTable:    "task_notes_old",
		dynamicCopy: true,
		createSQL: `
CREATE TABLE task_notes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id INTEGER NOT NULL,
    note_type TEXT CHECK (note_type IN (
        'comment',
        'decision',
        'blocker',
        'solution',
        'reference',
        'implementation',
        'testing',
        'future',
        'question',
        'rejection'
    )) NOT NULL,
    content TEXT NOT NULL,
    created_by TEXT,` + opt.ddl + `
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);`,
		indexes: opt.indexes,
	}, nil
}

func workSessionsRebuildSpecForTx(tx *sql.Tx) (tableRebuildSpec, error) {
	cols, err := readTableColumnSet(tx, "work_sessions")
	if err != nil {
		return tableRebuildSpec{}, fmt.Errorf("inspect work_sessions columns: %w", err)
	}
	if cols["entity_key"] || cols["entity_type"] || cols["session_id"] {
		var idxSQL []string
		for _, s := range workSessionsIndexStatements() {
			idxSQL = append(idxSQL, s.sql)
		}
		return tableRebuildSpec{
			table:       "work_sessions",
			oldTable:    "work_sessions_old",
			dynamicCopy: true,
			createSQL:   strings.Replace(baselineWorkSessionsTableSQL, "CREATE TABLE IF NOT EXISTS work_sessions", "CREATE TABLE work_sessions", 1),
			indexes:     idxSQL,
		}, nil
	}
	return tableRebuildSpec{
		table:    "work_sessions",
		oldTable: "work_sessions_old",
		createSQL: `
CREATE TABLE work_sessions (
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
);`,
		dynamicCopy: true,
	}, nil
}
