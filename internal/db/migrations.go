package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type versionedMigration struct {
	version int
	name    string
	up      func(*sql.DB) error
}

// versionedMigrations lists every ordered migration through CurrentSchemaVersion (37).
// Strictly ascending; runVersionedMigrations executes only entries with version > current.
var versionedMigrations = []versionedMigration{
	{1, "core_columns_and_slugs", func(db *sql.DB) error {
		if err := migrateCorePreQuestionColumns(db); err != nil {
			return err
		}
		if err := migrateSlugColumns(db); err != nil {
			return fmt.Errorf("failed to migrate slug columns: %w", err)
		}
		return ensurePreQuestionIndexes(db)
	}},
	{2, "document_tables", migrateDocumentTables},
	{3, "drop_task_criteria", migrateDropTaskCriteria},
	{4, "work_sessions_and_context", migrateWorkSessionsAndContext},
	{5, "status_checks_and_fk_fixes", runStatusAndFKFixes},
	{6, "completion_metadata", migrateCompletionMetadata},
	{7, "status_override_ideas_custom_path", runStatusOverrideIdeasCustomPath},
	{8, "task_notes_docs_history_e07f22", runTaskNotesDocsHistoryE07F22},
	{9, "entity_notes_and_context_data", runEntityNotesAndContextData},
	{10, "relationship_tables_and_display_views", runRelationshipTablesAndViews},
	{11, "bugs_change_cards_and_notes", runBugsChangeCardsAndNotes},
	{12, "polymorphic_tables_and_views", runPolymorphicTablesAndViews},
	{13, "entity_relationships_and_viewer_view", runEntityRelationshipsAndViewerView},
	{14, "tech_debt_table", migrateTechDebtTable},
	{15, "tags_and_entity_tags", migrateAddTagsAndEntityTags},
	{16, "size_columns", migrateAddSizeColumns},
	{17, "drop_polymorphic_entity_type_checks", migrateDropPolymorphicEntityTypeChecks},
	{18, "sprint_tables", migrateSprintTables},
	{19, "sprint_completions", migrateSprintCompletionsTable},
	{20, "entity_notes_expand_note_types", migrateEntityNotesExpandNoteTypes},
	{21, "entity_claims", migrateEntityClaimsTable},
	{22, "sprint_assignments_sprint_order", migrateSprintAssignmentsAddSprintOrder},
	{23, "drop_sprint_active_index", migrateDropSprintActiveIndex},
	{24, "entity_search_fts", func(db *sql.DB) error {
		hasQuestions, err := tableExists(db, "questions")
		if err != nil {
			return err
		}
		if !hasQuestions {
			// Deferred to v30 once v29 creates questions (RebuildSQL reads questions).
			return nil
		}
		return migrateSearchFTS(db)
	}},
	{25, "task_history_rejection_reason_repair", migrateTaskHistoryRejectionReason},
	{26, "work_sessions_entity_generic", migrateWorkSessionsEntityGeneric},
	{27, "entity_notes_drop_note_type_check", migrateEntityNotesDropNoteTypeCheck},
	{28, "advance_guard_consumptions", migrateAdvanceGuardConsumptions},
	{29, "questions_table", func(db *sql.DB) error {
		if err := migrateQuestionsTable(db); err != nil {
			return fmt.Errorf("questions table migration: %w", err)
		}
		return nil
	}},
	{30, "search_fts_questions", migrateSearchFTS},
	{31, "question_drafts_to_open", migrateQuestionDraftsToOpen},
	{32, "question_blocks_relationship_type", migrateQuestionBlocksRelationshipType},
	{33, "display_views_b049", recreateThreeDisplayViews},
	{34, "task_display_view_b055", migrateTaskDisplayDataView},
	{35, "sprint_admission_evidence", migrateSprintAdmissionEvidenceTables},
	{36, "entity_claims_harness", migrateEntityClaimsAddHarness},
	{37, "schema_v37_cutover", runMigrationV37WithFKOff},
}

func runStatusAndFKFixes(db *sql.DB) error {
	if err := MigrateRemoveStatusCheckConstraints(db); err != nil {
		return fmt.Errorf("failed to remove status CHECK constraints: %w", err)
	}
	if err := migrateTaskHistoryForeignKey(db); err != nil {
		return fmt.Errorf("failed to fix task_history foreign key: %w", err)
	}
	if err := MigrateFixFeaturesOldForeignKeys(db); err != nil {
		return fmt.Errorf("failed to fix features_old foreign keys: %w", err)
	}
	if needsFix, err := needsTaskNotesFKFix(db); err != nil {
		return err
	} else if needsFix {
		if err := fixTaskNotesTasksOldFK(db); err != nil {
			return fmt.Errorf("failed to fix task_notes foreign key: %w", err)
		}
	}
	if needsFix, err := needsWorkSessionsFKFix(db); err != nil {
		return err
	} else if needsFix {
		return fixWorkSessionsTasksOldFK(db)
	}
	return nil
}

