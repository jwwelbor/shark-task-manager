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
	if err := withStashedViewsTx(tx, func() error {
		return withPreservedSequenceTx(tx, "task_notes", func() error {
			return execStatements(tx, stmts)
		})
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit migration transaction: %w", err)
	}
	return nil
}

func migrateEntityNotes(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin entity_notes migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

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
	if err := reconcileTaskNotesToEntityNotesTx(tx, "task_notes", true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit entity_notes migration: %w", err)
	}
	return nil
}

func readTableColumnSet(exec sqlExecutor, table string) (map[string]bool, error) {
	rows, err := exec.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, fmt.Errorf("inspect %s columns: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	cols := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan %s column: %w", table, err)
		}
		cols[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s columns: %w", table, err)
	}
	return cols, nil
}

func optionalColumnExpr(cols map[string]bool, name, fallback string) string {
	if cols[name] {
		return "tn." + quoteSQLiteIdent(name)
	}
	return fallback
}

type noteFallbackRow struct {
	taskID    int64
	noteType  string
	content   string
	createdBy sql.NullString
	createdAt string
	metadata  sql.NullString
}

func buildTaskNotesSrcCTE(qSrc string, cols map[string]bool) string {
	byExpr := optionalColumnExpr(cols, "created_by", "NULL")
	createdAtExpr := "CURRENT_TIMESTAMP"
	if cols["created_at"] {
		createdAtExpr = "COALESCE(tn." + quoteSQLiteIdent("created_at") + ", CURRENT_TIMESTAMP)"
	}
	metaExpr := optionalColumnExpr(cols, "metadata", "NULL")
	idExpr := "NULL"
	idRNExpr := "1"
	if cols["id"] {
		idExpr = "tn." + quoteSQLiteIdent("id")
		idRNExpr = "ROW_NUMBER() OVER (PARTITION BY tn." + quoteSQLiteIdent("id") + " ORDER BY tn.rowid)"
	}
	return fmt.Sprintf(`WITH src AS (
		SELECT
			%s AS src_id,
			tn."task_id" AS task_id,
			tn."note_type" AS note_type,
			tn."content" AS content,
			%s AS created_by,
			%s AS created_at,
			%s AS metadata,
			ROW_NUMBER() OVER (
				PARTITION BY tn."task_id", tn."note_type", tn."content", COALESCE(%s, ''), COALESCE(%s, '')
				ORDER BY tn.rowid
			) AS key_rn,
			%s AS id_rn
		FROM %s tn
		WHERE tn."task_id" IS NOT NULL AND tn."note_type" IS NOT NULL AND tn."content" IS NOT NULL
	), ranked AS (
		SELECT s.*, (
			SELECT COUNT(*) FROM entity_notes ep
			WHERE ep.entity_type = 'task'
			  AND ep.entity_id = s.task_id
			  AND ep.note_type = s.note_type
			  AND ep.content = s.content
			  AND COALESCE(ep.created_by, '') = COALESCE(s.created_by, '')
			  AND COALESCE(ep.metadata, '') = COALESCE(s.metadata, '')
		) AS pre_count,
		CASE WHEN s.src_id IS NOT NULL AND EXISTS (SELECT 1 FROM entity_notes e WHERE e.id = s.src_id) THEN 1 ELSE 0 END AS id_taken
		FROM src s
	)`, idExpr, byExpr, createdAtExpr, metaExpr, byExpr, metaExpr, idRNExpr, qSrc)
}

