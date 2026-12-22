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

type taskNotesSQLParts struct {
	qSrc          string
	byExpr        string
	metaExpr      string
	createdAtExpr string
	tsKeyExpr     string
	destTsPred    string
	exactIDTsPred string
	idExpr        string
	idRNExpr      string
}

func newTaskNotesSQLParts(sourceTable string, cols map[string]bool) taskNotesSQLParts {
	p := taskNotesSQLParts{
		qSrc:          quoteSQLiteIdent(sourceTable),
		byExpr:        optionalColumnExpr(cols, "created_by", "NULL"),
		metaExpr:      optionalColumnExpr(cols, "metadata", "NULL"),
		createdAtExpr: "CURRENT_TIMESTAMP",
		tsKeyExpr:     "''",
		idExpr:        "NULL",
		idRNExpr:      "1",
	}
	if cols["created_at"] {
		p.createdAtExpr = `COALESCE(tn."created_at", CURRENT_TIMESTAMP)`
		p.tsKeyExpr = `COALESCE(CAST(tn."created_at" AS TEXT), '')`
		p.destTsPred = ` AND COALESCE(CAST(ep.created_at AS TEXT), '') = b.ts_key`
		p.exactIDTsPred = ` AND (s.raw_created_at IS NULL OR COALESCE(CAST(e.created_at AS TEXT), '') = COALESCE(CAST(s.raw_created_at AS TEXT), ''))`
	}
	if cols["id"] {
		p.idExpr = `tn."id"`
		p.idRNExpr = `ROW_NUMBER() OVER (PARTITION BY tn."id" ORDER BY tn.rowid)`
	}
	return p
}

func buildTaskNotesClassifiedCTE(p taskNotesSQLParts, cols map[string]bool) string {
	rawCreated := "NULL"
	if cols["created_at"] {
		rawCreated = `tn."created_at"`
	}
	return fmt.Sprintf(`WITH src AS (
		SELECT
			tn.rowid AS src_rowid,
			%s AS src_id,
			tn."task_id" AS task_id,
			tn."note_type" AS note_type,
			tn."content" AS content,
			%s AS created_by,
			%s AS created_at,
			%s AS raw_created_at,
			%s AS ts_key,
			%s AS metadata,
			%s AS id_rn
		FROM %s tn
	), classified AS (
		SELECT s.*,
			CASE WHEN s.src_id IS NOT NULL AND s.id_rn = 1 AND EXISTS (
				SELECT 1 FROM entity_notes e
				WHERE e.id = s.src_id AND e.entity_type = 'task' AND e.entity_id = s.task_id
				  AND e.note_type = s.note_type AND e.content = s.content
				  AND COALESCE(e.created_by, '') = COALESCE(s.created_by, '')
				  AND COALESCE(e.metadata, '') = COALESCE(s.metadata, '')%s
			) THEN 1 ELSE 0 END AS already_at_id,
			CASE WHEN s.src_id IS NOT NULL AND s.id_rn = 1 AND NOT EXISTS (
				SELECT 1 FROM entity_notes e WHERE e.id = s.src_id
			) THEN 1 ELSE 0 END AS can_preserve_id
		FROM src s
	)`, p.idExpr, p.byExpr, p.createdAtExpr, rawCreated, p.tsKeyExpr, p.metaExpr, p.idRNExpr, p.qSrc, p.exactIDTsPred)
}

