package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func migrateTaskNotesNoteTypeConstraint(db *sql.DB) error {
	exists, err := tableExists(db, "task_notes")
	if err != nil || !exists {
		return err
	}
	allowsRejection, err := taskNotesAllowsRejection(db)
	if err != nil || allowsRejection {
		return err
	}
	return rebuildTaskNotesWithRejection(db)
}

func taskNotesAllowsRejection(db *sql.DB) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, fmt.Errorf("failed to begin transaction for constraint check: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var testTaskID int64
	if err := tx.QueryRow(`SELECT id FROM tasks LIMIT 1`).Scan(&testTaskID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return false, fmt.Errorf("failed to check tasks table: %w", err)
	}
	var noteID int64
	err = tx.QueryRow(
		`INSERT INTO task_notes (task_id, note_type, content) VALUES (?, 'rejection', 'test') RETURNING id`,
		testTaskID,
	).Scan(&noteID)
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "check constraint") {
		return false, nil
	}
	return false, fmt.Errorf("failed to probe task_notes rejection constraint: %w", err)
}

func rebuildTaskNotesWithRejection(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction for migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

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
	if err := execStatements(tx, stmts); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit migration transaction: %w", err)
	}
	return nil
}

func migrateEntityNotes(db *sql.DB) error {
	exists, err := tableExists(db, "entity_notes")
	if err != nil || exists {
		return err
	}
	stmts := []namedSQL{
		{"table entity_notes", `CREATE TABLE entity_notes (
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
	if err := execStatements(db, stmts); err != nil {
		return err
	}
	return copyTaskNotesToEntityNotes(db)
}

func copyTaskNotesToEntityNotes(db *sql.DB) error {
	taskNotesExists, err := tableExists(db, "task_notes")
	if err != nil || !taskNotesExists {
		return err
	}
	_, err = db.Exec(`
		INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_by, created_at, metadata)
		SELECT id, 'task', task_id, note_type, content, created_by, created_at, metadata FROM task_notes
	`)
	if err != nil {
		return fmt.Errorf("failed to migrate task_notes data to entity_notes: %w", err)
	}
	if _, err = db.Exec(`ALTER TABLE task_notes RENAME TO task_notes_backup`); err != nil {
		backupExists, checkErr := tableExists(db, "task_notes_backup")
		if checkErr != nil {
			return fmt.Errorf("failed to rename task_notes (backup check failed: %w): %w", checkErr, err)
		}
		if backupExists {
			if _, dropErr := db.Exec(`DROP TABLE IF EXISTS task_notes`); dropErr != nil {
				return fmt.Errorf("failed to drop migrated task_notes with existing backup: %w", dropErr)
			}
			return nil
		}
		return fmt.Errorf("failed to rename task_notes to task_notes_backup: %w", err)
	}
	return nil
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

func migrateEpicFeatureContextData(db *sql.DB) error {
	return addColumnsIfMissing(db, []columnMigrationSpec{
		{"epics", "context_data", "context_data TEXT"},
		{"features", "context_data", "context_data TEXT"},
	})
}

func migrateRelationshipTables(db *sql.DB) error {
	if err := createLegacyEntityRelTable(db, "feature_relationships", "features", "feature_id"); err != nil {
		return err
	}
	return createLegacyEntityRelTable(db, "epic_relationships", "epics", "epic_id")
}

func createLegacyEntityRelTable(db *sql.DB, table, parentTable, colPrefix string) error {
	exists, err := tableExists(db, table)
	if err != nil || exists {
		return err
	}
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
	return execStatements(db, stmts)
}
