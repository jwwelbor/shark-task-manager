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

var builtInChangeCardsViews = []string{
	"epic_display_data", "feature_display_data", "task_display_data", "viewer_task_relationships",
}

var legacyV36TablesToDrop = []string{
	"task_notes_backup", "task_notes", "task_relationships", "feature_relationships", "epic_relationships",
}

var changeCardsNewTableSQL = strings.Replace(
	baselineChangeCardsTableSQL, "CREATE TABLE IF NOT EXISTS change_cards", "CREATE TABLE change_cards_new", 1,
)

type discoveredView struct {
	name string
	sql  string
}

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
		{"drop legacy tables", func() error { return dropLegacyV36Tables(tx) }},
		{"ensure baseline tables", func() error {
			return execStatements(tx, baselineTablesExcept("table entity_search_fts", "table change_cards", "table task_history"))
		}},
		{"ensure task_history", func() error { return ensureTaskHistoryV37(tx) }},
		{"ensure core indexed columns", func() error { return ensureCoreIndexedColumnsTx(tx) }},
		{"upgrade views and change_cards", func() error { return ensureChangeCardsAndViewsV37(tx) }},
		{"ensure baseline indexes", func() error { return execStatements(tx, baselineIndexStatements()) }},
		{"ensure baseline triggers", func() error { return ensureAllV37Triggers(tx) }},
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
	stmts := make([]namedSQL, 0, len(legacyV36TablesToDrop))
	for _, tbl := range legacyV36TablesToDrop {
		stmts = append(stmts, namedSQL{"drop table " + tbl, "DROP TABLE IF EXISTS " + quoteSQLiteIdent(tbl)})
	}
	return execStatements(exec, stmts)
}

func ensureTaskHistoryV37(exec sqlExecutor) error {
	if _, err := exec.Exec(taskHistoryTableSQL); err != nil {
		return err
	}
	hasRej, err := columnExists(exec, "task_history", "rejection_reason")
	if err != nil {
		return err
	}
	if !hasRej {
		if _, err := exec.Exec(`ALTER TABLE task_history ADD COLUMN rejection_reason TEXT`); err != nil {
			return err
		}
	}
	return execStatements(exec, taskHistoryIndexStatements())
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

func discoverCustomChangeCardsViews(exec sqlExecutor) ([]discoveredView, error) {
	rows, err := exec.Query(`SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'view' AND lower(COALESCE(sql, '')) LIKE '%change_cards%' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("discover views referencing change_cards: %w", err)
	}
	defer func() { _ = rows.Close() }()

	builtIn := make(map[string]bool, len(builtInChangeCardsViews))
	for _, name := range builtInChangeCardsViews {
		builtIn[name] = true
	}
	var custom []discoveredView
	for rows.Next() {
		var v discoveredView
		if err := rows.Scan(&v.name, &v.sql); err != nil {
			return nil, fmt.Errorf("scan dependent view: %w", err)
		}
		if !builtIn[v.name] {
			custom = append(custom, v)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dependent views: %w", err)
	}
	return custom, nil
}

func rebuildChangeCardsTable(tx *sql.Tx) error {
	customViews, err := discoverCustomChangeCardsViews(tx)
	if err != nil {
		return err
	}
	if err := dropViewsForChangeCardsRebuild(tx, customViews); err != nil {
		return err
	}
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
	return recreateCustomViews(tx, customViews)
}

func dropViewsForChangeCardsRebuild(exec sqlExecutor, customViews []discoveredView) error {
	stmts := make([]namedSQL, 0, len(customViews)+len(builtInChangeCardsViews))
	for _, v := range customViews {
		stmts = append(stmts, namedSQL{"drop view " + v.name, "DROP VIEW IF EXISTS " + quoteSQLiteIdent(v.name)})
	}
	for i := len(builtInChangeCardsViews) - 1; i >= 0; i-- {
		name := builtInChangeCardsViews[i]
		stmts = append(stmts, namedSQL{"drop view " + name, "DROP VIEW IF EXISTS " + quoteSQLiteIdent(name)})
	}
	return execStatements(exec, stmts)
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

func recreateCustomViews(exec sqlExecutor, views []discoveredView) error {
	stmts := make([]namedSQL, 0, len(views))
	for _, v := range views {
		stmts = append(stmts, namedSQL{"recreate view " + v.name, v.sql})
	}
	return execStatements(exec, stmts)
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
