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

// withMigrationTx executes fn inside a single SQLite/libSQL transaction and
// rolls back on any error.
func withMigrationTx(db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer func() {
		// Safe after Commit (returns sql.ErrTxDone).
		_ = tx.Rollback()
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration transaction: %w", err)
	}
	return nil
}

func txMigration(fn func(*sql.Tx) error) func(*sql.DB) error {
	return func(db *sql.DB) error {
		return withMigrationTx(db, fn)
	}
}

// versionedMigrations lists every ordered migration through CurrentSchemaVersion (38).
// Strictly ascending; runVersionedMigrations executes only entries with version > current.
// Every entry executes atomically inside a single transaction.
var versionedMigrations = []versionedMigration{
	{1, "core_columns_and_slugs", txMigration(func(tx *sql.Tx) error {
		if err := migrateCorePreQuestionColumns(tx); err != nil {
			return err
		}
		if err := migrateSlugColumns(tx); err != nil {
			return fmt.Errorf("failed to migrate slug columns: %w", err)
		}
		return ensurePreQuestionIndexes(tx)
	})},
	{2, "document_tables", txMigration(func(tx *sql.Tx) error { return migrateDocumentTables(tx) })},
	{3, "drop_task_criteria", txMigration(func(tx *sql.Tx) error { return migrateDropTaskCriteria(tx) })},
	{4, "work_sessions_and_context", txMigration(func(tx *sql.Tx) error { return migrateWorkSessionsAndContext(tx) })},
	{5, "status_checks_and_fk_fixes", runStatusAndFKFixes},
	{6, "completion_metadata", txMigration(func(tx *sql.Tx) error { return migrateCompletionMetadata(tx) })},
	{7, "status_override_ideas_custom_path", txMigration(runStatusOverrideIdeasCustomPathTx)},
	{8, "task_notes_docs_history_e07f22", txMigration(runTaskNotesDocsHistoryE07F22Tx)},
	{9, "entity_notes_and_context_data", txMigration(runEntityNotesAndContextDataTx)},
	{10, "relationship_tables_and_display_views", txMigration(runRelationshipTablesAndViewsTx)},
	{11, "bugs_change_cards_and_notes", txMigration(runBugsChangeCardsAndNotesTx)},
	{12, "polymorphic_tables_and_views", txMigration(runPolymorphicTablesAndViewsTx)},
	{13, "entity_relationships_and_viewer_view", txMigration(runEntityRelationshipsAndViewerViewTx)},
	{14, "tech_debt_table", txMigration(func(tx *sql.Tx) error { return migrateTechDebtTable(tx) })},
	{15, "tags_and_entity_tags", txMigration(func(tx *sql.Tx) error { return migrateAddTagsAndEntityTags(tx) })},
	{16, "size_columns", txMigration(func(tx *sql.Tx) error { return migrateAddSizeColumns(tx) })},
	{17, "drop_polymorphic_entity_type_checks", txMigration(migrateDropPolymorphicEntityTypeChecksTx)},
	{18, "sprint_tables", txMigration(func(tx *sql.Tx) error { return migrateSprintTables(tx) })},
	{19, "sprint_completions", txMigration(func(tx *sql.Tx) error { return migrateSprintCompletionsTable(tx) })},
	{20, "entity_notes_expand_note_types", txMigration(migrateEntityNotesExpandNoteTypesTx)},
	{21, "entity_claims", txMigration(func(tx *sql.Tx) error { return migrateEntityClaimsTable(tx) })},
	{22, "sprint_assignments_sprint_order", txMigration(func(tx *sql.Tx) error { return migrateSprintAssignmentsAddSprintOrderExec(tx) })},
	{23, "drop_sprint_active_index", txMigration(func(tx *sql.Tx) error { return migrateDropSprintActiveIndex(tx) })},
	{24, "entity_search_fts", txMigration(func(tx *sql.Tx) error {
		hasQuestions, err := tableExists(tx, "questions")
		if err != nil {
			return err
		}
		if !hasQuestions {
			// Deferred to v30 once v29 creates questions (RebuildSQL reads questions).
			return nil
		}
		return migrateSearchFTSExec(tx)
	})},
	{25, "task_history_rejection_reason_repair", txMigration(func(tx *sql.Tx) error { return migrateTaskHistoryRejectionReason(tx) })},
	{26, "work_sessions_entity_generic", txMigration(migrateWorkSessionsEntityGenericTx)},
	{27, "entity_notes_drop_note_type_check", txMigration(migrateEntityNotesDropNoteTypeCheckTx)},
	{28, "advance_guard_consumptions", txMigration(func(tx *sql.Tx) error { return migrateAdvanceGuardConsumptions(tx) })},
	{29, "questions_table", txMigration(func(tx *sql.Tx) error {
		if err := migrateQuestionsTable(tx); err != nil {
			return fmt.Errorf("questions table migration: %w", err)
		}
		return nil
	})},
	{30, "search_fts_questions", txMigration(func(tx *sql.Tx) error { return migrateSearchFTSExec(tx) })},
	{31, "question_drafts_to_open", txMigration(func(tx *sql.Tx) error { return migrateQuestionDraftsToOpen(tx) })},
	{32, "question_blocks_relationship_type", txMigration(migrateQuestionBlocksRelationshipTypeTx)},
	{33, "display_views_b049", txMigration(func(tx *sql.Tx) error { return recreateThreeDisplayViews(tx) })},
	{34, "task_display_view_b055", txMigration(func(tx *sql.Tx) error { return migrateTaskDisplayDataView(tx) })},
	{35, "sprint_admission_evidence", txMigration(func(tx *sql.Tx) error { return migrateSprintAdmissionEvidenceTables(tx) })},
	{36, "entity_claims_harness", txMigration(func(tx *sql.Tx) error { return migrateEntityClaimsAddHarness(tx) })},
	{37, "schema_v37_cutover", runMigrationV37WithFKOff},
	{38, "step_runs", txMigration(migrateV38StepRuns)},
}