func readTaskNoteFallbackRows(exec sqlExecutor, classifiedCTE string, p taskNotesSQLParts) ([]noteFallbackRow, error) {
	q := fmt.Sprintf(`%s, fb AS (
		SELECT c.*,
			ROW_NUMBER() OVER (
				PARTITION BY c.task_id, c.note_type, c.content, COALESCE(c.created_by, ''), COALESCE(c.metadata, ''), c.ts_key
				ORDER BY c.src_rowid
			) AS fb_rn
		FROM classified c
		WHERE c.already_at_id = 0 AND c.can_preserve_id = 0
	), fb_counts AS (
		SELECT b.*, (
			SELECT COUNT(*) FROM entity_notes ep
			WHERE ep.entity_type = 'task' AND ep.entity_id = b.task_id
			  AND ep.note_type = b.note_type AND ep.content = b.content
			  AND COALESCE(ep.created_by, '') = COALESCE(b.created_by, '')
			  AND COALESCE(ep.metadata, '') = COALESCE(b.metadata, '')%s
			  AND NOT EXISTS (SELECT 1 FROM classified c2 WHERE c2.already_at_id = 1 AND c2.src_id = ep.id)
		) AS fb_pre_count
		FROM fb b
	) SELECT task_id, note_type, content, created_by, created_at, metadata FROM fb_counts WHERE fb_rn > fb_pre_count`,
		classifiedCTE, p.destTsPred,
	)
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

func insertFallbackNotesExec(exec sqlExecutor, sourceTable string, fallbacks []noteFallbackRow) error {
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

func verifyTaskNotesMigratedExec(exec sqlExecutor, sourceTable string, p taskNotesSQLParts, cols map[string]bool) error {
	tsPred := ""
	if cols["created_at"] {
		tsPred = ` AND (g.ts_key = '' OR COALESCE(CAST(en.created_at AS TEXT), '') = g.ts_key)`
	}
	q := fmt.Sprintf(`SELECT COUNT(*) FROM (
		SELECT tn."task_id" AS task_id, tn."note_type" AS note_type, tn."content" AS content,
			COALESCE(%s, '') AS by_key, COALESCE(%s, '') AS meta_key, %s AS ts_key, COUNT(*) AS src_cnt
		FROM %s tn
		GROUP BY 1, 2, 3, 4, 5, 6
	) g WHERE (
		SELECT COUNT(*) FROM entity_notes en
		WHERE en.entity_type = 'task' AND en.entity_id = g.task_id
		  AND en.note_type = g.note_type AND en.content = g.content
		  AND COALESCE(en.created_by, '') = g.by_key
		  AND COALESCE(en.metadata, '') = g.meta_key%s
	) < g.src_cnt`, p.byExpr, p.metaExpr, p.tsKeyExpr, p.qSrc, tsPred)
	var missingGroups int
	if err := exec.QueryRow(q).Scan(&missingGroups); err != nil {
		return fmt.Errorf("verify migrated %s completeness: %w", sourceTable, err)
	}
	if missingGroups > 0 {
		return fmt.Errorf("legacy %s reconciliation incomplete: %d note group(s) missing in entity_notes", sourceTable, missingGroups)
	}
	return nil
}

func copyTaskNotesRowsExec(exec sqlExecutor, sourceTable string, cols map[string]bool) error {
	p := newTaskNotesSQLParts(sourceTable, cols)
	var nullCount int
	if err := exec.QueryRow(`SELECT COUNT(*) FROM ` + p.qSrc + ` WHERE "task_id" IS NULL OR "note_type" IS NULL OR "content" IS NULL`).Scan(&nullCount); err != nil {
		return fmt.Errorf("inspect %s null note fields: %w", sourceTable, err)
	}
	if nullCount > 0 {
		return fmt.Errorf("legacy %s contains %d row(s) with NULL required note columns", sourceTable, nullCount)
	}
	classifiedCTE := buildTaskNotesClassifiedCTE(p, cols)
	fallbacks, err := readTaskNoteFallbackRows(exec, classifiedCTE, p)
	if err != nil {
		return err
	}
	if cols["id"] {
		preserveIDSQL := fmt.Sprintf(
			`INSERT INTO entity_notes (id, entity_type, entity_id, note_type, content, created_by, created_at, metadata) SELECT src_id, 'task', task_id, note_type, content, created_by, created_at, metadata FROM (%s SELECT src_id, task_id, note_type, content, created_by, created_at, metadata, can_preserve_id FROM classified) WHERE can_preserve_id = 1`,
			classifiedCTE,
		)
		if _, err := exec.Exec(preserveIDSQL); err != nil {
			return fmt.Errorf("failed to migrate %s data to entity_notes: %w", sourceTable, err)
		}
	}
	if err := insertFallbackNotesExec(exec, sourceTable, fallbacks); err != nil {
		return err
	}
	return verifyTaskNotesMigratedExec(exec, sourceTable, p, cols)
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
	var rowCount int
	if err := exec.QueryRow(`SELECT COUNT(*) FROM ` + quoteSQLiteIdent(sourceTable)).Scan(&rowCount); err != nil {
		return fmt.Errorf("count legacy %s rows: %w", sourceTable, err)
	}
	if rowCount == 0 {
		return nil
	}
	cols, err := readTableColumnSet(exec, sourceTable)
	if err != nil {
		return err
	}
	if !cols["task_id"] || !cols["note_type"] || !cols["content"] {
		return fmt.Errorf("legacy %s missing required note columns", sourceTable)
	}
	_ = requireColumns
	return copyTaskNotesRowsExec(exec, sourceTable, cols)
}

// reconcileLegacyTaskNotesTablesExec reconciles only the live legacy task_notes
// table. task_notes_backup is a retired frozen backup from a completed v9
// migration and must not be reimported (reimporting resurrects notes later
// deleted from entity_notes via EntityNoteRepository.Delete).
func reconcileLegacyTaskNotesTablesExec(exec sqlExecutor) error {
	hasEntityNotes, err := tableExists(exec, "entity_notes")
	if err != nil || !hasEntityNotes {
		return err
	}
	return reconcileTaskNotesToEntityNotesExec(exec, "task_notes", false)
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
