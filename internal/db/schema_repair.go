package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// baselineTableIntroducedVersion maps every baselineTableStatements() entry
// (except the derived entity_search_fts virtual table, which is owned solely
// by migrateSearchFTSExec / ensureSearchFTSRebuiltIfMissing) to the migration
// version that introduced it.
var baselineTableIntroducedVersion = map[string]int{
	"table epics":          0,
	"table features":       0,
	"table tasks":          0,
	"table ideas":          0,
	"table task_history":   0,
	"table schema_version": 0,
	"table documents":      0,
	"table work_sessions":  4,
	"table entity_notes":   9,
	"table bugs":           11,
	"table change_cards":   11,
	// Kept at 0 so pre-v2 databases lacking legacy *_documents tables pass v2's
	// document_tables check; cleanupPrecreatedTables never runs after
	// runVersionedMigrations starts, so committed v12 rows can never be dropped.
	"table entity_documents":           0,
	"table entity_history":             0,
	"table entity_relationships":       13,
	"table tech_debts":                 14,
	"table tags":                       15,
	"table entity_tags":                15,
	"table sprints":                    18,
	"table sprint_assignments":         18,
	"table sprint_capacity":            18,
	"table sprint_completions":         19,
	"table entity_claims":              21,
	"table advance_guard_consumptions": 28,
	"table questions":                  29,
	"table sprint_admission_overrides": 35,
	"table sprint_goal_reviews":        35,
}

func tableIntroducedVersion(stmtName string) (int, bool) {
	v, ok := baselineTableIntroducedVersion[stmtName]
	return v, ok
}

// isUninitializedDatabase reports whether no schema_version row exists AND no
// core tables are present, identifying a fresh empty database.
func isUninitializedDatabase(db *sql.DB) (bool, error) {
	for _, tbl := range []string{"tasks", "task_history", "entity_claims", "epics"} {
		exists, err := tableExists(db, tbl)
		if err != nil {
			return false, err
		}
		if exists {
			return false, nil
		}
	}
	return true, nil
}

// ensureUpgradeBaseTables creates only missing baseline tables introduced at or
// before currentVersion and returns the names of tables it newly created so
// callers can clean them up if a subsequent migration fails. It never
// pre-creates entity_search_fts (derived data owned by migrateSearchFTSExec) or
// tables whose legacy migrations gate index and trigger creation on existence.
func ensureUpgradeBaseTables(db *sql.DB, currentVersion int) ([]string, error) {
	var created []string
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_search_fts" {
			continue
		}
		introVer, ok := tableIntroducedVersion(stmt.name)
		if !ok {
			return created, fmt.Errorf("unmapped baseline table %q in tableIntroducedVersion", stmt.name)
		}
		if currentVersion < introVer {
			continue
		}
		tblName := strings.TrimPrefix(stmt.name, "table ")
		exists, err := tableExists(db, tblName)
		if err != nil {
			return created, fmt.Errorf("check base %s: %w", stmt.name, err)
		}
		if exists {
			continue
		}
		if _, err := db.Exec(stmt.sql); err != nil {
			return created, fmt.Errorf("ensure base %s: %w", stmt.name, err)
		}
		created = append(created, tblName)
	}
	return created, nil
}

func cleanupPrecreatedTables(db *sql.DB, created []string) {
	for i := len(created) - 1; i >= 0; i-- {
		tbl := quoteSQLiteIdent(created[i])
		var probe int
		err := db.QueryRow("SELECT 1 FROM " + tbl + " LIMIT 1").Scan(&probe)
		if !errors.Is(err, sql.ErrNoRows) {
			// Never drop a table populated after precreation or when probe fails transiently.
			continue
		}
		// Best-effort cleanup preserves the primary error returned to the caller.
		_, _ = db.Exec("DROP TABLE IF EXISTS " + tbl)
	}
}

// hasUnmigratedTaskHistoryOnFutureSchema checks only whether legacy
// task_history rows remain unmatched when an N-1 binary opens a newer schema
// (version > CurrentSchemaVersion). Missing tables or dropped/renamed columns
// mean the future schema retired or evolved the source tables, so return false.
func hasUnmigratedTaskHistoryOnFutureSchema(db *sql.DB) (bool, error) {
	var probe int
	err := db.QueryRow(`SELECT 1 FROM (` + UnmatchedTaskHistoryQuery + `) LIMIT 1`).Scan(&probe)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) || isMissingReconcileTableError(err) {
		return false, nil
	}
	if _, _, ok := extractMissingColumnRef(err); ok {
		return false, nil
	}
	return false, fmt.Errorf("failed to inspect future-schema task_history: %w", err)
}

// reconcileFutureVersionHistoryIfPresent backfills unmatched task_history rows
// on newer schemas without ever invoking v37 structural health/repair DDL.
func reconcileFutureVersionHistoryIfPresent(db *sql.DB) (bool, error) {
	has, err := hasUnmigratedTaskHistoryOnFutureSchema(db)
	if err != nil || !has {
		return false, err
	}
	var inserted int64
	if err := withMigrationTx(db, func(tx *sql.Tx) error {
		n, txErr := backfillTaskHistoryToEntityHistoryTx(tx)
		if txErr != nil {
			return fmt.Errorf("failed to reconcile task_history: %w", txErr)
		}
		inserted = n
		return nil
	}); err != nil {
		return false, err
	}
	return inserted > 0, nil
}