func runStatusAndFKFixes(db *sql.DB) error {
	return runWithFKOffTx(db, true, runStatusAndFKFixesTx)
}

func runStatusAndFKFixesTx(tx *sql.Tx) error {
	// Establish completion metadata columns BEFORE status-CHECK tasks rebuild (R5-F1).
	if err := migrateCompletionMetadata(tx); err != nil {
		return fmt.Errorf("failed to migrate completion metadata: %w", err)
	}
	if err := migrateRemoveStatusCheckConstraintsTx(tx); err != nil {
		return fmt.Errorf("failed to remove status CHECK constraints: %w", err)
	}
	if err := migrateFixFeaturesOldForeignKeysTx(tx); err != nil {
		return fmt.Errorf("failed to fix features_old foreign keys: %w", err)
	}
	// Repair task_history FK AFTER migrateFixFeaturesOldForeignKeysTx so a second
	// tasks table rename cannot leave task_history.task_id -> tasks_old (R5-F2).
	if err := migrateTaskHistoryForeignKeyTx(tx); err != nil {
		return fmt.Errorf("failed to fix task_history foreign key: %w", err)
	}
	if needsFix, err := needsTaskNotesFKFixExec(tx); err != nil {
		return err
	} else if needsFix {
		if err := fixTaskNotesTasksOldFKTx(tx); err != nil {
			return fmt.Errorf("failed to fix task_notes foreign key: %w", err)
		}
	}
	if needsFix, err := needsWorkSessionsFKFixExec(tx); err != nil {
		return err
	} else if needsFix {
		return fixWorkSessionsTasksOldFKTx(tx)
	}
	return nil
}

func runStatusOverrideIdeasCustomPathTx(tx *sql.Tx) error {
	if err := migrateStatusOverrideColumn(tx); err != nil {
		return fmt.Errorf("failed to migrate status_override column: %w", err)
	}
	if err := migrateIdeasOrderColumnTx(tx); err != nil {
		return fmt.Errorf("failed to migrate ideas order column: %w", err)
	}
	return migrateDropCustomFolderPathTx(tx)
}

func runTaskNotesDocsHistoryE07F22Tx(tx *sql.Tx) error {
	if err := migrateTaskNotesMetadata(tx); err != nil {
		return err
	}
	if err := migrateTaskHistoryRejectionReason(tx); err != nil {
		return err
	}
	if err := migrateTaskDocumentsLinkType(tx); err != nil {
		return err
	}
	return migrateTaskNotesNoteTypeConstraintTx(tx)
}

func runEntityNotesAndContextDataTx(tx *sql.Tx) error {
	if err := migrateEntityNotesTx(tx); err != nil {
		return err
	}
	return migrateEpicFeatureContextData(tx)
}

func recreateThreeDisplayViews(exec sqlExecutor) error {
	if err := migrateEpicDisplayDataView(exec); err != nil {
		return err
	}
	if err := migrateFeatureDisplayDataView(exec); err != nil {
		return err
	}
	return migrateTaskDisplayDataView(exec)
}

