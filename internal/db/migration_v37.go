package db

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

type fkExpect struct{ table, to string }

var expectedChangeCardSetNullFKs = map[string]fkExpect{
	"epic_id":         {"epics", "id"},
	"feature_id":      {"features", "id"},
	"related_task_id": {"tasks", "id"},
}

var changeCardsColumns = []string{
	"id", "key", "title", "description", "status", "priority",
	"requested_by", "assigned_to", "epic_id", "feature_id", "related_task_id",
	"justification", "impact_analysis", "rollback_plan", "slug", "file_path",
	"created_at", "updated_at", "context_data", "size",
}

var legacyV36TablesToDrop = []string{
	"task_notes_backup", "task_notes", "task_relationships", "feature_relationships", "epic_relationships",
}

var changeCardsNewTableSQL = strings.Replace(
	baselineChangeCardsTableSQL, "CREATE TABLE IF NOT EXISTS change_cards", "CREATE TABLE change_cards_new", 1,
)

// migrateV37 upgrades a pre-v37 database atomically inside the caller's
// active transaction: drops legacy tables, ensures non-FTS baseline tables,
// task_history (plus rejection_reason and its 3 v36 indexes), rebuilds
// change_cards with ON DELETE SET NULL FKs when needed, ensures all baseline
// views/indexes/triggers, rebuilds entity_search_fts if absent or stale,
// backfills unmatched task_history rows, checks PRAGMA foreign_key_check, and
// publishes schema_version = 37 before commit.
func migrateV37(tx *sql.Tx) error {
	if tx == nil {
		return fmt.Errorf("migration v37: transaction is required")
	}
	steps := []struct {
		label string
		fn    func() error
	}{
		{"ensure baseline tables", func() error {
			return execStatements(tx, baselineTablesExcept("table entity_search_fts", "table change_cards", "table task_history"))
		}},
		{"drop legacy tables", func() error { return dropLegacyV36Tables(tx) }},
		{"ensure core indexed columns", func() error { return ensureCoreIndexedColumnsTx(tx) }},
		{"ensure parent and session fks", func() error { return ensureParentAndSessionFKsV37Tx(tx) }},
		{"ensure task_history", func() error { return ensureTaskHistoryV37(tx) }},
		{"upgrade views and change_cards", func() error { return ensureChangeCardsAndViewsV37(tx) }},
		{"ensure baseline indexes", func() error { return execStatements(tx, baselineIndexStatements()) }},
		{"ensure baseline triggers", func() error { return ensureAllV37Triggers(tx) }},
		{"canonicalize claim and session keys", func() error { return canonicalizePersistedClaimAndSessionKeysTx(tx) }},
		{"ensure search fts", func() error { return ensureSearchFTSRebuiltIfMissing(tx) }},
		{"backfill task_history", func() error {
			_, err := backfillTaskHistoryToEntityHistoryTx(tx)
			return err
		}},
		{"verify foreign_key_check", func() error { return verifyForeignKeyCheckCleanExec(tx) }},
		{"set schema version", func() error { return setSchemaVersionIfNeededExec(tx, CurrentSchemaVersion) }},
	}
	for _, s := range steps {
		if err := s.fn(); err != nil {
			return fmt.Errorf("migration v37 (%s): %w", s.label, err)
		}
	}
	return nil
}

func ensureCoreIndexedColumnsTx(tx *sql.Tx) error {
	return addColumnsIfMissing(tx, []columnMigrationSpec{
		{"epics", "slug", "slug TEXT"},
		{"epics", "file_path", "file_path TEXT"},
		{"features", "slug", "slug TEXT"},
		{"features", "file_path", "file_path TEXT"},
		{"features", "status_override", "status_override BOOLEAN DEFAULT 0"},
		{"tasks", "slug", "slug TEXT"},
		{"tasks", "file_path", "file_path TEXT"},
		{"tasks", "completed_by", "completed_by TEXT"},
		{"tasks", "verification_status", "verification_status TEXT CHECK(verification_status IN ('pending', 'verified', 'needs_rework')) DEFAULT 'pending'"},
	})
}

func ensureChangeCardsAndViewsV37(tx *sql.Tx) error {
	rebuilt, err := ensureChangeCardsV37(tx)
	if err != nil {
		return err
	}
	return ensureAllV37Views(tx, rebuilt)
}

func dropLegacyV36Tables(exec sqlExecutor) error {
	if err := reconcileLegacyTaskNotesTablesExec(exec); err != nil {
		return fmt.Errorf("reconcile legacy task_notes before drop: %w", err)
	}
	if err := reconcileLegacyRelationshipTablesExec(exec); err != nil {
		return fmt.Errorf("reconcile legacy relationship tables before drop: %w", err)
	}
	stmts := make([]namedSQL, 0, len(legacyV36TablesToDrop))
	for _, tbl := range legacyV36TablesToDrop {
		stmts = append(stmts, namedSQL{"drop table " + tbl, "DROP TABLE IF EXISTS " + quoteSQLiteIdent(tbl)})
	}
	return execStatements(exec, stmts)
}

