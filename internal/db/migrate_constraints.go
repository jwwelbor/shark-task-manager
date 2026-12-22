package db

import (
	"database/sql"
	"fmt"
	"strings"
)

const statusCheckPattern = "status TEXT NOT NULL CHECK"

// MigrateRemoveStatusCheckConstraints removes CHECK constraints on status columns
// from epics, features, and tasks tables to allow workflow-defined statuses.
func MigrateRemoveStatusCheckConstraints(db *sql.DB) error {
	return runWithFKOffTx(db, false, migrateRemoveStatusCheckConstraintsTx)
}

func migrateRemoveStatusCheckConstraintsTx(tx *sql.Tx) error {
	needsMigration, err := needsStatusConstraintRemovalExec(tx)
	if err != nil {
		return fmt.Errorf("failed to check if status constraint removal needed: %w", err)
	}
	if !needsMigration {
		return nil
	}
	if err := migrateTasksStatusConstraintTx(tx); err != nil {
		return fmt.Errorf("failed to migrate tasks status constraint: %w", err)
	}
	if err := migrateEpicsStatusConstraintTx(tx); err != nil {
		return fmt.Errorf("failed to migrate epics status constraint: %w", err)
	}
	if err := migrateFeaturesStatusConstraintTx(tx); err != nil {
		return fmt.Errorf("failed to migrate features status constraint: %w", err)
	}
	return nil
}

// needsStatusConstraintRemovalExec checks if any table has CHECK constraints on status column.
func needsStatusConstraintRemovalExec(exec sqlExecutor) (bool, error) {
	for _, table := range []string{"tasks", "epics", "features"} {
		createSQL, err := readTableCreateSQL(exec, table)
		if err != nil {
			return false, fmt.Errorf("failed to get schema for %s: %w", table, err)
		}
		if createSQL == "" {
			return false, fmt.Errorf("failed to get schema for %s: %w", table, sql.ErrNoRows)
		}
		// Match "status TEXT NOT NULL CHECK" specifically to avoid matching verification_status.
		if strings.Contains(createSQL, statusCheckPattern) || (table == "tasks" && strings.Contains(createSQL, "agent_type TEXT CHECK")) {
			return true, nil
		}
	}
	return false, nil
}

// migrateTaskHistoryForeignKey fixes the task_history foreign key reference
// for databases where tasks was already migrated but task_history still
// references the old "tasks_old" table.
func migrateTaskHistoryForeignKey(db *sql.DB) error {
	return runWithFKOffTx(db, false, migrateTaskHistoryForeignKeyTx)
}

func migrateTaskHistoryForeignKeyTx(tx *sql.Tx) error {
	exists, err := tableExists(tx, "task_history")
	if err != nil {
		return fmt.Errorf("failed to check task_history existence: %w", err)
	}
	if !exists {
		return nil
	}
	spec, err := taskHistoryRebuildSpecForTx(tx)
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, "tasks_old", true, spec)
}

// migrateTasksStatusConstraintTx removes status CHECK constraint from tasks table
// and rebuilds task_history so its foreign key references the new tasks table.
func migrateTasksStatusConstraint(db *sql.DB) error {
	return runWithFKOffTx(db, false, migrateTasksStatusConstraintTx)
}

func migrateTasksStatusConstraintTx(tx *sql.Tx) error {
	createSQL, err := readTableCreateSQL(tx, "tasks")
	if err != nil {
		return fmt.Errorf("failed to get tasks schema: %w", err)
	}
	if createSQL == "" {
		return fmt.Errorf("failed to get tasks schema: %w", sql.ErrNoRows)
	}
	if !strings.Contains(createSQL, statusCheckPattern) && !strings.Contains(createSQL, "agent_type TEXT CHECK") {
		return nil
	}

	thSpec, err := taskHistoryRebuildSpecForTx(tx)
	if err != nil {
		return err
	}
	return withStashedViewsTx(tx, func() error {
		if err := rebuildTableWithoutDrop(tx, statusConstraintTasksRebuildSpec()); err != nil {
			return err
		}
		if err := rebuildTableWithoutDrop(tx, thSpec); err != nil {
			return err
		}
		if _, err := tx.Exec(`DROP TABLE task_history_old;`); err != nil {
			return fmt.Errorf("failed to drop old task_history table: %w", err)
		}
		if _, err := tx.Exec(`DROP TABLE tasks_old;`); err != nil {
			return fmt.Errorf("failed to drop old tasks table: %w", err)
		}
		return nil
	})
}

