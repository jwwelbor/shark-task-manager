# Database Management - CRITICAL WARNINGS

## ⚠️ MIGRATIONS, BASELINE DDL, AND skip_migrations FLAG

Schema initialization and upgrades use a **baseline + versioned migration registry** (`internal/db/migrations.go`, `internal/db/baseline_tables.go`, `internal/db/schema_repair.go`, `internal/db/db.go`). **Fresh databases initialize directly from the baseline DDL (`initializeFreshV37Schema`) and skip the migration list**, so bumping `CurrentSchemaVersion` alone does NOT give new databases a schema change.

### How it works

- **This code runs on every command, and Turso bills for each row read.** On a current database it must stay cheap: never scan a data table (`task_history`, `entity_history`, `tasks`, …) here. A history comparison at startup once used up a month's Turso quota in a day (B130). `TestB130_StartupNeverComparesHistory` and `TestSQLD_TC002_I02_F03TursoWarmReopen` (`make test-sqld`, checks `rows_read`) guard this.
- **Turso with `skip_migrations: true`** calls `ApplySchemaIfNeeded`. On a current database it reads one `schema_version` row and stops. It still upgrades a database that is behind. It does **not** look for structural drift.
- **Turso with `skip_migrations: false` (default)** and **local SQLite (`db.InitImmediateDB`)** call `ApplySchemaAndMigrations`. On a current database it also runs `inspectSchemaHealth`, which reads only schema metadata, and calls `repairAndReconcileV37` on the drift it knows about: a missing view, search table, history table or `advance_guard_consumptions`, a leftover legacy table, a changed column order, nullability or primary key, or a wrong foreign key on `change_cards`, `features`, `tasks`, `task_history` or `work_sessions`. It does not notice changed `CHECK` or `UNIQUE` constraints, missing indexes, or most missing columns.
- **Databases newer than the binary** are left untouched by both.
- **`task_history` is copied into `entity_history` only by the v37 migration and by a structural repair.** Rows that a pre-v37 build writes after the upgrade stay in `task_history`. No command copies them today; `BackfillTaskHistoryToEntityHistory` can, but only from Go code.
- **Empty / uninitialized databases** call `initializeFreshV37Schema` (baseline DDL + `setSchemaVersionIfNeededExec` inside a transaction) and do **not** replay `versionedMigrations`.
- **Existing databases behind `CurrentSchemaVersion`** call `ensureUpgradeBaseTables` (gated by `baselineTableIntroducedVersion` in `internal/db/schema_repair.go:14`) and `runVersionedMigrations` (`internal/db/migrations.go:231`), executing every entry in `versionedMigrations` with `currentVersion < version <= CurrentSchemaVersion`.

### When You Add a Migration (new table, column, view, index, trigger, or constraint change)

1. Register a `versionedMigrations` entry in `internal/db/migrations.go` (do **not** use the removed `runMigrations()` function). **Inside its migration transaction, call `setSchemaVersionIfNeededExec(tx, <newVersion>)`** — `runVersionedMigrations` does not write `schema_version` automatically.
2. Update the matching baseline DDL (`internal/db/baseline_tables.go`, `internal/db/baseline_triggers.go`, or view helpers) so fresh databases match upgraded databases identically.
3. For any **new baseline table**, add it to `baselineTableIntroducedVersion` (`internal/db/schema_repair.go:14`) so older upgrades do not pre-create it before its migration runs.
4. Update `inspectSchemaHealth` / `schemaHealthQuery` (and repair helpers in `internal/db/schema_repair.go`) if drift on the new object must trigger startup repair. Check schema metadata only, never table contents.
5. Bump `CurrentSchemaVersion` in `internal/db/db.go` (e.g., `37 → 38`), and update version assertions in `internal/db/v37_cutover_test.go` and `internal/db/sqlite_dsn_test.go`.
6. Verify fresh-vs-upgraded parity with `TestV37Parity_FreshVsUpgradedV36` (on both SQLite and `make test-sqld`).

### Checklist When Adding Any Migration

- [ ] Registered migration entry in `versionedMigrations` (`internal/db/migrations.go`) calling `setSchemaVersionIfNeededExec(tx, <newVersion>)`
- [ ] Updated matching baseline DDL (tables/indexes/triggers/views) for `initializeFreshV37Schema`
- [ ] Added any new table to `baselineTableIntroducedVersion` (`internal/db/schema_repair.go:14`)
- [ ] Updated `inspectSchemaHealth` / repair logic if drift detection is needed
- [ ] Bumped `CurrentSchemaVersion` constant and updated version assertions in `v37_cutover_test.go` / `sqlite_dsn_test.go`
- [ ] Verified fresh-vs-upgraded parity on SQLite and `sqld` (`make test-sqld`)

---

## ⚠️ DO NOT DELETE OR RECREATE THE DATABASE

The database file (`shark-tasks.db`) is the single source of truth for all project data. **Deleting it will cause data loss and sync errors.**

## What NOT To Do

❌ **DO NOT** run `make clean` during development (it deletes the database)
❌ **DO NOT** use `rm shark*` or glob patterns that match the database
❌ **DO NOT** delete the database to fix sync errors (fix the sync instead)
❌ **DO NOT** modify task files while running sync operations

## What To Do If Database Is Corrupted

If you need to reset the database:

1. **Backup first** (save the .db file elsewhere)
   ```bash
   cp shark-tasks.db shark-tasks.db.backup
   ```

2. **Delete ONLY the database file and WAL files:**
   ```bash
   rm shark-tasks.db shark-tasks.db-shm shark-tasks.db-wal
   ```

3. **Reinitialize:**
   ```bash
   ./bin/shark init --non-interactive
   ```

4. **Database is now empty** - create new epics/features/tasks as needed

## Database Recovery

If you accidentally deleted the database, there is no automatic sync from files.

Options:

1. **Restore from backup:**
   ```bash
   cp /path/to/backup/shark-tasks.db .
   ```

2. **If specific tasks are duplicated**, manually remove duplicate file or reset task in database

## Database Files

The following files are database-related and should not be manually edited or deleted:

- `shark-tasks.db` - Main database file
- `shark-tasks.db-shm` - Shared memory file (WAL mode)
- `shark-tasks.db-wal` - Write-Ahead Log (WAL mode)

These files work together for SQLite's Write-Ahead Logging mode which enables better concurrency.

## Recovery from Accidental Deletion

If you accidentally deleted the database:

1. **Check for backups** in the project root:
   ```bash
   ls -la *.db.backup *.db.bak
   ```

2. **If no backup exists**, you must recreate tasks manually:
   ```bash
   # Reinitialize database
   ./bin/shark init --non-interactive

   # Recreate epics, features, and tasks from task files
   # (Database is source of truth - task files are output only)
   ```

   **Note**: There is no automatic filesystem-to-database sync. You must recreate entities manually.

3. **Verify recovery:**
   ```bash
   ./bin/shark task list
   ./bin/shark epic list
   ```

## Prevention

- Add `shark-tasks.db` to important files for backups
- Consider using Turso cloud database for multi-machine sync and automatic backups
- Never use `make clean` during active development
- Be careful with shell globbing patterns like `rm shark*`
