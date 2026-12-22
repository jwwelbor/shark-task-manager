package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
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
// BEGIN. Foreign-key integrity check and schema_version = 37 publication run
// inside the same transaction before commit on every branch.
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

func restoreForeignKeysOrEvict(ctx context.Context, conn *sql.Conn) {
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		// Evict connection so the pool never reuses FK=OFF after a restore failure.
		_ = conn.Raw(func(_ any) error { return driver.ErrBadConn })
	}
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
			restoreForeignKeysOrEvict(ctx, conn)
		}
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if errors.Is(err, sql.ErrConnDone) {
		closed = true
		_ = conn.Close() // discard closed driver connection before pool fallback
		return withDisabledFKTx(db, true, migrateV37)
	}
	if err != nil {
		return fmt.Errorf("begin v37 migration transaction: %w", err)
	}
	if err := execMigrateV37AndCommit(tx); err != nil {
		return err
	}
	fkRestored = true
	restoreForeignKeysOrEvict(ctx, conn)
	return nil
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

func verifyForeignKeyCheckCleanExec(exec sqlExecutor) error {
	rows, err := exec.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("run foreign_key_check before v37 commit: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var tbl, parent string
		var rowID, fkid int64
		if scanErr := rows.Scan(&tbl, &rowID, &parent, &fkid); scanErr != nil {
			return fmt.Errorf("foreign_key_check reported violation before v37 commit: %w", scanErr)
		}
		return fmt.Errorf("foreign_key_check violation before v37 commit: table=%s rowid=%d parent=%s fkid=%d", tbl, rowID, parent, fkid)
	}
	return rows.Err()
}