// migrateEpicsStatusConstraintTx removes status CHECK constraint from epics table.
func migrateEpicsStatusConstraintTx(tx *sql.Tx) error {
	hasCustomPath, err := columnExists(tx, "epics", "custom_folder_path")
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, statusCheckPattern, true, statusConstraintEpicsRebuildSpec(hasCustomPath))
}

// migrateFeaturesStatusConstraintTx removes status CHECK constraint from features table.
func migrateFeaturesStatusConstraintTx(tx *sql.Tx) error {
	hasCustomPath, err := columnExists(tx, "features", "custom_folder_path")
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, statusCheckPattern, true, statusConstraintFeaturesRebuildSpec(hasCustomPath))
}

func fixFeaturesEpicsOldFKTx(tx *sql.Tx) error {
	exists, err := tableExists(tx, "features")
	if err != nil || !exists {
		return err
	}
	hasCustomPath, err := columnExists(tx, "features", "custom_folder_path")
	if err != nil {
		return err
	}
	return rebuildTableWithGuardTx(tx, "epics_old", false, statusConstraintFeaturesRebuildSpec(hasCustomPath))
}

func taskHistoryRebuildSpecForTx(tx *sql.Tx) (tableRebuildSpec, error) {
	hasRej, err := columnExists(tx, "task_history", "rejection_reason")
	if err != nil {
		return tableRebuildSpec{}, fmt.Errorf("inspect task_history.rejection_reason: %w", err)
	}
	rejCol := ""
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_task_history_task_id ON task_history(task_id);`,
		`CREATE INDEX IF NOT EXISTS idx_task_history_timestamp ON task_history(timestamp DESC);`,
	}
	if hasRej {
		rejCol = "\n    rejection_reason TEXT,"
		indexes = append(indexes, `CREATE INDEX IF NOT EXISTS idx_task_history_rejection_reason ON task_history(rejection_reason) WHERE rejection_reason IS NOT NULL;`)
	}
	return tableRebuildSpec{
		table:       "task_history",
		oldTable:    "task_history_old",
		dynamicCopy: true,
		createSQL: `
CREATE TABLE task_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id INTEGER NOT NULL,
    old_status TEXT,
    new_status TEXT NOT NULL,
    agent TEXT,
    notes TEXT,
    forced BOOLEAN DEFAULT FALSE,` + rejCol + `
    timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);`,
		indexes: indexes,
	}, nil
}

const (
	modernTasksCreateSQL = `
CREATE TABLE tasks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    feature_id INTEGER NOT NULL,
    key TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    description TEXT,
    status TEXT NOT NULL,
    agent_type TEXT,
    priority INTEGER NOT NULL DEFAULT 5 CHECK (priority >= 1 AND priority <= 10),
    depends_on TEXT,
    assigned_agent TEXT,
    file_path TEXT,
    blocked_reason TEXT,
    execution_order INTEGER NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    started_at TIMESTAMP,
    completed_at TIMESTAMP,
    blocked_at TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_by TEXT,
    completion_notes TEXT,
    files_changed TEXT,
    tests_passed BOOLEAN DEFAULT 0,
    verification_status TEXT CHECK(verification_status IN ('pending', 'verified', 'needs_rework')) DEFAULT 'pending',
    time_spent_minutes INTEGER,
    context_data TEXT,
    slug TEXT,

    FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
);`
)

func statusConstraintTasksRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:       "tasks",
		oldTable:    "tasks_old",
		createSQL:   modernTasksCreateSQL,
		dynamicCopy: true,
		indexes: []string{
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_key ON tasks(key);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_feature_id ON tasks(feature_id);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_agent_type ON tasks(agent_type);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_status_priority ON tasks(status, priority);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_priority ON tasks(priority);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_file_path ON tasks(file_path);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_completed_by ON tasks(completed_by);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_verification_status ON tasks(verification_status);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_slug ON tasks(slug);`,
		},
		dropTriggerSQL:   `DROP TRIGGER IF EXISTS tasks_updated_at;`,
		createTriggerSQL: tasksUpdatedAtTriggerSQL,
	}
}