var taskHistoryNewTableSQL = strings.Replace(
	taskHistoryTableSQL, "CREATE TABLE IF NOT EXISTS task_history", "CREATE TABLE task_history_new", 1,
)

func ensureTaskHistoryV37(tx *sql.Tx) error {
	if _, err := tx.Exec(taskHistoryTableSQL); err != nil {
		return err
	}
	if err := addColumnsIfMissing(tx, []columnMigrationSpec{
		{"task_history", "forced", "forced BOOLEAN DEFAULT FALSE"},
		{"task_history", "rejection_reason", "rejection_reason TEXT"},
	}); err != nil {
		return err
	}
	needsRebuild, err := taskHistoryNeedsFKRebuild(tx)
	if err != nil {
		return err
	}
	if needsRebuild {
		if err := rebuildTaskHistoryV37Tx(tx); err != nil {
			return err
		}
	}
	return execStatements(tx, taskHistoryIndexStatements())
}

func isValidTaskHistoryFK(from, tbl, onDelete string, to sql.NullString) bool {
	return strings.EqualFold(from, "task_id") &&
		strings.EqualFold(tbl, "tasks") &&
		(!to.Valid || strings.EqualFold(to.String, "id")) &&
		strings.EqualFold(onDelete, "CASCADE")
}

func taskHistoryNeedsFKRebuild(exec sqlExecutor) (bool, error) {
	createSQL, err := readTableCreateSQL(exec, "task_history")
	if err != nil {
		return false, fmt.Errorf("read task_history schema: %w", err)
	}
	if strings.Contains(strings.ToLower(createSQL), "tasks_old") {
		return true, nil
	}
	rows, err := exec.Query(`PRAGMA foreign_key_list('task_history')`)
	if err != nil {
		return false, fmt.Errorf("inspect task_history foreign keys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	validFK := false
	for rows.Next() {
		var id, seq int
		var tbl, from, onUpdate, onDelete, match string
		var to sql.NullString
		if err := rows.Scan(&id, &seq, &tbl, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return false, fmt.Errorf("scan task_history foreign key: %w", err)
		}
		if isValidTaskHistoryFK(from, tbl, onDelete, to) {
			validFK = true
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate task_history foreign keys: %w", err)
	}
	return !validFK, nil
}

func rebuildTaskHistoryV37Tx(tx *sql.Tx) error {
	return withStashedViewsTx(tx, func() error {
		return withPreservedSequenceTx(tx, "task_history", func() error {
			return execStatements(tx, []namedSQL{
				{"drop stale task_history_new", "DROP TABLE IF EXISTS task_history_new"},
				{"create task_history_new", taskHistoryNewTableSQL},
				{"copy task_history rows", `INSERT INTO task_history_new (id, task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp)
					SELECT id, task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp FROM task_history`},
				{"drop old task_history", "DROP TABLE task_history"},
				{"rename task_history_new", "ALTER TABLE task_history_new RENAME TO task_history"},
			})
		})
	})
}

func ensureChangeCardsV37(tx *sql.Tx) (bool, error) {
	exists, err := tableExists(tx, "change_cards")
	if err != nil {
		return false, fmt.Errorf("check change_cards table: %w", err)
	}
	if !exists {
		if _, err := tx.Exec(baselineChangeCardsTableSQL); err != nil {
			return false, fmt.Errorf("create change_cards table: %w", err)
		}
		return false, ensureChangeCardsIndexesAndTrigger(tx)
	}
	ok, err := changeCardsHasAllSetNullFKs(tx)
	if err != nil {
		return false, err
	}
	if ok {
		if err := ensureChangeCardsIndexesAndTrigger(tx); err != nil {
			return false, err
		}
		return false, execStatements(tx, builtInV37DisplayViewStatements()[:3])
	}
	return true, rebuildChangeCardsTable(tx)
}

func changeCardsHasAllSetNullFKs(exec sqlExecutor) (bool, error) {
	rows, err := exec.Query(`PRAGMA foreign_key_list('change_cards')`)
	if err != nil {
		return false, fmt.Errorf("inspect change_cards foreign keys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	matched := make(map[string]bool, len(expectedChangeCardSetNullFKs))
	for rows.Next() {
		var id, seq int
		var tbl, from, onUpdate, onDelete, match string
		var to sql.NullString
		if err := rows.Scan(&id, &seq, &tbl, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return false, fmt.Errorf("scan change_cards foreign key: %w", err)
		}
		want, tracked := expectedChangeCardSetNullFKs[from]
		if tracked && strings.EqualFold(tbl, want.table) && (!to.Valid || strings.EqualFold(to.String, want.to)) && strings.EqualFold(onDelete, "SET NULL") {
			matched[from] = true
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate change_cards foreign keys: %w", err)
	}
	return len(matched) == len(expectedChangeCardSetNullFKs), nil
}

func rebuildChangeCardsTable(tx *sql.Tx) error {
	return withStashedViewsTx(tx, func() error {
		if err := dropChangeCardsTriggers(tx); err != nil {
			return err
		}
		if err := copyAndSwapChangeCardsTable(tx); err != nil {
			return err
		}
		if err := ensureChangeCardsIndexesAndTrigger(tx); err != nil {
			return err
		}
		if err := execStatements(tx, builtInV37DisplayViewStatements()); err != nil {
			return fmt.Errorf("recreate built-in views: %w", err)
		}
		return nil
	})
}

func dropChangeCardsTriggers(exec sqlExecutor) error {
	stmts := []namedSQL{{"drop trigger change_cards_updated_at", "DROP TRIGGER IF EXISTS change_cards_updated_at"}}
	for _, ent := range polymorphicCascadeEntities {
		if ent.entityType != models.EntityTypeChange {
			continue
		}
		for _, trig := range cascadeTriggerStatementsForEntity(ent) {
			stmts = append(stmts, namedSQL{"drop trigger " + trig.name, "DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(trig.name)})
		}
	}
	return execStatements(exec, stmts)
}

func copyAndSwapChangeCardsTable(tx *sql.Tx) error {
	return withPreservedSequenceTx(tx, "change_cards", func() error {
		copySQL, err := buildChangeCardsCopySQL(tx)
		if err != nil {
			return err
		}
		return execStatements(tx, []namedSQL{
			{"drop stale change_cards_new", "DROP TABLE IF EXISTS change_cards_new"},
			{"create change_cards_new", changeCardsNewTableSQL},
			{"copy change_cards rows", copySQL},
			{"drop old change_cards", "DROP TABLE change_cards"},
			{"rename change_cards_new", "ALTER TABLE change_cards_new RENAME TO change_cards"},
		})
	})
}

func buildChangeCardsCopySQL(exec sqlExecutor) (string, error) {
	rows, err := exec.Query(`SELECT name FROM pragma_table_info('change_cards')`)
	if err != nil {
		return "", fmt.Errorf("read change_cards columns: %w", err)
	}
	defer func() { _ = rows.Close() }()

	present := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", fmt.Errorf("scan change_cards column: %w", err)
		}
		present[name] = true
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("iterate change_cards columns: %w", err)
	}
	cols := make([]string, 0, len(changeCardsColumns))
	for _, col := range changeCardsColumns {
		if present[col] {
			cols = append(cols, quoteSQLiteIdent(col))
		}
	}
	if len(cols) == 0 {
		return "", fmt.Errorf("no copyable columns found in change_cards")
	}
	colList := strings.Join(cols, ", ")
	return fmt.Sprintf("INSERT INTO change_cards_new (%s) SELECT %s FROM change_cards", colList, colList), nil
}

func ensureChangeCardsIndexesAndTrigger(exec sqlExecutor) error {
	stmts := append(baselineChangeCardsIndexStatements(), namedSQL{"trigger change_cards_updated_at", updatedAtTriggerSQL("change_cards")})
	return execStatements(exec, stmts)
}

func builtInV37DisplayViewStatements() []namedSQL {
	return []namedSQL{
		{"view epic_display_data", epicDisplayDataViewSQL},
		{"view feature_display_data", featureDisplayDataViewSQL},
		{"view task_display_data", taskDisplayDataViewSQL},
		{"view viewer_task_relationships", baselineViewerTaskRelationshipsViewSQL},
	}
}

func ensureAllV37Views(exec sqlExecutor, builtInAlreadyRebuilt bool) error {
	var stmts []namedSQL
	if !builtInAlreadyRebuilt {
		for _, v := range builtInV37DisplayViewStatements() {
			name := strings.TrimPrefix(v.name, "view ")
			stmts = append(stmts, namedSQL{"drop view " + name, "DROP VIEW IF EXISTS " + quoteSQLiteIdent(name)}, v)
		}
	}
	for _, v := range baselineCompatViewStatements() {
		name := strings.TrimPrefix(v.name, "view ")
		stmts = append(stmts, namedSQL{"drop view " + name, "DROP VIEW IF EXISTS " + quoteSQLiteIdent(name)}, v)
	}
	return execStatements(exec, stmts)
}

func ensureAllV37Triggers(exec sqlExecutor) error {
	if err := execStatements(exec, updatedAtTriggerStatements()); err != nil {
		return err
	}
	if err := installV37CascadeTriggers(exec); err != nil {
		return err
	}
	return execStatements(exec, baselineCompatTriggerStatements())
}

func installV37CascadeTriggers(exec sqlExecutor) error {
	trigs := baselineCascadeTriggerStatements()
	stmts := make([]namedSQL, 0, len(trigs)*2)
	for _, trig := range trigs {
		stmts = append(stmts, namedSQL{"drop trigger " + trig.name, "DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(trig.name)}, trig)
	}
	return execStatements(exec, stmts)
}

func quoteSQLiteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
