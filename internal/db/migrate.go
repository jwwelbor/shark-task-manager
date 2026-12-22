package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// tableRebuildSpec describes a SQLite table recreation migration.
// All identifiers must be compile-time literals.
type tableRebuildSpec struct {
	table            string
	oldTable         string
	createSQL        string
	copySQL          string
	indexes          []string
	dropTriggerSQL   string
	createTriggerSQL string
}

// MigrateAddExecutionOrder adds execution_order column to features and tasks tables.
func MigrateAddExecutionOrder(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after commit; ensures cleanup on error.
	}()

	if _, err := tx.Exec(`ALTER TABLE features ADD COLUMN execution_order INTEGER NULL;`); err != nil {
		return fmt.Errorf("failed to add execution_order to features: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN execution_order INTEGER NULL;`); err != nil {
		return fmt.Errorf("failed to add execution_order to tasks: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// MigrateRemoveAgentTypeConstraint removes the CHECK constraint on agent_type.
// This allows any string value for agent_type instead of limiting to predefined types.
func MigrateRemoveAgentTypeConstraint(db *sql.DB) error {
	return withDisabledFKTx(db, false, func(tx *sql.Tx) error {
		return rebuildTableInTx(tx, agentTypeTasksRebuildSpec())
	})
}

const (
	agentTypeTasksCreateSQL = `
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

    FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
);`
	agentTypeTasksCopySQL = `
INSERT INTO tasks (
    id, feature_id, key, title, description, status, agent_type, priority,
    depends_on, assigned_agent, file_path, blocked_reason, execution_order, created_at,
    started_at, completed_at, blocked_at, updated_at
)
SELECT
    id, feature_id, key, title, description, status, agent_type, priority,
    depends_on, assigned_agent, file_path, blocked_reason, execution_order, created_at,
    started_at, completed_at, blocked_at, updated_at
FROM tasks_old;`
	tasksUpdatedAtTriggerSQL = `
CREATE TRIGGER IF NOT EXISTS tasks_updated_at
AFTER UPDATE ON tasks
FOR EACH ROW
BEGIN
    UPDATE tasks SET updated_at = CURRENT_TIMESTAMP WHERE id = NEW.id;
END;`
)

func agentTypeTasksRebuildSpec() tableRebuildSpec {
	return tableRebuildSpec{
		table:     "tasks",
		oldTable:  "tasks_old",
		createSQL: agentTypeTasksCreateSQL,
		copySQL:   agentTypeTasksCopySQL,
		indexes: []string{
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_key ON tasks(key);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_feature_id ON tasks(feature_id);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_agent_type ON tasks(agent_type);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_status_priority ON tasks(status, priority);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_priority ON tasks(priority);`,
			`CREATE INDEX IF NOT EXISTS idx_tasks_file_path ON tasks(file_path);`,
		},
		dropTriggerSQL:   `DROP TRIGGER IF EXISTS tasks_updated_at;`,
		createTriggerSQL: tasksUpdatedAtTriggerSQL,
	}
}

func withDisabledFKTx(db *sql.DB, strictRestore bool, fn func(tx *sql.Tx) error) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire connection for FK-disabled migration: %w", err)
	}
	defer func() {
		_ = conn.Close() // best-effort return of pinned connection to pool
	}()

	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF;"); err != nil {
		return fmt.Errorf("failed to disable foreign keys: %w", err)
	}
	fkRestored := false
	defer func() {
		if !fkRestored {
			restoreForeignKeysOrEvict(ctx, conn)
		}
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after commit; ensures cleanup on error.
	}()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	if strictRestore {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
			// Evict connection so the pool never reuses FK=OFF after restore failure.
			restoreForeignKeysOrEvict(ctx, conn)
			return fmt.Errorf("failed to re-enable foreign keys: %w", err)
		}
		fkRestored = true
	}
	return nil
}

func rebuildTableInTx(tx *sql.Tx, spec tableRebuildSpec) error {
	return withStashedViewsTx(tx, func() error {
		if err := rebuildTableWithoutDrop(tx, spec); err != nil {
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf(`DROP TABLE %s;`, spec.oldTable)); err != nil {
			return fmt.Errorf("failed to drop old %s table: %w", spec.table, err)
		}
		return nil
	})
}

func rebuildTableWithoutDrop(tx *sql.Tx, spec tableRebuildSpec) error {
	prevSeq, hadSeq, err := readSqliteSequenceTx(tx, spec.table)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf(`ALTER TABLE %s RENAME TO %s;`, spec.table, spec.oldTable)); err != nil {
		return fmt.Errorf("failed to rename %s table: %w", spec.table, err)
	}
	if _, err := tx.Exec(spec.createSQL); err != nil {
		return fmt.Errorf("failed to create new %s table: %w", spec.table, err)
	}
	if _, err := tx.Exec(spec.copySQL); err != nil {
		return fmt.Errorf("failed to copy %s data: %w", spec.table, err)
	}
	if hadSeq {
		if err := restoreSqliteSequenceTx(tx, spec.table, prevSeq); err != nil {
			return err
		}
	}
	for _, idx := range spec.indexes {
		if _, err := tx.Exec(idx); err != nil {
			return fmt.Errorf("failed to create index: %w", err)
		}
	}
	return recreateTrigger(tx, spec.dropTriggerSQL, spec.createTriggerSQL)
}

func recreateTrigger(tx *sql.Tx, dropSQL, createSQL string) error {
	if dropSQL != "" {
		_, _ = tx.Exec(dropSQL) // Trigger may not exist on older schemas.
	}
	if createSQL == "" {
		return nil
	}
	if _, err := tx.Exec(createSQL); err != nil {
		return fmt.Errorf("failed to create trigger: %w", err)
	}
	return nil
}

func tableHasSQLSubstring(db *sql.DB, table, needle string) (bool, error) {
	createSQL, err := readTableCreateSQL(db, table)
	if err != nil {
		return false, err
	}
	return strings.Contains(createSQL, needle), nil
}

func rebuildTableWithGuard(
	db *sql.DB,
	needle string,
	requireTable bool,
	strictRestore bool,
	spec tableRebuildSpec,
) error {
	createSQL, err := readTableCreateSQL(db, spec.table)
	if err != nil {
		return fmt.Errorf("failed to get %s schema: %w", spec.table, err)
	}
	if createSQL == "" {
		if requireTable {
			return fmt.Errorf("failed to get %s schema: %w", spec.table, sql.ErrNoRows)
		}
		return nil
	}
	if !strings.Contains(createSQL, needle) {
		return nil
	}
	return withDisabledFKTx(db, strictRestore, func(tx *sql.Tx) error {
		return rebuildTableInTx(tx, spec)
	})
}
