package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entitydoc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedR6V11LegacyDocDB(t *testing.T, d *sql.DB, spec compatDocViewDef, withUnrelated bool) {
	t.Helper()
	require.NoError(t, createLegacyPreQuestionBaseSchema(d))
	_, err := d.Exec("DROP TABLE entity_documents")
	require.NoError(t, err)
	for _, stmt := range r5Historical64a1d240Stmts {
		if strings.HasPrefix(stmt, "CREATE TABLE epic_documents ") || strings.HasPrefix(stmt, "CREATE TABLE feature_documents ") || strings.HasPrefix(stmt, "CREATE TABLE task_documents ") {
			_, err = d.Exec(stmt)
			require.NoError(t, err)
		}
	}
	require.NoError(t, runVersionedMigrationsUpTo(d, 0, 11))
	require.NoError(t, createPolymorphicTables(d))
	require.NoError(t, setSchemaVersion(d, 11))
	for _, q := range []string{
		"INSERT INTO epics(id,key,title,status,priority) VALUES(1,'E01','epic','active','medium')",
		"INSERT INTO features(id,epic_id,key,title,status) VALUES(1,1,'E01-F01','feature','active')",
		"INSERT INTO tasks(id,feature_id,key,title,status) VALUES(1,1,'T-E01-F01-001','task','todo')",
		"INSERT INTO bugs(id,key,title,status,severity) VALUES(1,'B001','bug','reported','medium')",
		"INSERT INTO change_cards(id,key,title,status) VALUES(1,'CC-001','change','proposed')",
		"INSERT INTO documents(id,title,file_path) VALUES(1,'source','source.md'),(2,'existing','existing.md')",
	} {
		_, err = d.Exec(q)
		require.NoError(t, err, q)
	}
	_, err = d.Exec(fmt.Sprintf("INSERT INTO %s(%s,document_id) VALUES(1,1)", spec.viewName, spec.idColumn))
	require.NoError(t, err)
	if withUnrelated {
		_, err = d.Exec("INSERT INTO entity_documents(entity_type,entity_id,document_id) VALUES(?,1,2)", spec.entityType)
		require.NoError(t, err)
	}
}

