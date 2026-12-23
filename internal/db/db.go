package db

import (
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// CurrentSchemaVersion is incremented whenever schema or migrations change.
// History:
//
//	16 — E07-F42 (size columns)
//	17 — B018  (drop entity_type CHECKs from polymorphic-association tables)
//	18 — E19-F01 (sprints, sprint_assignments, sprint_capacity)
//	19 — E19-F03 (sprint_completions table)
//	20 — B027   (expand entity_notes.note_type CHECK to include 'review' and 'requirement')
//	21 — E35-F03 (entity_claims table)
//	22 — E19-F07 (sprint_order column + partial unique index + backfill)
//	23 — E19-F08 (drop idx_sprints_active_one)
//	24 — E07-F43 (replace task_search_fts with unified entity_search_fts)
//	25 — B036   (repair task_history rejection_reason migration ordering)
//	26 — E36 metrics (rebuild work_sessions entity-generic)
//	27 — E36 metrics (drop entity_notes.note_type CHECK)
//	28 — E38 guarded advances (advance_guard_consumptions table)
//	29 — E39-F01 (Questions base table, indexes, triggers)
//	30 — E39-F01 (add Question metadata to unified search projection)
//	31 — E39-F02 (convert predecessor Question draft records to open)
//	32 — E39-F03 (add question_blocks to entity_relationships vocabulary)
//	33 — B049   (task_display_data cross-entity relationship generalization)
//	34 — B055   (task_display_data dependencies_json outgoing task depends_on only)
//	35 — E19-F10 (sprint admission overrides and Sprint Goal Reviews)
//	36 — E34-F01 (entity_claims harness/harness_version/harness_model columns)
//	37 — E43-F01 (Schema v37 baseline DDL, 80 polymorphic cascade triggers,
//	              change_cards ON DELETE SET NULL rebuild, 9-type
//	              viewer_task_relationships, legacy table drops, and 1-to-1
//	              task_history -> entity_history reconciliation)
const CurrentSchemaVersion = 37

// InitDB initializes the SQLite database with complete schema.
//
// Deferred SQLite write transactions (the default _txlock=deferred used by
// InitDB) are unsupported for Shark database handles because concurrent read
// transactions upgrading to writes under WAL fail with SQLITE_BUSY without
// honoring busy_timeout. Production callers must use InitImmediateDB.
func InitDB(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dbPath+"?_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	configureConnectionPool(db)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}
	if err := configureSQLite(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to configure SQLite: %w", err)
	}
	if _, err := ApplySchemaIfNeeded(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to apply schema: %w", err)
	}
	return db, nil
}

// configureSQLite sets SQLite PRAGMA settings for optimal operation.
func configureSQLite(db *sql.DB) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA cache_size = -64000;",
		"PRAGMA temp_store = MEMORY;",
		"PRAGMA mmap_size = 30000000000;",
	}
	for _, pragma := range pragmas {
		if _, err := db.Exec(pragma); err != nil {
			return fmt.Errorf("failed to execute %q: %w", pragma, err)
		}
	}
	var fkEnabled int
	if err := db.QueryRow("PRAGMA foreign_keys;").Scan(&fkEnabled); err != nil {
		return fmt.Errorf("failed to verify foreign_keys: %w", err)
	}
	if fkEnabled != 1 {
		return fmt.Errorf("foreign_keys not enabled")
	}
	return nil
}

// ApplySchemaAndMigrations applies Schema v37 baseline (on fresh databases),
// ordered versioned migrations (version > currentVersion), and — on v37+
// databases when inspectSchemaHealth detects structural or history drift —
// atomic repair and task_history -> entity_history reconciliation.
func ApplySchemaAndMigrations(db *sql.DB) error {
	currentVersion, hasVersion, err := lookupSchemaVersion(db)
	if err != nil {
		return err
	}
	if hasVersion && currentVersion >= CurrentSchemaVersion {
		if currentVersion > CurrentSchemaVersion {
			_, err := reconcileFutureVersionHistoryIfPresent(db)
			return err
		}
		state, missingTable, err := inspectSchemaHealth(db)
		if err != nil {
			return fmt.Errorf("failed to inspect schema health: %w", err)
		}
		if !missingTable && !state.needsRepair() {
			return nil
		}
		return repairAndReconcileV37(db, state, missingTable)
	}
	return applySchemaWithVersion(db, currentVersion, hasVersion)
}