func readTaskNoteFallbackRows(exec sqlExecutor, srcCTE string) ([]noteFallbackRow, error) {
	q := srcCTE + ` SELECT task_id, note_type, content, created_by, created_at, metadata FROM ranked WHERE key_rn > pre_count AND (src_id IS NULL OR id_rn > 1 OR id_taken = 1)`
	rows, err := exec.Query(q)
	if err != nil {
		return nil, fmt.Errorf("read fallback task_notes rows: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []noteFallbackRow
	for rows.Next() {
		var r noteFallbackRow
		if err := rows.Scan(&r.taskID, &r.noteType, &r.content, &r.createdBy, &r.createdAt, &r.metadata); err != nil {
			return nil, fmt.Errorf("scan fallback task_notes row: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate fallback task_notes rows: %w", err)
	}
	return out, nil
}

func copyTaskNotesRowsExec(exec sqlExecutor, sourceTable string, cols map[string]bool) error {
	srcCTE := buildTaskNotesSrcCTE(quoteSQLiteIdent(sourceTable), cols)
	fallbacks, err := readTaskNoteFallbackRows(exec, srcCTE)
	if err != nil {
		return err
	}
	if cols["id"] {
		preserveIDSQL := fmt.Sprintf(
			`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_by, created_at, metadata) SELECT src_id, 'task', task_id, note_type, content, created_by, created_at, metadata FROM (%s SELECT src_id, task_id, note_type, content, created_by, created_at, metadata, key_rn, pre_count, id_rn, id_taken FROM ranked) WHERE key_rn > pre_count AND src_id IS NOT NULL AND id_rn = 1 AND id_taken = 0`,
			srcCTE,
		)
		if _, err := exec.Exec(preserveIDSQL); err != nil {
			return fmt.Errorf("failed to migrate %s data to entity_notes: %w", sourceTable, err)
		}
	}
	for _, r := range fallbacks {
		if _, err := exec.Exec(
			`INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_by, created_at, metadata) VALUES ('task', ?, ?, ?, ?, ?, ?)`,
			r.taskID, r.noteType, r.content, r.createdBy, r.createdAt, r.metadata,
		); err != nil {
			return fmt.Errorf("failed to reconcile remaining %s rows to entity_notes: %w", sourceTable, err)
		}
	}
	return nil
}

func retireLegacyTaskNotesTx(tx *sql.Tx) error {
	backupExists, err := tableExists(tx, "task_notes_backup")
	if err != nil {
		return fmt.Errorf("failed to check task_notes_backup existence: %w", err)
	}
	if backupExists {
		if _, err := tx.Exec(`DROP TABLE IF EXISTS "task_notes"`); err != nil {
			return fmt.Errorf("failed to drop migrated task_notes with existing backup: %w", err)
		}
		return nil
	}
	return withStashedViewsTx(tx, func() error {
		if _, err := tx.Exec(`ALTER TABLE "task_notes" RENAME TO "task_notes_backup"`); err != nil {
			return fmt.Errorf("failed to rename task_notes to task_notes_backup: %w", err)
		}
		return nil
	})
}

func reconcileTaskNotesToEntityNotesTx(tx *sql.Tx, sourceTable string, retireToBackup bool) error {
	if err := reconcileTaskNotesToEntityNotesExec(tx, sourceTable, retireToBackup); err != nil {
		return err
	}
	if retireToBackup {
		srcExists, err := tableExists(tx, sourceTable)
		if err != nil || !srcExists {
			return err
		}
		return retireLegacyTaskNotesTx(tx)
	}
	return nil
}

func reconcileTaskNotesToEntityNotesExec(exec sqlExecutor, sourceTable string, requireColumns bool) error {
	srcExists, err := tableExists(exec, sourceTable)
	if err != nil || !srcExists {
		return err
	}
	cols, err := readTableColumnSet(exec, sourceTable)
	if err != nil {
		return err
	}
	if !cols["task_id"] || !cols["note_type"] || !cols["content"] {
		if !requireColumns {
			return nil
		}
		return fmt.Errorf("legacy %s missing required note columns", sourceTable)
	}
	return copyTaskNotesRowsExec(exec, sourceTable, cols)
}

func reconcileLegacyTaskNotesTablesExec(exec sqlExecutor) error {
	hasEntityNotes, err := tableExists(exec, "entity_notes")
	if err != nil || !hasEntityNotes {
		return err
	}
	for _, tbl := range []string{"task_notes", "task_notes_backup"} {
		if err := reconcileTaskNotesToEntityNotesExec(exec, tbl, false); err != nil {
			return err
		}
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
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin %s table migration: %w", table, err)
	}
	defer func() { _ = tx.Rollback() }()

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
	if err := execStatements(tx, stmts); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s table migration: %w", table, err)
	}
	return nil
}
