package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func migrateTaskNotesNoteTypeConstraintTx(tx *sql.Tx) error {
	exists, err := tableExists(tx, "task_notes")
	if err != nil || !exists {
		return err
	}
	allowsRejection, err := taskNotesAllowsRejectionTx(tx)
	if err != nil || allowsRejection {
		return err
	}
	return rebuildTaskNotesWithRejectionTx(tx)
}

func taskNotesAllowsRejectionTx(tx *sql.Tx) (bool, error) {
	var testTaskID int64
	if err := tx.QueryRow(`SELECT id FROM tasks LIMIT 1`).Scan(&testTaskID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return false, fmt.Errorf("failed to check tasks table: %w", err)
	}
	if _, err := tx.Exec(`SAVEPOINT probe_task_notes_rejection`); err != nil {
		return false, fmt.Errorf("create task_notes rejection savepoint: %w", err)
	}
	_, insertErr := tx.Exec(
		`INSERT INTO task_notes (task_id, note_type, content) VALUES (?, 'rejection', 'test')`,
		testTaskID,
	)
	// Always roll back AND release the savepoint so the probe never persists
	// or leaves an open savepoint frame on the enclosing migration transaction.
	_, rbErr := tx.Exec(`ROLLBACK TO SAVEPOINT probe_task_notes_rejection`)
	_, relErr := tx.Exec(`RELEASE SAVEPOINT probe_task_notes_rejection`)
	if insertErr != nil && !strings.Contains(strings.ToLower(insertErr.Error()), "check constraint") {
		return false, fmt.Errorf("failed to probe task_notes rejection constraint: %w", insertErr)
	}
	if rbErr != nil {
		return false, fmt.Errorf("rollback task_notes rejection savepoint: %w", rbErr)
	}
	if relErr != nil {
		return false, fmt.Errorf("release task_notes rejection savepoint: %w", relErr)
	}
	return insertErr == nil, nil
}

func rebuildTaskNotesWithRejectionTx(tx *sql.Tx) error {
	stmts := []namedSQL{
		{"create task_notes_new", `CREATE TABLE task_notes_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			note_type TEXT CHECK (note_type IN (
				'comment', 'decision', 'blocker', 'solution', 'reference',
				'implementation', 'testing', 'future', 'question', 'rejection'
			)) NOT NULL,
			content TEXT NOT NULL, created_by TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			metadata TEXT,
			FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`},
		{"copy task_notes", `INSERT INTO task_notes_new (id, task_id, note_type, content, created_by, created_at, metadata)
			SELECT id, task_id, note_type, content, created_by, created_at, metadata FROM task_notes`},
		{"drop task_notes", `DROP TABLE task_notes`},
		{"rename task_notes_new", `ALTER TABLE task_notes_new RENAME TO task_notes`},
		{"index idx_task_notes_task_id", `CREATE INDEX IF NOT EXISTS idx_task_notes_task_id ON task_notes(task_id)`},
		{"index idx_task_notes_type", `CREATE INDEX IF NOT EXISTS idx_task_notes_type ON task_notes(note_type)`},
		{"index idx_task_notes_created_at", `CREATE INDEX IF NOT EXISTS idx_task_notes_created_at ON task_notes(created_at)`},
		{"index idx_task_notes_task_type", `CREATE INDEX IF NOT EXISTS idx_task_notes_task_type ON task_notes(task_id, note_type)`},
		{"index idx_task_notes_type_task", `CREATE INDEX IF NOT EXISTS idx_task_notes_type_task ON task_notes(note_type, task_id)`},
	}
	return withStashedViewsTx(tx, func() error {
		return withPreservedSequenceTx(tx, "task_notes", func() error {
			return execStatements(tx, stmts)
		})
	})
}

func migrateEntityNotesTx(tx *sql.Tx) error {
	stmts := []namedSQL{
		{"table entity_notes", `CREATE TABLE IF NOT EXISTS entity_notes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entity_type TEXT NOT NULL CHECK (entity_type IN ('epic', 'feature', 'task')),
			entity_id INTEGER NOT NULL,
			note_type TEXT CHECK (note_type IN (
				'comment', 'decision', 'blocker', 'solution', 'reference',
				'implementation', 'testing', 'future', 'question', 'rejection'
			)) NOT NULL,
			content TEXT NOT NULL, created_by TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			metadata TEXT
		)`},
		{"index idx_entity_notes_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type ON entity_notes(note_type)`},
		{"index idx_entity_notes_created_at", `CREATE INDEX IF NOT EXISTS idx_entity_notes_created_at ON entity_notes(created_at)`},
		{"index idx_entity_notes_entity_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_entity_type ON entity_notes(entity_type, entity_id, note_type)`},
		{"index idx_entity_notes_type_entity", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type_entity ON entity_notes(note_type, entity_type, entity_id)`},
	}
	stmts = append(stmts, entityNotesCascadeTriggerStmts("task", "feature", "epic")...)
	if err := execStatements(tx, stmts); err != nil {
		return err
	}
	return reconcileTaskNotesToEntityNotesTx(tx, "task_notes", true)
}

func entityNotesCascadeTriggerStmts(entityTypes ...string) []namedSQL {
	tableMap := map[string]string{
		"task":      "tasks",
		"feature":   "features",
		"epic":      "epics",
		"bug":       "bugs",
		"change":    "change_cards",
		"idea":      "ideas",
		"tech_debt": "tech_debts",
	}
	stmts := make([]namedSQL, 0, len(entityTypes))
	for _, et := range entityTypes {
		stmts = append(stmts, singleCascadeTrigger(
			"entity_notes_cascade_delete_"+et,
			tableMap[et],
			fmt.Sprintf("DELETE FROM entity_notes WHERE entity_type = '%s' AND entity_id = OLD.id;", et),
		))
	}
	return stmts
}

func migrateEpicFeatureContextData(exec sqlExecutor) error {
	return addColumnsIfMissing(exec, []columnMigrationSpec{
		{"epics", "context_data", "context_data TEXT"},
		{"features", "context_data", "context_data TEXT"},
	})
}

func migrateRelationshipTables(exec sqlExecutor) error {
	if err := createLegacyEntityRelTable(exec, "feature_relationships", "features", "feature_id"); err != nil {
		return err
	}
	return createLegacyEntityRelTable(exec, "epic_relationships", "epics", "epic_id")
}

func createLegacyEntityRelTable(exec sqlExecutor, table, parentTable, colPrefix string) error {
	fromCol := "from_" + colPrefix
	toCol := "to_" + colPrefix
	stmts := []namedSQL{
		{"table " + table, fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			%s INTEGER NOT NULL, %s INTEGER NOT NULL,
			relationship_type TEXT CHECK (relationship_type IN (
				'depends_on', 'blocks', 'related_to', 'follows',
				'spawned_from', 'duplicates', 'references'
			)) NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (%s) REFERENCES %s(id) ON DELETE CASCADE,
			FOREIGN KEY (%s) REFERENCES %s(id) ON DELETE CASCADE,
			UNIQUE(%s, %s, relationship_type)
		)`, table, fromCol, toCol, fromCol, parentTable, toCol, parentTable, fromCol, toCol)},
		{"index from", fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_from ON %s(%s)`, table, table, fromCol)},
		{"index to", fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_to ON %s(%s)`, table, table, toCol)},
		{"index type", fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_type ON %s(relationship_type)`, table, table)},
	}
	return execStatements(exec, stmts)
}