func runStatusOverrideIdeasCustomPath(db *sql.DB) error {
	if err := migrateStatusOverrideColumn(db); err != nil {
		return fmt.Errorf("failed to migrate status_override column: %w", err)
	}
	if err := migrateIdeasOrderColumn(db); err != nil {
		return fmt.Errorf("failed to migrate ideas order column: %w", err)
	}
	return migrateDropCustomFolderPath(db)
}

func runTaskNotesDocsHistoryE07F22(db *sql.DB) error {
	if err := migrateTaskNotesMetadata(db); err != nil {
		return err
	}
	if err := migrateTaskHistoryRejectionReason(db); err != nil {
		return err
	}
	if err := migrateTaskDocumentsLinkType(db); err != nil {
		return err
	}
	return migrateTaskNotesNoteTypeConstraint(db)
}

func runEntityNotesAndContextData(db *sql.DB) error {
	if err := migrateEntityNotes(db); err != nil {
		return err
	}
	return migrateEpicFeatureContextData(db)
}

func recreateThreeDisplayViews(db *sql.DB) error {
	if err := migrateEpicDisplayDataView(db); err != nil {
		return err
	}
	if err := migrateFeatureDisplayDataView(db); err != nil {
		return err
	}
	return migrateTaskDisplayDataView(db)
}

func runRelationshipTablesAndViews(db *sql.DB) error {
	if err := migrateRelationshipTables(db); err != nil {
		return err
	}
	return recreateThreeDisplayViews(db)
}

func runBugsChangeCardsAndNotes(db *sql.DB) error {
	steps := []func(*sql.DB) error{
		migrateBugAndChangeCardTables,
		migrateEntityNotesExpandEntityTypes,
		recreateThreeDisplayViews,
		migrateBugsLinkedEntityColumns,
		migrateChangeCardContextData,
		migrateBugAndChangeCardDocuments,
	}
	for _, fn := range steps {
		if err := fn(db); err != nil {
			return err
		}
	}
	return nil
}

func runPolymorphicTablesAndViews(db *sql.DB) error {
	if err := migrateToPolymorphicTables(db); err != nil {
		return err
	}
	return recreateThreeDisplayViews(db)
}

func runEntityRelationshipsAndViewerView(db *sql.DB) error {
	steps := []func(*sql.DB) error{
		migrateAddEntityRelationships,
		migrateDataToEntityRelationships,
		migrateDropLegacyRelationshipTables,
		migrateViewerTaskRelationshipsView,
	}
	for _, fn := range steps {
		if err := fn(db); err != nil {
			return err
		}
	}
	return nil
}

// runVersionedMigrations executes every registered migration with version > currentVersion.
func runVersionedMigrations(db *sql.DB, currentVersion int) error {
	return runVersionedMigrationsUpTo(db, currentVersion, CurrentSchemaVersion)
}

// runVersionedMigrationsUpTo executes registered migrations with
// currentVersion < version <= maxVersion in ascending order.
func runVersionedMigrationsUpTo(db *sql.DB, currentVersion, maxVersion int) error {
	for _, m := range versionedMigrations {
		if m.version <= currentVersion || m.version > maxVersion {
			continue
		}
		if err := m.up(db); err != nil {
			return fmt.Errorf("migration v%d (%s) failed: %w", m.version, m.name, err)
		}
	}
	return nil
}

// runMigrationV37WithFKOff runs migrateV37 inside a transaction. It checks
// PRAGMA foreign_keys on *sql.DB before pinning a *sql.Conn so stateless HTTP
// drivers (libsql-client-go Hrana v2) do not close a pinned stream prior to
// BEGIN. When foreign keys are enabled, it disables them outside the
// transaction on a pinned connection, restores them afterward, and verifies
// PRAGMA foreign_key_check after commit.
func runMigrationV37WithFKOff(db *sql.DB) error {
	ctx := context.Background()
	fkOn, err := readForeignKeysEnabledDB(ctx, db)
	if err != nil {
		return fmt.Errorf("read PRAGMA foreign_keys for v37 migration: %w", err)
	}
	if !fkOn {
		return execMigrateV37DBTx(ctx, db)
	}
	return runMigrationV37PinnedFKOff(ctx, db)
}