func runRelationshipTablesAndViewsTx(tx *sql.Tx) error {
	if err := migrateRelationshipTables(tx); err != nil {
		return err
	}
	return recreateThreeDisplayViews(tx)
}

func runBugsChangeCardsAndNotesTx(tx *sql.Tx) error {
	steps := []func(*sql.Tx) error{
		func(tx *sql.Tx) error { return migrateBugAndChangeCardTables(tx) },
		migrateEntityNotesExpandEntityTypesTx,
		func(tx *sql.Tx) error { return recreateThreeDisplayViews(tx) },
		func(tx *sql.Tx) error { return migrateBugsLinkedEntityColumns(tx) },
		func(tx *sql.Tx) error { return migrateChangeCardContextData(tx) },
		func(tx *sql.Tx) error { return migrateBugAndChangeCardDocuments(tx) },
	}
	for _, fn := range steps {
		if err := fn(tx); err != nil {
			return err
		}
	}
	return nil
}

func runPolymorphicTablesAndViewsTx(tx *sql.Tx) error {
	if err := migrateToPolymorphicTablesExec(tx); err != nil {
		return err
	}
	return recreateThreeDisplayViews(tx)
}

func runEntityRelationshipsAndViewerViewTx(tx *sql.Tx) error {
	steps := []func(*sql.Tx) error{
		func(tx *sql.Tx) error { return migrateAddEntityRelationships(tx) },
		migrateDataToEntityRelationshipsTx,
		migrateDropLegacyRelationshipTablesTx,
		func(tx *sql.Tx) error { return migrateViewerTaskRelationshipsView(tx) },
	}
	for _, fn := range steps {
		if err := fn(tx); err != nil {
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

// runWithFKOffTx executes fn inside a single transaction with PRAGMA foreign_keys
// disabled when currently enabled. It checks PRAGMA foreign_keys on *sql.DB
// before pinning a *sql.Conn so stateless HTTP drivers (libsql-client-go Hrana
// v2) do not close a pinned stream prior to BEGIN.
func runWithFKOffTx(db *sql.DB, strictRestore bool, fn func(*sql.Tx) error) error {
	ctx := context.Background()
	fkOn, err := readForeignKeysEnabledDB(ctx, db)
	if err != nil {
		return fmt.Errorf("read PRAGMA foreign_keys: %w", err)
	}
	if !fkOn {
		return withMigrationTx(db, fn)
	}
	return runPinnedFKOffTx(ctx, db, strictRestore, fn)
}

func runMigrationV37WithFKOff(db *sql.DB) error {
	return runWithFKOffTx(db, false, migrateV37)
}

func restoreForeignKeysOrEvict(ctx context.Context, conn *sql.Conn) {
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		// Evict connection so the pool never reuses FK=OFF after a restore failure.
		_ = conn.Raw(func(_ any) error { return driver.ErrBadConn })
	}
}

func runPinnedFKOffTx(ctx context.Context, db *sql.DB, strictRestore bool, fn func(*sql.Tx) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection for FK-disabled migration: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = conn.Close() // best-effort return of pinned connection
		}
	}()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign_keys for migration: %w", err)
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
		return withDisabledFKTx(db, strictRestore, fn)
	}
	if err != nil {
		return fmt.Errorf("begin FK-disabled migration transaction: %w", err)
	}
	if err := execMigrationTxAndCommit(tx, fn); err != nil {
		return err
	}
	fkRestored = true
	return finishPinnedFKRestore(ctx, conn, strictRestore)
}

func finishPinnedFKRestore(ctx context.Context, conn *sql.Conn, strictRestore bool) error {
	if !strictRestore {
		restoreForeignKeysOrEvict(ctx, conn)
		return nil
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		// Evict directly instead of retrying PRAGMA foreign_keys = ON on a broken conn.
		_ = conn.Raw(func(_ any) error { return driver.ErrBadConn })
		return fmt.Errorf("re-enable foreign_keys after migration: %w", err)
	}
	return nil
}

func readForeignKeysEnabledDB(ctx context.Context, db *sql.DB) (bool, error) {
	var enabled int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&enabled); err != nil {
		return false, err
	}
	return enabled == 1, nil
}

func execMigrationTxAndCommit(tx *sql.Tx, fn func(*sql.Tx) error) error {
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration transaction: %w", err)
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