// repairAndReconcileV37 applies structural repair (when drifted or when a
// reconciliation source table is missing), task_history -> entity_history
// backfill, and post-repair parity validation inside a single transaction so
// partial DDL can never commit when backfill fails.
func repairAndReconcileV37(db *sql.DB, state schemaHealthState, missingTable bool) error {
	needStructure := missingTable || state.needsStructuralRepair()
	fn := func(tx *sql.Tx) error {
		if needStructure {
			if err := repairV37StructureTx(tx); err != nil {
				return fmt.Errorf("failed to repair schema: %w", err)
			}
		}
		if _, err := backfillTaskHistoryToEntityHistoryTx(tx); err != nil {
			return fmt.Errorf("failed to reconcile task_history: %w", err)
		}
		return nil
	}
	if needStructure {
		return runWithFKOffTx(db, false, fn)
	}
	return withMigrationTx(db, fn)
}

func hasAnyLegacyV36TableTx(tx *sql.Tx) (bool, error) {
	for _, tbl := range legacyV36TablesToDrop {
		exists, err := tableExists(tx, tbl)
		if err != nil {
			return false, err
		}
		if exists {
			return true, nil
		}
	}
	return false, nil
}

func ensureReconcileTargetTablesOnRepairTx(tx *sql.Tx, allowCreateAllMissing bool) error {
	if allowCreateAllMissing {
		return ensureReconcileTargetTablesTx(tx)
	}
	hasLegacy, err := hasAnyLegacyV36TableTx(tx)
	if err != nil || !hasLegacy {
		return err
	}
	return ensureReconcileTargetTablesTx(tx)
}

func repairV37StructureTx(tx *sql.Tx) error {
	return withStashedViewsTx(tx, func() error {
		existingBeforeRepair, err := countExistingNonFTSBaselineTablesTx(tx)
		if err != nil {
			return fmt.Errorf("count baseline tables before repair: %w", err)
		}
		allowCreateAllMissing := existingBeforeRepair <= 2
		steps := []struct {
			label string
			fn    func() error
		}{
			{"verify no renamed baseline artifacts", func() error { return verifyNoRenamedBaselineArtifactsTx(tx) }},
			{"ensure reconcile target tables", func() error { return ensureReconcileTargetTablesOnRepairTx(tx, allowCreateAllMissing) }},
			{"drop legacy tables during v37 repair", func() error { return dropLegacyV36Tables(tx) }},
			{"converge baseline table shapes", func() error { return ensureBaselineTableShapesV37Tx(tx, allowCreateAllMissing) }},
			{"repair v37 indexes", func() error { return ensureAllV37Indexes(tx) }},
			{"repair v37 views", func() error { return ensureAllV37Views(tx, false) }},
			{"repair v37 triggers", func() error { return ensureAllV37Triggers(tx) }},
			{"canonicalize claim and session keys", func() error { return canonicalizePersistedClaimAndSessionKeysTx(tx) }},
			{"repair entity_search_fts", func() error { return ensureSearchFTSRebuiltIfMissing(tx) }},
			{"verify canonical v37 parity", func() error { return verifyAllBaselineMasterParityTx(tx) }},
			{"verify foreign_key_check", func() error { return verifyForeignKeyCheckCleanExec(tx) }},
		}
		for _, s := range steps {
			if err := s.fn(); err != nil {
				return fmt.Errorf("%s: %w", s.label, err)
			}
		}
		return nil
	})
}

var legacyPreQuestionBaseTables = []namedSQL{
	{"table epics", `CREATE TABLE IF NOT EXISTS epics (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		description TEXT, status TEXT NOT NULL,
		priority TEXT NOT NULL CHECK (priority IN ('high', 'medium', 'low')),
		business_value TEXT CHECK (business_value IN ('high', 'medium', 'low')),
		file_path TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
	{"table features", `CREATE TABLE IF NOT EXISTS features (
		id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT, status TEXT NOT NULL,
		progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
		execution_order INTEGER NULL, file_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
	)`},
	{"table tasks", `CREATE TABLE IF NOT EXISTS tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT, status TEXT NOT NULL, agent_type TEXT,
		priority INTEGER NOT NULL DEFAULT 5 CHECK (priority >= 1 AND priority <= 10),
		depends_on TEXT, assigned_agent TEXT, file_path TEXT, blocked_reason TEXT,
		execution_order INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP, completed_at TIMESTAMP, blocked_at TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
	)`},
	{"table entity_history", `CREATE TABLE IF NOT EXISTS entity_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL, from_status TEXT, to_status TEXT NOT NULL,
		changed_by TEXT, notes TEXT, forced INTEGER NOT NULL DEFAULT 0,
		rejection_reason TEXT, changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
	{"table task_history", taskHistoryTableSQL},
	{"table documents", `CREATE TABLE IF NOT EXISTS documents (
		id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, file_path TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(title, file_path)
	)`},
	{"table entity_documents", `CREATE TABLE IF NOT EXISTS entity_documents (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL,
		document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
		link_type TEXT DEFAULT 'general',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(entity_type, entity_id, document_id)
	)`},
	{"table ideas", `CREATE TABLE IF NOT EXISTS ideas (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		description TEXT, created_date TIMESTAMP NOT NULL,
		priority INTEGER CHECK (priority >= 1 AND priority <= 10), display_order INTEGER,
		notes TEXT, related_docs TEXT, dependencies TEXT,
		status TEXT NOT NULL CHECK (status IN ('new', 'on_hold', 'converted', 'archived')) DEFAULT 'new',
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		converted_to_type TEXT CHECK (converted_to_type IN ('epic', 'feature', 'task')),
		converted_to_key TEXT, converted_at TIMESTAMP
	)`},
}

// createLegacyPreQuestionBaseSchema creates the minimal pre-Question base
// tables (used by initPreQuestionDatabase test fixtures alongside
// runVersionedMigrationsUpTo(db, 0, 28)).
func createLegacyPreQuestionBaseSchema(db *sql.DB) error {
	return execStatements(db, legacyPreQuestionBaseTables)
}