func runMigrationV37PinnedFKOff(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection for v37 migration: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = conn.Close() // best-effort return of pinned connection
		}
	}()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign_keys for v37 rebuild: %w", err)
	}
	fkRestored := false
	defer func() {
		if !closed && !fkRestored {
			_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`) // best-effort restore on error path
		}
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if errors.Is(err, sql.ErrConnDone) {
		closed = true
		_ = conn.Close() // discard closed driver connection before pool fallback
		return execMigrateV37PoolFallback(ctx, db)
	}
	if err != nil {
		return fmt.Errorf("begin v37 migration transaction: %w", err)
	}
	if err := execMigrateV37AndCommit(tx); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("restore foreign_keys after v37 rebuild: %w", err)
	}
	fkRestored = true
	return verifyForeignKeyCheckClean(ctx, conn)
}

func execMigrateV37PoolFallback(ctx context.Context, db *sql.DB) error {
	if err := withDisabledFKTx(db, true, migrateV37); err != nil {
		return err
	}
	return verifyForeignKeyCheckClean(ctx, db)
}

func readForeignKeysEnabledDB(ctx context.Context, db *sql.DB) (bool, error) {
	var enabled int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&enabled); err != nil {
		return false, err
	}
	return enabled == 1, nil
}

func execMigrateV37DBTx(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v37 migration transaction: %w", err)
	}
	return execMigrateV37AndCommit(tx)
}

func execMigrateV37AndCommit(tx *sql.Tx) error {
	defer func() { _ = tx.Rollback() }()
	if err := migrateV37(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v37 migration transaction: %w", err)
	}
	return nil
}

type contextQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func verifyForeignKeyCheckClean(ctx context.Context, q contextQuerier) error {
	rows, err := q.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("run foreign_key_check after v37 rebuild: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var tbl, parent string
		var rowID, fkid int64
		if scanErr := rows.Scan(&tbl, &rowID, &parent, &fkid); scanErr != nil {
			return fmt.Errorf("foreign_key_check reported violation after v37 rebuild: %w", scanErr)
		}
		return fmt.Errorf("foreign_key_check violation after v37 rebuild: table=%s rowid=%d parent=%s fkid=%d", tbl, rowID, parent, fkid)
	}
	return rows.Err()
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

// ensureUpgradeBaseTables creates any missing baseline tables that predate the
// database's current version so partial test fixtures (e.g. only task_history
// or only entity_claims) upgrade cleanly without overwriting existing tables
// or creating tables owned by later migrations (questions at v29, FTS at v24).
func ensureUpgradeBaseTables(db *sql.DB, currentVersion int) error {
	for _, stmt := range baselineTableStatements() {
		if currentVersion < 29 && stmt.name == "table questions" {
			continue
		}
		if currentVersion < 24 && stmt.name == "table entity_search_fts" {
			continue
		}
		if currentVersion < 28 && stmt.name == "table advance_guard_consumptions" {
			continue
		}
		if _, err := db.Exec(stmt.sql); err != nil {
			return fmt.Errorf("ensure base %s: %w", stmt.name, err)
		}
	}
	return nil
}

// repairV37StructureIfNeeded restores missing tables, columns, indexes, views,
// triggers, and FTS on an already-v37 database flagged by schemaHealthQuery,
// and drops any stray legacy v36 tables.
func repairV37StructureIfNeeded(db *sql.DB) error {
	needsRepair, err := needsSchemaRepair(db)
	if err != nil {
		return fmt.Errorf("inspect v37 schema health: %w", err)
	}
	if !needsRepair {
		return nil
	}
	if err := execStatements(db, baselineTableStatements()); err != nil {
		return fmt.Errorf("repair v37 tables: %w", err)
	}
	if err := migrateTaskHistoryRejectionReason(db); err != nil {
		return fmt.Errorf("repair task_history.rejection_reason: %w", err)
	}
	if err := dropLegacyV36Tables(db); err != nil {
		return fmt.Errorf("drop legacy tables during v37 repair: %w", err)
	}
	if err := repairSearchFTSIfMissing(db); err != nil {
		return fmt.Errorf("repair entity_search_fts: %w", err)
	}
	if err := execStatements(db, baselineIndexStatements()); err != nil {
		return fmt.Errorf("repair v37 indexes: %w", err)
	}
	if err := execStatements(db, baselineViewStatements()); err != nil {
		return fmt.Errorf("repair v37 views: %w", err)
	}
	return execStatements(db, baselineTriggerStatements())
}

func repairSearchFTSIfMissing(db *sql.DB) error {
	exists, err := tableExists(db, "entity_search_fts")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return migrateSearchFTS(db)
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