func checkR6LegacyDocIntegrityCase(t *testing.T, open func(*testing.T) *sql.DB, spec compatDocViewDef, mode string) {
	t.Helper()
	d := open(t)
	seedR6V11LegacyDocDB(t, d, spec, mode != "skip-empty-destination")
	if mode != "normal" {
		trig := fmt.Sprintf("CREATE TRIGGER uat_skip_doc BEFORE INSERT ON entity_documents WHEN NEW.entity_type='%s' AND NEW.document_id=1 BEGIN SELECT RAISE(IGNORE); END", spec.entityType)
		_, err := d.Exec(trig)
		require.NoError(t, err)
	}
	var err error
	if mode == "skip-populated-checked" {
		_, err = ApplySchemaIfNeeded(d)
	} else {
		err = ApplySchemaAndMigrations(d)
	}
	var v, n, src int
	require.NoError(t, d.QueryRow("SELECT MAX(version) FROM schema_version").Scan(&v))
	require.NoError(t, d.QueryRow("SELECT COUNT(*) FROM entity_documents WHERE entity_type=? AND entity_id=1 AND document_id=1", spec.entityType).Scan(&n))
	require.NoError(t, d.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", spec.viewName).Scan(&src))
	if mode == "normal" {
		require.NoError(t, err)
		assert.Equal(t, CurrentSchemaVersion, v)
		assert.Equal(t, 1, n)
		docs, readErr := entitydoc.NewEntityDocumentRepository(dbconn.NewDB(d)).ListForEntity(context.Background(), models.EntityType(spec.entityType), 1)
		require.NoError(t, readErr)
		assert.Len(t, docs, 2)
		return
	}
	require.Error(t, err)
	assert.Contains(t, err.Error(), "verification failed")
	assert.Equal(t, 11, v)
	assert.Equal(t, 0, n)
	assert.Equal(t, 1, src, "legacy source table must stay intact on verification failure")

	// Clearing the fault converges cleanly to v37 and preserves source doc link.
	_, dropErr := d.Exec("DROP TRIGGER uat_skip_doc")
	require.NoError(t, dropErr)
	require.NoError(t, ApplySchemaAndMigrations(d))
	require.NoError(t, d.QueryRow("SELECT MAX(version) FROM schema_version").Scan(&v))
	assert.Equal(t, CurrentSchemaVersion, v)
	docs, readErr := entitydoc.NewEntityDocumentRepository(dbconn.NewDB(d)).ListForEntity(context.Background(), models.EntityType(spec.entityType), 1)
	require.NoError(t, readErr)
	wantDocs := 2
	if mode == "skip-empty-destination" {
		wantDocs = 1
	}
	assert.Len(t, docs, wantDocs)
}

func runR6LegacyDocMatrix(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	modes := []string{"normal", "skip-empty-destination", "skip-populated-full", "skip-populated-checked"}
	for _, spec := range compatDocumentViews {
		for _, mode := range modes {
			t.Run(spec.entityType+"/"+mode, func(t *testing.T) {
				checkR6LegacyDocIntegrityCase(t, open, spec, mode)
			})
		}
	}
}

func TestUATGuard_R6_LegacyDocumentIntegrity(t *testing.T) {
	runR6LegacyDocMatrix(t, openRawTempSQLite)
}

func TestUATGuard_R6_LegacyDocEdgeCases(t *testing.T) {
	t.Run("link_type_reconcile_and_update_suppression", checkR6LinkTypeReconcileAndSuppression)
	t.Run("destination_explicit_link_type_wins", checkR6DestinationExplicitLinkTypeWins)
	t.Run("conflicting_and_identical_duplicate_link_types", checkR6DuplicateLinkTypes)
	t.Run("null_ids_fail_closed_and_null_created_at_coalesces", checkR6NullDocIDsFailClosed)
	t.Run("v12_task_history_masked_by_unrelated_row_fails_closed", checkR6TaskHistoryMaskedFailsClosed)
}

func checkR6LinkTypeReconcileAndSuppression(t *testing.T) {
	d := openRawTempSQLite(t)
	seedR6V11LegacyDocDB(t, d, compatDocumentViews[2], false)
	_, err := d.Exec(`UPDATE task_documents SET link_type='spec' WHERE task_id=1 AND document_id=1`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO entity_documents(entity_type,entity_id,document_id,link_type) VALUES('task',1,1,'general')`)
	require.NoError(t, err)
	_, err = d.Exec(`CREATE TRIGGER skip_lt_upd BEFORE UPDATE ON entity_documents WHEN NEW.entity_type='task' AND NEW.document_id=1 BEGIN SELECT RAISE(IGNORE); END`)
	require.NoError(t, err)
	err = ApplySchemaAndMigrations(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "verification failed")
	_, err = d.Exec(`DROP TRIGGER skip_lt_upd`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(d))
	var lt string
	require.NoError(t, d.QueryRow(`SELECT link_type FROM entity_documents WHERE entity_type='task' AND entity_id=1 AND document_id=1`).Scan(&lt))
	assert.Equal(t, "spec", lt)
}

func checkR6DestinationExplicitLinkTypeWins(t *testing.T) {
	d := openRawTempSQLite(t)
	seedR6V11LegacyDocDB(t, d, compatDocumentViews[2], false)
	_, err := d.Exec(`UPDATE task_documents SET link_type='spec' WHERE task_id=1 AND document_id=1`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO entity_documents(entity_type,entity_id,document_id,link_type) VALUES('task',1,1,'architecture')`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(d))
	var lt string
	require.NoError(t, d.QueryRow(`SELECT link_type FROM entity_documents WHERE entity_type='task' AND entity_id=1 AND document_id=1`).Scan(&lt))
	assert.Equal(t, "architecture", lt)
}

func checkR6DuplicateLinkTypes(t *testing.T) {
	d := openRawTempSQLite(t)
	require.NoError(t, createPolymorphicTables(d))
	for _, q := range []string{
		`CREATE TABLE documents (id INTEGER PRIMARY KEY, title TEXT, file_path TEXT)`,
		`INSERT INTO documents VALUES (1, 'd', 'd.md')`,
		`CREATE TABLE task_documents (task_id INTEGER, document_id INTEGER, link_type TEXT, created_at TIMESTAMP)`,
		`INSERT INTO task_documents VALUES (1, 1, 'spec', NULL), (1, 1, 'design', NULL)`,
	} {
		_, err := d.Exec(q)
		require.NoError(t, err)
	}
	err := migrateDocumentDataToPolymorphic(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicting link_type")

	_, err = d.Exec(`DELETE FROM task_documents`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO task_documents VALUES (1, 1, 'spec', NULL), (1, 1, 'spec', NULL)`)
	require.NoError(t, err)
	require.NoError(t, migrateDocumentDataToPolymorphic(d))
	require.NoError(t, verifyPolymorphicMigration(d))
}

func checkR6NullDocIDsFailClosed(t *testing.T) {
	d := openRawTempSQLite(t)
	require.NoError(t, createPolymorphicTables(d))
	for _, q := range []string{
		`CREATE TABLE documents (id INTEGER PRIMARY KEY, title TEXT, file_path TEXT)`,
		`INSERT INTO documents VALUES (1, 'd', 'd.md')`,
		`CREATE TABLE epic_documents (epic_id INTEGER, document_id INTEGER, created_at TIMESTAMP)`,
		`INSERT INTO epic_documents VALUES (1, NULL, NULL)`,
	} {
		_, err := d.Exec(q)
		require.NoError(t, err)
	}
	err := migrateDocumentDataToPolymorphic(d)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "NULL")

	_, err = d.Exec(`DELETE FROM epic_documents`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO epic_documents VALUES (1, 1, NULL)`)
	require.NoError(t, err)
	require.NoError(t, migrateDocumentDataToPolymorphic(d))
	require.NoError(t, verifyPolymorphicMigration(d))
	var createdAt sql.NullString
	require.NoError(t, d.QueryRow(`SELECT created_at FROM entity_documents WHERE entity_type='epic' AND entity_id=1 AND document_id=1`).Scan(&createdAt))
	assert.True(t, createdAt.Valid)
	assert.NotEmpty(t, createdAt.String)
}

func checkR6TaskHistoryMaskedFailsClosed(t *testing.T) {
	for _, withOldDocs := range []bool{true, false} {
		d := openRawTempSQLite(t)
		require.NoError(t, createPolymorphicTables(d))
		_, err := d.Exec(`CREATE TABLE task_history (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, old_status TEXT, new_status TEXT NOT NULL, agent TEXT, notes TEXT, timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`)
		require.NoError(t, err)
		if withOldDocs {
			_, err = d.Exec(`CREATE TABLE documents (id INTEGER PRIMARY KEY, title TEXT, file_path TEXT)`)
			require.NoError(t, err)
			_, err = d.Exec(`CREATE TABLE epic_documents (epic_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`)
			require.NoError(t, err)
		}
		_, err = d.Exec(`INSERT INTO task_history (task_id, old_status, new_status, agent, notes) VALUES (1, 'todo', 'done', 'dev', 'src')`)
		require.NoError(t, err)
		_, err = d.Exec(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes) VALUES ('task', 99, 'draft', 'todo', 'other', 'unrelated')`)
		require.NoError(t, err)
		_, err = d.Exec(`CREATE TRIGGER skip_eh BEFORE INSERT ON entity_history WHEN NEW.entity_id = 1 BEGIN SELECT RAISE(IGNORE); END`)
		require.NoError(t, err)
		err = migrateToPolymorphicTablesExec(d)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "verification failed")
	}
}

func TestUATGuard_R6_SiblingsABCD(t *testing.T) {
	t.Run("v5_preserves_optional_columns_and_rejection_note", checkR6V5PreservesOptionalCols)
	t.Run("v5_unexpected_column_loss_fails_closed", checkR6V5UnexpectedColLoss)
	t.Run("v13_phase_2_3_4_suppression_fails_closed", checkR6V13SuppressionFailsClosed)
	t.Run("v11_bugs_without_linked_cols_and_v7_ideas_order", checkR6V11BugsAndV7Ideas)
}

func checkR6V5PreservesOptionalCols(t *testing.T) {
	d := openRawTempSQLite(t)
	err := withDisabledFKTx(d, true, func(tx *sql.Tx) error {
		for _, q := range []string{
			`CREATE TABLE epics (id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, description TEXT, status TEXT NOT NULL CHECK (status IN ('draft','active')), priority TEXT NOT NULL CHECK (priority IN ('high','medium','low')), business_value TEXT CHECK (business_value IN ('high','medium','low')), file_path TEXT, slug TEXT, context_data TEXT, size INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
			`CREATE TABLE features (id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, description TEXT, status TEXT NOT NULL CHECK (status IN ('draft','active')), progress_pct REAL NOT NULL DEFAULT 0.0, execution_order INTEGER NULL, file_path TEXT, slug TEXT, status_override BOOLEAN DEFAULT 0, context_data TEXT, size INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE)`,
			`CREATE TABLE tasks (id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, description TEXT, status TEXT NOT NULL CHECK (status IN ('todo','done')), agent_type TEXT, priority INTEGER NOT NULL DEFAULT 5, depends_on TEXT, assigned_agent TEXT, file_path TEXT, blocked_reason TEXT, execution_order INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, started_at TIMESTAMP, completed_at TIMESTAMP, blocked_at TIMESTAMP, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, size INTEGER NULL, FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE)`,
			taskHistoryTableSQL,
			`CREATE TABLE documents (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, file_path TEXT NOT NULL)`,
			`CREATE TABLE task_documents (task_id INTEGER NOT NULL, document_id INTEGER NOT NULL, link_type TEXT DEFAULT 'general', created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (task_id, document_id), FOREIGN KEY (task_id) REFERENCES "tasks_old"(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
			`CREATE TABLE task_notes (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, note_type TEXT CHECK (note_type IN ('comment','rejection')) NOT NULL, content TEXT NOT NULL, created_by TEXT, metadata TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, FOREIGN KEY (task_id) REFERENCES "tasks_old"(id) ON DELETE CASCADE)`,
			`INSERT INTO epics (id, key, title, status, priority, context_data, size) VALUES (1, 'E01', 'E', 'active', 'medium', '{"a":1}', 3)`,
			`INSERT INTO features (id, epic_id, key, title, status, status_override, context_data, size) VALUES (1, 1, 'E01-F01', 'F', 'active', 1, '{"b":2}', 5)`,
			`INSERT INTO tasks (id, feature_id, key, title, status, size) VALUES (1, 1, 'T-E01-F01-001', 'T', 'todo', 2)`,
			`INSERT INTO documents VALUES (1, 'Doc', 'doc.md')`,
			`INSERT INTO task_documents (task_id, document_id, link_type) VALUES (1, 1, 'spec')`,
			`INSERT INTO task_notes (task_id, note_type, content, metadata) VALUES (1, 'rejection', 'bad', '{"m":9}')`,
		} {
			if _, execErr := tx.Exec(q); execErr != nil {
				return execErr
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, runStatusAndFKFixes(d))
	var eCtx, fCtx, lt, meta string
	var eSize, fSize, tSize, override int
	require.NoError(t, d.QueryRow(`SELECT context_data, size FROM epics WHERE id=1`).Scan(&eCtx, &eSize))
	require.NoError(t, d.QueryRow(`SELECT status_override, context_data, size FROM features WHERE id=1`).Scan(&override, &fCtx, &fSize))
	require.NoError(t, d.QueryRow(`SELECT size FROM tasks WHERE id=1`).Scan(&tSize))
	require.NoError(t, d.QueryRow(`SELECT link_type FROM task_documents WHERE task_id=1`).Scan(&lt))
	require.NoError(t, d.QueryRow(`SELECT metadata FROM task_notes WHERE task_id=1`).Scan(&meta))
	assert.Equal(t, `{"a":1}`, eCtx)
	assert.Equal(t, 3, eSize)
	assert.Equal(t, 1, override)
	assert.Equal(t, `{"b":2}`, fCtx)
	assert.Equal(t, 5, fSize)
	assert.Equal(t, 2, tSize)
	assert.Equal(t, "spec", lt)
	assert.Equal(t, `{"m":9}`, meta)
}

func checkR6V5UnexpectedColLoss(t *testing.T) {
	d := openRawTempSQLite(t)
	_, err := d.Exec(`CREATE TABLE src (id INTEGER, extra TEXT)`)
	require.NoError(t, err)
	_, err = d.Exec(`CREATE TABLE dst (id INTEGER)`)
	require.NoError(t, err)
	err = verifyNoUnexpectedColumnLoss(d, "src", "dst", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "extra")
}

func checkR6V13SuppressionFailsClosed(t *testing.T) {
	d := openRawTempSQLite(t)
	require.NoError(t, createLegacyPreQuestionBaseSchema(d))
	require.NoError(t, runVersionedMigrationsUpTo(d, 0, 12))
	for _, q := range []string{
		`INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'E', 'active', 'medium')`,
		`INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'F', 'active')`,
		`INSERT INTO tasks (id, feature_id, key, title, status, depends_on) VALUES (1, 1, 'T-E01-F01-001', 'T1', 'todo', ''), (2, 1, 'T-E01-F01-002', 'T2', 'todo', '["T-E01-F01-001"]')`,
		`INSERT INTO bugs (id, key, title, status, severity, linked_entity_type, linked_entity_key) VALUES (1, 'B001', 'B', 'reported', 'medium', 'task', 'T-E01-F01-001')`,
		`INSERT INTO change_cards (id, key, title, status, epic_id) VALUES (1, 'CC-001', 'C', 'proposed', 1)`,
	} {
		_, err := d.Exec(q)
		require.NoError(t, err, q)
	}
	require.NoError(t, withMigrationTx(d, func(tx *sql.Tx) error { return migrateAddEntityRelationships(tx) }))
	for _, tc := range []struct{ trig, when string }{
		{"skip_p2", "NEW.from_entity_type='task' AND NEW.relationship_type='depends_on'"},
		{"skip_p3", "NEW.from_entity_type='bug'"},
		{"skip_p4", "NEW.from_entity_type='change'"},
	} {
		_, err := d.Exec(fmt.Sprintf(`CREATE TRIGGER %s BEFORE INSERT ON entity_relationships WHEN %s BEGIN SELECT RAISE(IGNORE); END`, tc.trig, tc.when))
		require.NoError(t, err)
		err = runVersionedMigrationsUpTo(d, 12, 13)
		require.Error(t, err, tc.trig)
		assert.Contains(t, err.Error(), "verification failed")
		_, err = d.Exec("DROP TRIGGER " + tc.trig)
		require.NoError(t, err)
	}
	require.NoError(t, runVersionedMigrationsUpTo(d, 12, 13))
}

func checkR6V11BugsAndV7Ideas(t *testing.T) {
	d := openRawTempSQLite(t)
	_, err := d.Exec(`CREATE TABLE bugs (id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, status TEXT NOT NULL, severity TEXT NOT NULL)`)
	require.NoError(t, err)
	require.NoError(t, ensureLegacyBugsTable(d))
	ok, err := columnExists(d, "bugs", "linked_entity_type")
	require.NoError(t, err)
	assert.True(t, ok)

	d2 := openRawTempSQLite(t)
	_, err = d2.Exec(`CREATE TABLE ideas (id INTEGER PRIMARY KEY, key TEXT, "order" INTEGER, display_order INTEGER)`)
	require.NoError(t, err)
	_, err = d2.Exec(`INSERT INTO ideas VALUES (1, 'I001', 7, NULL), (2, 'I002', 9, 2)`)
	require.NoError(t, err)
	require.NoError(t, withMigrationTx(d2, migrateIdeasOrderColumnTx))
	var o1, o2 int
	require.NoError(t, d2.QueryRow(`SELECT display_order FROM ideas WHERE id=1`).Scan(&o1))
	require.NoError(t, d2.QueryRow(`SELECT display_order FROM ideas WHERE id=2`).Scan(&o2))
	assert.Equal(t, 7, o1)
	assert.Equal(t, 2, o2)
}

func openFreshV37R6Task(t *testing.T, open func(*testing.T) *sql.DB, status string) (*sql.DB, int64) {
	t.Helper()
	d := open(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	return d, seedR10TaskFixture(t, d, status)
}

func assertReconciledOrder(t *testing.T, d *sql.DB, tid int64, wantOrder []string, wantLatest string) {
	t.Helper()
	applied, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, wantOrder, readEHOrderByID(t, d, tid))
	assert.Equal(t, wantLatest, readLatestEHStatus(t, d, tid))
	assert.Zero(t, countUnmatchedTH(t, d))
	warm, err := ApplySchemaIfNeeded(d)
	require.NoError(t, err)
	assert.False(t, warm)
}

func runTCF02018L4SameSecondRollbackCheck(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	t.Run("unpaired_f02_creation_before_same_second_rollback", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "review")
		seedEH(t, d, tid, []ehSeed{{toStatus: "draft", changedAt: "2026-12-22 21:09:22.150+00:00"}})
		seedTH(t, d, tid, []thSeed{
			{oldStatus: ns("draft"), newStatus: "development", timestamp: "2026-12-22 21:09:22"},
			{oldStatus: ns("development"), newStatus: "review", timestamp: "2026-12-22 21:09:22"},
		})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->development", "development->review"}, "review")
	})
	t.Run("unpaired_f02_creation_cycle_back_to_draft", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "draft")
		seedEH(t, d, tid, []ehSeed{{toStatus: "draft", changedAt: "2026-12-22 21:09:22.150+00:00"}})
		seedTH(t, d, tid, []thSeed{
			{oldStatus: ns("draft"), newStatus: "development", timestamp: "2026-12-22 21:09:22"},
			{oldStatus: ns("development"), newStatus: "draft", timestamp: "2026-12-22 21:09:22"},
		})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->development", "development->draft"}, "draft")
	})
	t.Run("unpaired_f02_creation_plus_transition_and_rollback", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "development")
		seedEH(t, d, tid, []ehSeed{
			{toStatus: "draft", changedAt: "2026-12-22 21:09:22.100+00:00"},
			{fromStatus: ns("draft"), toStatus: "in_progress", changedAt: "2026-12-22 21:09:22.300+00:00"},
		})
		seedTH(t, d, tid, []thSeed{
			{oldStatus: ns("in_progress"), newStatus: "review", timestamp: "2026-12-22 21:09:22"},
			{oldStatus: ns("review"), newStatus: "development", timestamp: "2026-12-22 21:09:22"},
		})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->in_progress", "in_progress->review", "review->development"}, "development")
	})
	t.Run("equal_sort_ms_unique_status_chain_tie_break", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "on_hold")
		seedEH(t, d, tid, []ehSeed{
			{toStatus: "draft", changedAt: "2026-12-22 21:09:22.050+00:00"},
			{fromStatus: ns("in_progress"), toStatus: "review", changedAt: "2026-12-22 21:09:22.300+00:00"},
		})
		seedTH(t, d, tid, []thSeed{
			{oldStatus: ns("draft"), newStatus: "in_progress", timestamp: "2026-12-22 21:09:22"},
			{oldStatus: ns("review"), newStatus: "on_hold", timestamp: "2026-12-22 21:09:22"},
		})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->in_progress", "in_progress->review", "review->on_hold"}, "on_hold")
	})
}

func runTCF02019L3ClockAheadCreationCheck(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	t.Run("paired_transition_with_client_clock_ahead_creation", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "in_progress")
		seedEH(t, d, tid, []ehSeed{{fromStatus: ns("draft"), toStatus: "in_progress", changedAt: "2026-12-22 21:09:22.180+00:00"}})
		seedTH(t, d, tid, []thSeed{
			{newStatus: "draft", agent: "creator", notes: "Task created", timestamp: "2026-12-22 21:09:23.050+00:00"},
			{oldStatus: ns("draft"), newStatus: "in_progress", timestamp: "2026-12-22 21:09:22"},
		})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->in_progress"}, "in_progress")
	})
	t.Run("clock_ahead_creation_with_unpaired_later_transition", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "review")
		seedEH(t, d, tid, []ehSeed{{fromStatus: ns("in_progress"), toStatus: "review", changedAt: "2026-12-22 21:09:22.500+00:00"}})
		seedTH(t, d, tid, []thSeed{
			{newStatus: "draft", agent: "creator", notes: "Task created", timestamp: "2026-12-22 21:09:23.050+00:00"},
			{oldStatus: ns("draft"), newStatus: "in_progress", timestamp: "2026-12-22 21:09:22"},
		})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->in_progress", "in_progress->review"}, "review")
	})
	t.Run("unpaired_clock_ahead_creation_before_db_clock_transition", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "in_progress")
		seedEH(t, d, tid, []ehSeed{{toStatus: "draft", changedAt: "2026-12-22 21:09:23.050+00:00"}})
		seedTH(t, d, tid, []thSeed{{oldStatus: ns("draft"), newStatus: "in_progress", timestamp: "2026-12-22 21:09:22"}})
		assertReconciledOrder(t, d, tid, []string{"<NULL>->draft", "draft->in_progress"}, "in_progress")
	})
	t.Run("non_first_null_old_status_stays_in_timestamp_order", func(t *testing.T) {
		d, tid := openFreshV37R6Task(t, open, "review")
		seedEH(t, d, tid, []ehSeed{{fromStatus: ns("draft"), toStatus: "in_progress", changedAt: "2026-12-22 21:09:22.100+00:00"}})
		seedTH(t, d, tid, []thSeed{
			{oldStatus: ns("draft"), newStatus: "in_progress", timestamp: "2026-12-22 21:09:22"},
			{newStatus: "review", timestamp: "2026-12-22 21:09:25"},
		})
		assertReconciledOrder(t, d, tid, []string{"draft->in_progress", "<NULL>->review"}, "review")
	})
}

func TestTC_F02_018_L4SameSecondRollback(t *testing.T) {
	runTCF02018L4SameSecondRollbackCheck(t, openRawTempSQLite)
}

func TestTC_F02_019_L3ClockAheadCreation(t *testing.T) {
	runTCF02019L3ClockAheadCreationCheck(t, openRawTempSQLite)
}

func TestTC_F02_018_StatusChainTieBreakAmbiguousFallback(t *testing.T) {
	ms := ni(22000)
	mk := func(id int64, from, to string, rank int, sub int64) ehOrderRow {
		return ehOrderRow{id: id, normFrom: from, toStatus: to, sortMS: ms, anchorRank: rank, subEHID: sub}
	}
	cases := []struct {
		name string
		in   []ehOrderRow
		want []int64
	}{
		{"unique_chain_overrides_anchor", []ehOrderRow{mk(1, "in_progress", "review", 0, 2), mk(2, "draft", "in_progress", 1, 0), mk(3, "review", "on_hold", 2, 0)}, []int64{2, 1, 3}},
		{"fork_falls_back", []ehOrderRow{mk(1, "draft", "a", 1, 0), mk(2, "draft", "b", 2, 0)}, []int64{1, 2}},
		{"merge_falls_back", []ehOrderRow{mk(1, "a", "done", 1, 0), mk(2, "b", "done", 2, 0)}, []int64{1, 2}},
		{"cycle_falls_back", []ehOrderRow{mk(1, "a", "b", 1, 0), mk(2, "b", "a", 2, 0)}, []int64{1, 2}},
		{"duplicate_falls_back", []ehOrderRow{mk(1, "a", "b", 0, 1), mk(2, "a", "b", 0, 2)}, []int64{1, 2}},
		{"disconnected_falls_back", []ehOrderRow{mk(1, "a", "b", 1, 0), mk(2, "c", "d", 2, 0)}, []int64{1, 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]ehOrderRow(nil), tc.in...)
			applyStatusChainTieBreaks(rows)
			got := make([]int64, len(rows))
			for i, r := range rows {
				got[i] = r.id
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
