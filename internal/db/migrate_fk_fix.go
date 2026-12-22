package db

import (
	"database/sql"
	"fmt"
)

// MigrateFixFeaturesOldForeignKeys fixes foreign key constraints in tasks and
// feature_documents that incorrectly reference "features_old", as well as
// epic_documents, task_documents, and task_relationships referencing "*_old".
func MigrateFixFeaturesOldForeignKeys(db *sql.DB) error {
	needed, err := anyLegacyOldFKFixNeeded(db)
	if err != nil {
		return err
	}
	if !needed {
		return nil
	}

	steps := []struct {
		label string
		fn    func(*sql.DB) error
	}{
		{"tasks table", fixTasksFeaturesOldFK},
		{"feature_documents table", fixFeatureDocumentsFeaturesOldFK},
		{"epic_documents table", fixEpicDocumentsEpicsOldFK},
		{"task_documents table", fixTaskDocumentsTasksOldFK},
		{"task_relationships table", fixTaskRelationshipsTasksOldFK},
	}
	for _, step := range steps {
		if err := step.fn(db); err != nil {
			return fmt.Errorf("failed to fix %s foreign keys: %w", step.label, err)
		}
	}
	return nil
}

func anyLegacyOldFKFixNeeded(db *sql.DB) (bool, error) {
	checks := []struct {
		label string
		fn    func(*sql.DB) (bool, error)
	}{
		{"features_old", needsFeaturesOldFKFix},
		{"epic_documents", needsEpicDocumentsFKFix},
		{"task_documents", needsTaskDocumentsFKFix},
		{"task_relationships", needsTaskRelationshipsFKFix},
	}
	for _, check := range checks {
		needed, err := check.fn(db)
		if err != nil {
			return false, fmt.Errorf("failed to check if %s FK fix needed: %w", check.label, err)
		}
		if needed {
			return true, nil
		}
	}
	return false, nil
}

// needsFeaturesOldFKFix checks if tasks or feature_documents tables reference features_old.
func needsFeaturesOldFKFix(db *sql.DB) (bool, error) {
	for _, table := range []string{"tasks", "feature_documents"} {
		found, err := tableHasSQLSubstring(db, table, "features_old")
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}

// needsEpicDocumentsFKFix checks if epic_documents table references epics_old.
func needsEpicDocumentsFKFix(db *sql.DB) (bool, error) {
	return tableHasSQLSubstring(db, "epic_documents", "epics_old")
}

// needsTaskDocumentsFKFix checks if task_documents table references tasks_old.
func needsTaskDocumentsFKFix(db *sql.DB) (bool, error) {
	return tableHasSQLSubstring(db, "task_documents", "tasks_old")
}

// needsTaskRelationshipsFKFix checks if task_relationships table references tasks_old.
func needsTaskRelationshipsFKFix(db *sql.DB) (bool, error) {
	return tableHasSQLSubstring(db, "task_relationships", "tasks_old")
}

// needsTaskNotesFKFix checks if task_notes table references tasks_old.
func needsTaskNotesFKFix(db *sql.DB) (bool, error) {
	return tableHasSQLSubstring(db, "task_notes", "tasks_old")
}

// needsWorkSessionsFKFix checks if work_sessions table references tasks_old.
func needsWorkSessionsFKFix(db *sql.DB) (bool, error) {
	return tableHasSQLSubstring(db, "work_sessions", "tasks_old")
}

// fixTasksFeaturesOldFK recreates tasks table with correct foreign key.
func fixTasksFeaturesOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "features_old", true, false, tasksFeaturesOldRebuildSpec())
}

// fixFeatureDocumentsFeaturesOldFK recreates feature_documents table with correct foreign key.
func fixFeatureDocumentsFeaturesOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "features_old", false, false, featureDocumentsRebuildSpec())
}

// fixEpicDocumentsEpicsOldFK recreates epic_documents table with correct foreign key.
func fixEpicDocumentsEpicsOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "epics_old", false, false, epicDocumentsRebuildSpec())
}

// fixTaskDocumentsTasksOldFK recreates task_documents table with correct foreign key.
func fixTaskDocumentsTasksOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "tasks_old", false, false, taskDocumentsRebuildSpec())
}

// fixTaskRelationshipsTasksOldFK recreates task_relationships table with correct foreign keys.
func fixTaskRelationshipsTasksOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "tasks_old", false, false, taskRelationshipsRebuildSpec())
}

// fixTaskNotesTasksOldFK fixes the task_notes table's foreign key
// that incorrectly references "tasks_old" instead of "tasks".
func fixTaskNotesTasksOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "tasks_old", true, true, taskNotesRebuildSpec())
}

// fixWorkSessionsTasksOldFK fixes the work_sessions table's foreign key
// that incorrectly references "tasks_old" instead of "tasks".
func fixWorkSessionsTasksOldFK(db *sql.DB) error {
	return rebuildTableWithGuard(db, "tasks_old", true, true, workSessionsRebuildSpec())
}

func tasksFeaturesOldRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:     "tasks",
		oldTable:  "tasks_old",
		createSQL: modernTasksCreateSQL,
		copySQL:   `INSERT INTO tasks SELECT * FROM tasks_old;`,
		indexes: []string{
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_key ON tasks(key);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_feature_id ON tasks(feature_id);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_agent_type ON tasks(agent_type);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_file_path ON tasks(file_path);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_slug ON tasks(slug);`,
		},
		dropTriggerSQL:   `DROP TRIGGER IF EXISTS tasks_updated_at;`,
		createTriggerSQL: tasksUpdatedAtTriggerSQL,
	}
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
		copySQL: `INSERT INTO feature_documents SELECT * FROM feature_documents_old;`,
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
		copySQL: `INSERT INTO epic_documents SELECT * FROM epic_documents_old;`,
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_epic_documents_epic_id ON epic_documents(epic_id);`,
			`CREATE INDEX IF NOT EXISTS idx_epic_documents_document_id ON epic_documents(document_id);`,
		},
	}
}

func taskDocumentsRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:    "task_documents",
		oldTable: "task_documents_old",
		createSQL: `
CREATE TABLE task_documents (
    task_id INTEGER NOT NULL,
    document_id INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (task_id, document_id),
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE,
    FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE
);`,
		copySQL: `INSERT INTO task_documents SELECT * FROM task_documents_old;`,
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_task_documents_task_id ON task_documents(task_id);`,
			`CREATE INDEX IF NOT EXISTS idx_task_documents_document_id ON task_documents(document_id);`,
		},
	}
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
		copySQL: `INSERT INTO task_relationships SELECT * FROM task_relationships_old;`,
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_from ON task_relationships(from_task_id);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_to ON task_relationships(to_task_id);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_type ON task_relationships(relationship_type);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_from_type ON task_relationships(from_task_id, relationship_type);`,
			`CREATE INDEX IF NOT EXISTS idx_task_relationships_to_type ON task_relationships(to_task_id, relationship_type);`,
		},
	}
}

func taskNotesRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:    "task_notes",
		oldTable: "task_notes_old",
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
        'question'
    )) NOT NULL,
    content TEXT NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);`,
		copySQL: `INSERT INTO task_notes SELECT * FROM task_notes_old;`,
	}
}

func workSessionsRebuildSpec() tableRebuildSpec {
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
		copySQL: `INSERT INTO work_sessions SELECT * FROM work_sessions_old;`,
	}
}