func applySchemaWithVersion(db *sql.DB, currentVersion int, hasVersion bool) error {
	if !hasVersion {
		empty, err := isUninitializedDatabase(db)
		if err != nil {
			return fmt.Errorf("failed to inspect database state: %w", err)
		}
		if empty {
			return initializeFreshV37Schema(db)
		}
		currentVersion = 0
	}

	if currentVersion < CurrentSchemaVersion-1 {
		created, err := ensureUpgradeBaseTables(db, currentVersion)
		if err != nil {
			cleanupPrecreatedTables(db, created)
			return fmt.Errorf("failed to ensure base tables: %w", err)
		}
		// Do not drop precreated tables after runVersionedMigrations starts:
		// earlier migrations may have committed and retired legacy sources.
		if err := runVersionedMigrations(db, currentVersion); err != nil {
			return fmt.Errorf("failed to run migrations: %w", err)
		}
		return nil
	}
	if err := runVersionedMigrations(db, currentVersion); err != nil {
		return fmt.Errorf("failed to run migrations: %w", err)
	}
	return nil
}

func initializeFreshV37Schema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin fresh v37 initialization: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := applyBaselineV37Schema(tx); err != nil {
		return fmt.Errorf("failed to apply baseline v37 schema: %w", err)
	}
	if err := setSchemaVersionIfNeededExec(tx, CurrentSchemaVersion); err != nil {
		return fmt.Errorf("failed to set schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit fresh v37 initialization: %w", err)
	}
	return nil
}

// ApplySchemaIfNeeded checks the schema version and single-query health check
// before applying schema/migrations. On healthy v37+ databases it runs <= 2
// SQL queries and returns (false, nil). Returns true if schema or history
// repair was applied.
func ApplySchemaIfNeeded(db *sql.DB) (bool, error) {
	version, hasVersion, err := lookupSchemaVersion(db)
	if err != nil {
		return false, err
	}

	if hasVersion && version >= CurrentSchemaVersion {
		if version > CurrentSchemaVersion {
			return reconcileFutureVersionHistoryIfPresent(db)
		}
		state, missingTable, err := inspectSchemaHealth(db)
		if err != nil {
			return false, fmt.Errorf("failed to inspect schema health: %w", err)
		}
		if !missingTable && !state.needsRepair() {
			return false, nil
		}
		if err := repairAndReconcileV37(db, state, missingTable); err != nil {
			return false, err
		}
		return true, nil
	}

	if err := applySchemaWithVersion(db, version, hasVersion); err != nil {
		return false, err
	}
	return true, nil
}

// CheckIntegrity runs PRAGMA integrity_check on the database.
func CheckIntegrity(db *sql.DB) error {
	var result string
	if err := db.QueryRow("PRAGMA integrity_check;").Scan(&result); err != nil {
		return fmt.Errorf("failed to run integrity_check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("database integrity check failed: %s", result)
	}
	return nil
}

// BackupDatabase creates a timestamped backup of the database file and associated WAL files.
func BackupDatabase(dbPath string) (string, error) {
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return "", fmt.Errorf("database file does not exist: %s", dbPath)
	}
	timestamp := time.Now().Format("20060102_150405")
	dir := filepath.Dir(dbPath)
	baseName := filepath.Base(dbPath)
	ext := filepath.Ext(baseName)
	backupPath := filepath.Join(dir, fmt.Sprintf("%s_%s_backup%s", baseName[:len(baseName)-len(ext)], timestamp, ext))

	if err := copyFile(dbPath, backupPath); err != nil {
		return "", fmt.Errorf("failed to backup database: %w", err)
	}
	for _, walFile := range []string{dbPath + "-wal", dbPath + "-shm"} {
		if _, err := os.Stat(walFile); err == nil {
			if err := copyFile(walFile, backupPath+filepath.Ext(walFile)); err != nil {
				slog.Warn("Failed to backup WAL file", "file", walFile, "error", err)
			}
		}
	}
	return backupPath, nil
}

func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("failed to open source file: %w", err)
	}
	defer func() { _ = sourceFile.Close() }()

	destFile, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer func() { _ = destFile.Close() }()

	if _, err := io.Copy(destFile, sourceFile); err != nil {
		return fmt.Errorf("failed to copy file: %w", err)
	}
	if err := destFile.Sync(); err != nil {
		return fmt.Errorf("failed to sync file: %w", err)
	}
	return nil
}