func statusConstraintEpicsRebuildSpec(includeCustomFolderPath bool) tableRebuildSpec {
	customCol := ""
	indexes := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_epics_key ON epics(key);`,
		`CREATE INDEX IF NOT EXISTS idx_epics_status ON epics(status);`,
		`CREATE INDEX IF NOT EXISTS idx_epics_file_path ON epics(file_path);`,
		`CREATE INDEX IF NOT EXISTS idx_epics_slug ON epics(slug);`,
	}
	if includeCustomFolderPath {
		customCol = "\n    custom_folder_path TEXT,"
		indexes = append(indexes, `CREATE INDEX IF NOT EXISTS idx_epics_custom_folder_path ON epics(custom_folder_path);`)
	}
	return tableRebuildSpec{
		table:       "epics",
		oldTable:    "epics_old",
		dynamicCopy: true,
		createSQL: `
CREATE TABLE epics (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    key TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    description TEXT,
    status TEXT NOT NULL,
    priority TEXT NOT NULL CHECK (priority IN ('high', 'medium', 'low')),
    business_value TEXT CHECK (business_value IN ('high', 'medium', 'low')),
    file_path TEXT,` + customCol + `
    slug TEXT,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);`,
		indexes:        indexes,
		dropTriggerSQL: `DROP TRIGGER IF EXISTS epics_updated_at;`,
		createTriggerSQL: `
CREATE TRIGGER IF NOT EXISTS epics_updated_at
AFTER UPDATE ON epics
FOR EACH ROW
BEGIN
    UPDATE epics SET updated_at = CURRENT_TIMESTAMP WHERE id = NEW.id;
END;`,
	}
}

func statusConstraintFeaturesRebuildSpec(includeCustomFolderPath bool) tableRebuildSpec {
	customCol := ""
	indexes := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_features_key ON features(key);`,
		`CREATE INDEX IF NOT EXISTS idx_features_epic_id ON features(epic_id);`,
		`CREATE INDEX IF NOT EXISTS idx_features_status ON features(status);`,
		`CREATE INDEX IF NOT EXISTS idx_features_file_path ON features(file_path);`,
		`CREATE INDEX IF NOT EXISTS idx_features_slug ON features(slug);`,
	}
	if includeCustomFolderPath {
		customCol = "\n    custom_folder_path TEXT,"
		indexes = append(indexes, `CREATE INDEX IF NOT EXISTS idx_features_custom_folder_path ON features(custom_folder_path);`)
	}
	return tableRebuildSpec{
		table:       "features",
		oldTable:    "features_old",
		dynamicCopy: true,
		createSQL: `
CREATE TABLE features (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    epic_id INTEGER NOT NULL,
    key TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    description TEXT,
    status TEXT NOT NULL,
    progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
    execution_order INTEGER NULL,
    file_path TEXT,` + customCol + `
    slug TEXT,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
);`,
		indexes:        indexes,
		dropTriggerSQL: `DROP TRIGGER IF EXISTS features_updated_at;`,
		createTriggerSQL: `
CREATE TRIGGER IF NOT EXISTS features_updated_at
AFTER UPDATE ON features
FOR EACH ROW
BEGIN
    UPDATE features SET updated_at = CURRENT_TIMESTAMP WHERE id = NEW.id;
END;`,
	}
}
