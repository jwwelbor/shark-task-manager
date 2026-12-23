package db

import (
	"database/sql"
	"fmt"
	"strings"
)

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
	tsIsNullExpr  string
	tsTextExpr    string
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
		tsIsNullExpr:  "1",
		tsTextExpr:    "''",
		idExpr:        "NULL",
		idRNExpr:      "1",
	}
	if cols["created_at"] {
		p.createdAtExpr = `COALESCE(tn."created_at", CURRENT_TIMESTAMP)`
		p.tsIsNullExpr = `CASE WHEN tn."created_at" IS NULL THEN 1 ELSE 0 END`
		p.tsTextExpr = `COALESCE(CAST(tn."created_at" AS TEXT), '')`
		p.exactIDTsPred = ` AND (s.raw_created_at IS NULL OR (e.created_at IS NOT NULL AND CAST(e.created_at AS TEXT) = CAST(s.raw_created_at AS TEXT)))`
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
			COALESCE(%s, '') AS by_key,
			%s AS created_at,
			%s AS raw_created_at,
			%s AS ts_is_null,
			%s AS ts_text,
			%s AS metadata,
			COALESCE(%s, '') AS meta_key,
			%s AS id_rn
		FROM %s tn
	), classified AS (
		SELECT s.*,
			CASE WHEN s.src_id IS NOT NULL AND s.id_rn = 1 AND EXISTS (
				SELECT 1 FROM entity_notes e
				WHERE e.id = s.src_id AND e.entity_type = 'task' AND e.entity_id = s.task_id
				  AND e.note_type = s.note_type AND e.content = s.content
				  AND COALESCE(e.created_by, '') = s.by_key
				  AND COALESCE(e.metadata, '') = s.meta_key%s
			) THEN 1 ELSE 0 END AS already_at_id,
			CASE WHEN s.src_id IS NOT NULL AND s.id_rn = 1 AND NOT EXISTS (
				SELECT 1 FROM entity_notes e WHERE e.id = s.src_id
			) THEN 1 ELSE 0 END AS can_preserve_id
		FROM src s
	)`, p.idExpr, p.byExpr, p.byExpr, p.createdAtExpr, rawCreated, p.tsIsNullExpr, p.tsTextExpr, p.metaExpr, p.metaExpr, p.idRNExpr, p.qSrc, p.exactIDTsPred)
}

const taskNoteFallbackQuerySuffix = `, fb AS (
		SELECT c.*,
			ROW_NUMBER() OVER (
				PARTITION BY c.task_id, c.note_type, c.content, c.by_key, c.meta_key, c.ts_is_null, c.ts_text
				ORDER BY c.src_rowid
			) AS fb_rn
		FROM classified c
		WHERE c.already_at_id = 0 AND c.can_preserve_id = 0
	), nonnull_fb_totals AS (
		SELECT task_id, note_type, content, by_key, meta_key, ts_text, COUNT(*) AS needed_cnt
		FROM fb
		WHERE ts_is_null = 0
		GROUP BY task_id, note_type, content, by_key, meta_key, ts_text
	), unclaimed_dest AS (
		SELECT
			ep.entity_id AS task_id,
			ep.note_type,
			ep.content,
			COALESCE(ep.created_by, '') AS by_key,
			COALESCE(ep.metadata, '') AS meta_key,
			CASE WHEN ep.created_at IS NULL THEN 1 ELSE 0 END AS ep_ts_is_null,
			COALESCE(CAST(ep.created_at AS TEXT), '') AS ep_ts_text,
			ROW_NUMBER() OVER (
				PARTITION BY ep.entity_id, ep.note_type, ep.content,
					COALESCE(ep.created_by, ''), COALESCE(ep.metadata, ''),
					CASE WHEN ep.created_at IS NULL THEN 1 ELSE 0 END,
					COALESCE(CAST(ep.created_at AS TEXT), '')
				ORDER BY ep.id
			) AS dest_ts_rn
		FROM entity_notes ep
		WHERE ep.entity_type = 'task'
		  AND NOT EXISTS (SELECT 1 FROM classified c2 WHERE c2.already_at_id = 1 AND c2.src_id = ep.id)
	), fb_counts AS (
		SELECT b.*,
			CASE WHEN b.ts_is_null = 0 THEN (
				SELECT COUNT(*) FROM unclaimed_dest ud
				WHERE ud.task_id = b.task_id AND ud.note_type = b.note_type
				  AND ud.content = b.content AND ud.by_key = b.by_key
				  AND ud.meta_key = b.meta_key
				  AND ud.ep_ts_is_null = 0 AND ud.ep_ts_text = b.ts_text
			) ELSE (
				SELECT COUNT(*) FROM unclaimed_dest ud
				LEFT JOIN nonnull_fb_totals nt
				  ON nt.task_id = ud.task_id AND nt.note_type = ud.note_type
				 AND nt.content = ud.content AND nt.by_key = ud.by_key
				 AND nt.meta_key = ud.meta_key AND nt.ts_text = ud.ep_ts_text
				 AND ud.ep_ts_is_null = 0
				WHERE ud.task_id = b.task_id AND ud.note_type = b.note_type
				  AND ud.content = b.content AND ud.by_key = b.by_key
				  AND ud.meta_key = b.meta_key
				  AND (ud.ep_ts_is_null = 1 OR ud.dest_ts_rn > COALESCE(nt.needed_cnt, 0))
			) END AS fb_pre_count
		FROM fb b
	) SELECT task_id, note_type, content, created_by, created_at, metadata FROM fb_counts WHERE fb_rn > fb_pre_count`

func readTaskNoteFallbackRows(exec sqlExecutor, classifiedCTE string) ([]noteFallbackRow, error) {
	rows, err := exec.Query(classifiedCTE + taskNoteFallbackQuerySuffix)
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
	if cols["created_at"] {
		qNonNull := fmt.Sprintf(`SELECT COUNT(*) FROM (
			SELECT tn."task_id" AS task_id, tn."note_type" AS note_type, tn."content" AS content,
				COALESCE(%s, '') AS by_key, COALESCE(%s, '') AS meta_key,
				CAST(tn."created_at" AS TEXT) AS ts_text, COUNT(*) AS src_cnt
			FROM %s tn
			WHERE tn."created_at" IS NOT NULL
			GROUP BY 1, 2, 3, 4, 5, 6
		) g WHERE (
			SELECT COUNT(*) FROM entity_notes en
			WHERE en.entity_type = 'task' AND en.entity_id = g.task_id
			  AND en.note_type = g.note_type AND en.content = g.content
			  AND COALESCE(en.created_by, '') = g.by_key
			  AND COALESCE(en.metadata, '') = g.meta_key
			  AND en.created_at IS NOT NULL
			  AND CAST(en.created_at AS TEXT) = g.ts_text
		) < g.src_cnt`, p.byExpr, p.metaExpr, p.qSrc)
		var missingNonNull int
		if err := exec.QueryRow(qNonNull).Scan(&missingNonNull); err != nil {
			return fmt.Errorf("verify migrated %s timestamped completeness: %w", sourceTable, err)
		}
		if missingNonNull > 0 {
			return fmt.Errorf("legacy %s reconciliation incomplete: %d timestamped note group(s) missing in entity_notes", sourceTable, missingNonNull)
		}
	}
	qTotal := fmt.Sprintf(`SELECT COUNT(*) FROM (
		SELECT tn."task_id" AS task_id, tn."note_type" AS note_type, tn."content" AS content,
			COALESCE(%s, '') AS by_key, COALESCE(%s, '') AS meta_key, COUNT(*) AS src_cnt
		FROM %s tn
		GROUP BY 1, 2, 3, 4, 5
	) g WHERE (
		SELECT COUNT(*) FROM entity_notes en
		WHERE en.entity_type = 'task' AND en.entity_id = g.task_id
		  AND en.note_type = g.note_type AND en.content = g.content
		  AND COALESCE(en.created_by, '') = g.by_key
		  AND COALESCE(en.metadata, '') = g.meta_key
	) < g.src_cnt`, p.byExpr, p.metaExpr, p.qSrc)
	var missingGroups int
	if err := exec.QueryRow(qTotal).Scan(&missingGroups); err != nil {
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
	fallbacks, err := readTaskNoteFallbackRows(exec, classifiedCTE)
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
	if err := reconcileTaskNotesToEntityNotesExec(tx, sourceTable); err != nil {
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

func reconcileTaskNotesToEntityNotesExec(exec sqlExecutor, sourceTable string) error {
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
	return reconcileTaskNotesToEntityNotesExec(exec, "task_notes")
}
