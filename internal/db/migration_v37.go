package db

import (
	"database/sql"
	"fmt"
	"strings"
)

type fkExpect struct{ table, to string }

var expectedChangeCardSetNullFKs = map[string]fkExpect{
	"epic_id":         {"epics", "id"},
	"feature_id":      {"features", "id"},
	"related_task_id": {"tasks", "id"},
}

var legacyV36TablesToDrop = []string{
	"task_notes_backup", "task_notes", "task_relationships", "feature_relationships", "epic_relationships",
}

// migrateV37 upgrades a pre-v37 database atomically inside the caller's
// active transaction: reconciles and drops retired legacy tables, converges
// every non-FTS baseline table/index/view/trigger to canonical Schema v37 DDL,
// canonicalizes persisted claim/session keys, rebuilds entity_search_fts if
// absent or stale, backfills unmatched task_history rows, verifies full
// baseline sqlite_master parity and PRAGMA foreign_key_check, and publishes
// schema_version = 37 before commit.
func migrateV37(tx *sql.Tx) error {
	if tx == nil {
		return fmt.Errorf("migration v37: transaction is required")
	}
	steps := []struct {
		label string
		fn    func() error
	}{
		{"verify no renamed baseline artifacts", func() error { return verifyNoRenamedBaselineArtifactsTx(tx) }},
		{"ensure reconcile target tables", func() error { return ensureReconcileTargetTablesTx(tx) }},
		{"drop legacy tables", func() error { return dropLegacyV36Tables(tx) }},
		{"converge baseline table shapes", func() error { return ensureBaselineTableShapesV37Tx(tx, true) }},
		{"ensure baseline indexes", func() error { return ensureAllV37Indexes(tx) }},
		{"ensure baseline views", func() error { return ensureAllV37Views(tx, false) }},
		{"ensure baseline triggers", func() error { return ensureAllV37Triggers(tx) }},
		{"canonicalize claim and session keys", func() error { return canonicalizePersistedClaimAndSessionKeysTx(tx) }},
		{"ensure search fts", func() error { return ensureSearchFTSRebuiltIfMissing(tx) }},
		{"backfill task_history", func() error {
			_, err := backfillTaskHistoryToEntityHistoryTx(tx)
			return err
		}},
		{"verify canonical v37 parity", func() error { return verifyAllBaselineMasterParityTx(tx) }},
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

func ensureReconcileTargetTablesTx(tx *sql.Tx) error {
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_notes" || stmt.name == "table entity_relationships" {
			if _, err := tx.Exec(stmt.sql); err != nil {
				return fmt.Errorf("ensure %s: %w", stmt.name, err)
			}
		}
	}
	return nil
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
	trigs := baselineTriggerStatements()
	stmts := make([]namedSQL, 0, len(trigs)*2)
	for _, trig := range trigs {
		stmts = append(stmts, namedSQL{"drop trigger " + trig.name, "DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(trig.name)}, trig)
	}
	return execStatements(exec, stmts)
}

func quoteSQLiteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
