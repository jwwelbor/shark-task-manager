---
research_schema: 2
rigor: complex
categories:
  - backend
  - data
  - workflow_operations
  - documentation
related_work: true
---

# E43-F03 Research Report: Unified DB Init, Backend Registry & Immediate DSN Hardening

## Scope

Unify `.sharkconfig.json` database config loading across `internal/dbinit` and `internal/cli/db_helper.go`, register `"local"` in `internal/db/registry.go` with canonical URL detection, reject `embedded_replica: true` before `dc.Backend == ""` and enforce `dbConfig.Validate()` inside `dbinit.Init` after `opts.DBPath` override and before `switch dbConfig.Backend`, bound `TursoDriver` connection pooling, preserve already-v37 `BackfillTaskHistoryToEntityHistory` reconciliation across both Turso `skip_migrations` modes, prove `I-02` warm reopen (`>= 1` `schema_version` query observed, `<= 2` schema/health queries inside `ApplySchemaIfNeeded`, `0` DDL) via ordinary `dbinit.Init` (separate from `cli.InitializeDatabaseFromConfig` config-loader equivalence), migrate the remaining non-test `db.InitDB` callers to `db.InitImmediateDB`, and close all 7 `TD-289` follow-ups (notes 8583 & 8585).

Primary scope: [feature.md](feature.md). **Explicit non-goals:** zero schema/table/column/migration changes (`CurrentSchemaVersion` stays `37`), no Turso offline embedded-replica sync implementation (`architecture.md` ADR-005), no `E44` service/CLI/runner decomposition, and no edits to `tests/contracts/e43_interactions_test.go` (455 LOC).

## Research checklist

- [x] `scope_vocabulary` — Evidence: [feature.md](feature.md); [epic.md](../epic.md); [architecture.md](../architecture.md) ADR-004, ADR-005, §4.1; [uat-plan.md](../uat-plan.md) UAT-04
- [x] `affected_implementation_or_contract` — Evidence: `internal/db/{config,registry,pool,turso_driver,sqlite_dsn,db}.go`; `internal/dbinit/init.go`; `internal/cli/{db_helper,db_init}.go`; `internal/init/database.go`; `internal/runner/integration_test/env.go`; `internal/test/testdb.go`
- [x] `related_work` — Evidence: [E43-interaction-map.md](../E43-interaction-map.md) `I-02`; [E43-cross-epic-map.md](../E43-cross-epic-map.md) `X-15`; `tests/contracts/e43_interactions_test.go`; `tests/contracts/e43_f02_sqld_test.go`
- [x] `pattern_contract` — Evidence: `internal/db/pool.go:28-33`; `internal/db/sqlite_driver.go:21-49`; `internal/db/history_reconcile.go`; `internal/config/config_test.go:41,210-231`
- [x] `dependency_impact` — Evidence: `internal/config` imports `internal/db`; `internal/cli` imports `internal/dbinit` (`internal/cli/db_init.go:8`); `internal/viewer/server/server.go:181-189` delegates to `dbinit.Init`
- [x] `cross_boundary_risks` — Evidence: `internal/db/config.go:44`; `internal/dbinit/init.go:50-67,205`; `internal/runner/integration_test/env.go:114` (`funlen 56 > 50`); `internal/config/config_test.go` (1,305 LOC)
- [x] `alternatives` — Evidence: `sqlDBProvider` interface vs concrete `*db.TursoDriver`; `internal/dbinit/config_loader.go` vs `internal/db` (blocked by `internal/config -> internal/db` cycle)

## Capability map

| Capability | Decision | Evidence and relationship |
|---|---|---|
| `E43-F01` decomposed `internal/db/` entry points (`InitImmediateDB`, `SQLiteImmediateDSN`, `ApplySchemaIfNeeded`, `ApplySchemaAndMigrations`, `configureConnectionPool`, `CurrentSchemaVersion = 37`) | REUSE | Already delivered in `E43-F01` (`bc4b1212`). `E43-F03` consumes these APIs (`I-02`) without modifying Schema v37 DDL or migration logic. |
| `E43-F01`/`E43-F02` already-v37 `BackfillTaskHistoryToEntityHistory` reconciliation | REUSE | Already wired in `ApplySchemaIfNeeded` (`schemaHealthQuery` `unmigrated_task_history` arm) and `ApplySchemaAndMigrations`; proven on `sqld 0.24.32` in `tests/contracts/e43_f02_sqld_test.go`. `E43-F03` preserves both seams across initialization unification. |
| Shared `.sharkconfig.json` DB config loader | CREATE | New `internal/dbinit/config_loader.go` backing both `internal/dbinit/init.go` and `internal/cli/db_helper.go`. |
| Backend registry `"local"` alias & `DetectBackend` unification | EXTEND | `internal/db/registry.go` (`RegisterDefaultDrivers()`, `"local"` -> `NewSQLiteDriver`) and `internal/db/config.go` (`DetectBackendFromURL` delegates to `DetectBackend`). |
| `EmbeddedReplica` fast-fail & `dbinit.Init` validation gate | EXTEND | `internal/db/config.go:34-46` and `internal/dbinit/init.go:50-67`. |
| `TursoDriver` bounded pool & `sqlDBProvider` cleanup hook | EXTEND | `internal/db/pool.go`, `internal/db/turso_driver.go:23-36`, `internal/dbinit/init.go:205`. |
| Remaining non-test `db.InitDB` caller migration & `TD-289` follow-ups | EXTEND | `internal/init/database.go:39`, `internal/runner/integration_test/env.go:145,205`, `internal/test/testdb.go:114,135`, `internal/db/sqlite_dsn.go`, `internal/db/sqlite_dsn_test.go`. |

## Findings

### 1. Import-cycle constraint & exact caller error-policy difference
- `internal/config` imports `internal/db` (`config.Config.Database *db.DatabaseConfig`, `internal/config/config_test.go:9`), so placing a config-manager-based loader in `internal/db` would create a cycle (`internal/db -> internal/config -> internal/db`).
- `internal/cli` already imports `internal/dbinit` (`internal/cli/db_init.go:8`). Therefore the shared `.sharkconfig.json` loader belongs in `internal/dbinit/config_loader.go`, reused directly by `internal/cli/db_helper.go`.
- **Exact caller error policies:**
  - `dbinit.Init` (`internal/dbinit/init.go:107-116`): when `mgr.Load()` fails (`FallbackOnLoadError: true`), falls back to `db.DatabaseConfig{Backend: "sqlite", URL: filepath.Join(defaultDir, "shark-tasks.db")}`.
  - `cli.GetDatabaseConfig` (`internal/cli/db_helper.go:15-24`, guarded by `TestInitializeDatabase_MissingConfig` at `db_helper_test.go:126`): returns `fmt.Errorf("failed to load config: %w", err)` when `mgr.Load()` fails (`FallbackOnLoadError: false`), while still falling back to local SQLite when `cfg.RawData == nil` or the `"database"` key is absent.
- `ResolveTursoURL(dbConfig)` (token resolution from `AuthTokenFile` via `db.LoadAuthToken` or `TURSO_AUTH_TOKEN` via `db.BuildTursoConnectionString`) can be shared cleanly from `internal/dbinit` (or `internal/db/turso_driver.go`) so both `initTurso` and `cli.InitializeDatabaseFromConfig` use one helper.

### 2. Backend registry & URL-detection mismatch
- `internal/db/registry.go:108-114` registers only `"sqlite"` and `"turso"`. Calling `db.NewDatabase(db.DatabaseConfig{Backend: "local", URL: "..."})` fails even though `config.go:50` and `dbinit/init.go:57` accept `"local"`.
- `internal/db/registry.go:50` (`DetectBackend`) returns `"sqlite"` for file paths, while `internal/db/config.go:75` (`DetectBackendFromURL`) returns `"local"` (asserted by `TestDetectBackendFromURL` at `internal/config/config_test.go:210-231`).
- `internal/config/config_test.go` is `1,305` LOC (`0` `funlen`/`gocyclo` issues). Per `make check-file-length`, `TestDetectBackendFromURL` must be updated **in place** without increasing line count.
- Exposing `RegisterDefaultDrivers()` (called by `init()`) lets tests restore defaults deterministically after `ResetRegistry()`.

### 3. `EmbeddedReplica` & `dbinit.Init` validation bypass
- `internal/db/config.go:34-70`: `Validate()` does not inspect `dc.EmbeddedReplica` and returns `nil` early at `:44` whenever `dc.Backend == ""`. Placing `if dc.EmbeddedReplica { return fmt.Errorf("embedded_replica is not supported") }` immediately after `if dc == nil` (before `if dc.URL == ""` and before `if dc.Backend == ""`) fails fast for every backend value including `""`.
- `TestDatabaseConfig_Marshaling` (`internal/config/config_test.go:41`) keeps JSON round-trip visibility of `embedded_replica: true`, so the struct field stays (`architecture.md` ADR-005).
- `internal/dbinit/init.go:50-67`: `dbinit.Init` skips `dbConfig.Validate()` before `switch dbConfig.Backend`, allowing `embedded_replica: true` (or invalid URLs) on `"sqlite"`/`"local"`/`""` paths to bypass validation. Calling `dbConfig.Validate()` after `if opts.DBPath != ""` and before `switch dbConfig.Backend` closes all bypasses (`opts.DBPath` unset, `opts.DBPath` set, and `backend: ""`).

### 4. `TursoDriver` pool bounds & `initTurso` fake-driver cleanup seam
- `internal/db/turso_driver.go:23-36` opens `sql.Open("libsql", dsn)` with no pool settings (unbounded connections, no lifetime recycling).
- `internal/db/pool.go:28-33` already centralizes SQLite pool tuning (`configureConnectionPool`). Adding `configureTursoConnectionPool(db)` in `internal/db/pool.go` with documented constants (`TursoMaxOpenConns = 10`, `TursoMaxIdleConns = 5`, `TursoConnMaxLifetime = 5 * time.Minute`, `TursoConnMaxIdleTime = 1 * time.Minute`) keeps pool policy in one file and bounds HTTP/remote libSQL connections cleanly.
- `internal/dbinit/init.go:205` type-asserts `database.(*db.TursoDriver)`, preventing unit tests from registering a fake `"turso"` driver to prove `database.Close()` runs on post-`InitDatabase` failure. Replacing that concrete assertion with `type sqlDBProvider interface { GetSQLDB() (*sql.DB, error) }` preserves `*db.TursoDriver` behavior and allows deterministic `Close()` assertions across non-provider, `GetSQLDB()` error, and `applyTursoSchema` error paths.

### 5. Remaining non-test `db.InitDB` callers & `funlen` trap
- Verified via `grep -rn '\bInitDB(' internal/ cmd/ --exclude='*_test.go'`: only two non-test callers remain outside `internal/db/db.go:46`:
  1. `internal/init/database.go:39`
  2. `internal/runner/integration_test/env.go:145,205`
- `internal/runner/integration_test/env.go:114` (`NewEnv`) currently has `funlen = 56 > 50` under `.golangci-limits.yml --whole-files`. Editing `env.go` requires extracting `defaultEnvDispatchers()` (shared between `NewEnv` and `NewZeroConfigEnv`) so every function in `env.go` stays `<= 50` lines.

### 6. `TD-289` deferred follow-ups (notes 8583 & 8585)
- `internal/test/testdb.go:114,135`: uses `strings.Contains(err.Error(), "FOREIGN KEY constraint failed")`. `modernc.org/sqlite` exposes `*sqlite.Error` with `Code() int`, and `modernc.org/sqlite/lib` defines `SQLITE_CONSTRAINT_FOREIGNKEY = 787`. Replace string matching with `errors.As(err, &sqliteErr)` checking `sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY`.
- `internal/db/sqlite_dsn.go:12-18,75-89,99-103`:
  - Align `SQLiteImmediateDSN` doc comment with `_foreign_keys`, `_pragma=foreign_keys`, and `foreign_keys` cross-marking; document deferred write transactions as unsupported in `sqlite_dsn.go`, `db.go`, and `internal/db/README.md`.
  - In `recordDSNToken`, cross-mark `_foreign_keys` and `_pragma=foreign_keys` (when `key == "_foreign_keys"`, mark `seenPragmas["foreign_keys"] = true`; when `key == "_pragma"` and `name == "foreign_keys"`, mark `seenKeys["_foreign_keys"] = true`).
- `internal/db/sqlite_dsn_test.go`:
  - Add table cases for `%`-encoded `_pragma`, `=` and space pragma delimiters, uppercase `FILE:` URI with `#fragment`, and `foreign_keys` overrides in both directions (`_foreign_keys=off` does not append `_pragma=foreign_keys(1)`, `_pragma=foreign_keys(0)` does not append `_foreign_keys=on`), plus a live connection check asserting `PRAGMA foreign_keys == 0` when overridden.
  - Rename `TestInitImmediateDB_SettingsAndSchemaVersion36` (`:36`) to `TestInitImmediateDB_SettingsAndSchemaVersion37`.
  - Replace `db.InitDB(dbPath)` at `:86` in `counterfactual_deferred_InitDB_allows_concurrent_BeginTx_before_write` with an explicit `sql.Open("sqlite", SQLiteImmediateDSN(dbPath+"?_txlock=deferred"))` + `configureConnectionPool` + `configureSQLite` + `ApplySchemaIfNeeded`, and fix the inaccurate line-100 rollback comment (`// test cleanup; no-op after Close`).

### 7. `I-02` warm-reopen verification seam
- `internal/cli/db_init.go:37-41` and `internal/viewer/server/server.go:181-189` both delegate to `dbinit.Init`, which runs `InitImmediateDB` (local SQLite) or `applyTursoSchema` (`ApplySchemaIfNeeded` when `skip_migrations: true`; `ApplySchemaAndMigrations` when `skip_migrations: false`).
- `internal/cli/db_helper.go:87-123` (`InitializeDatabaseFromConfig`) only calls `db.InitDatabase` (connect + ping, no schema application), so `I-02` warm-reopen query budget (`>= 1` `schema_version` query observed, `<= 2` schema/health queries inside `ApplySchemaIfNeeded`, `0` DDL) must be proven via **ordinary `dbinit.Init`**, with `cli.InitializeDatabaseFromConfig` tested separately for config-loader / `"local"` backend equivalence.
- Against live ephemeral `sqld 0.24.32`, an `httptest.NewServer` reverse proxy in front of `sqld` can count exact SQL statements executed on `/v2/pipeline` (or `/`) during warm `dbinit.Init` (`skip_migrations: true`) without modifying `TursoDriver` or `sqld`.

## Decisions

1. **Complexity tier: `complex` (`rigor: complex`).** Coordinates `internal/db`, `internal/dbinit`, `internal/cli`, `internal/init`, `internal/runner/integration_test`, `internal/test`, and live `sqld 0.24.32` reverse-proxy warm-reopen verification (`I-02` / `UAT-04`).
2. **Shared config loader placement — `internal/dbinit/config_loader.go` (chosen) vs. `internal/db`:** Avoids `internal/db -> internal/config -> internal/db` import cycle while letting `internal/cli/db_helper.go` reuse the loader directly with explicit `FallbackOnLoadError bool`.
3. **Backend detection canonicalization — `DetectBackendFromURL` delegates to `DetectBackend` returning `"sqlite"` (chosen) vs. returning `"local"`:** Matches `architecture.md` ADR-004 & §4.1; `"local"` is registered as an alias in `internal/db/registry.go` and accepted everywhere `"sqlite"` is accepted. `TestDetectBackendFromURL` in `internal/config/config_test.go` is updated in place without growing the 1,305-LOC file.
4. **`initTurso` fake-driver seam — `sqlDBProvider` interface (chosen) vs. concrete `*db.TursoDriver`:** Enables deterministic unit testing of post-`InitDatabase` `Close()` across non-provider, `GetSQLDB()` error, and `applyTursoSchema` error paths without changing production `*db.TursoDriver` behavior.
5. **`TursoDriver` pool limits:** `TursoMaxOpenConns = 10`, `TursoMaxIdleConns = 5`, `TursoConnMaxLifetime = 5 * time.Minute`, `TursoConnMaxIdleTime = 1 * time.Minute` centralized in `internal/db/pool.go`.
6. **Deferred SQLite write transactions:** Documented as unsupported across `sqlite_dsn.go`, `db.go`, and `internal/db/README.md`; the counterfactual test in `sqlite_dsn_test.go` switches from `db.InitDB` to explicit `SQLiteImmediateDSN(dbPath + "?_txlock=deferred")`.
7. **`TD-292` `L1`/`L2` scope decision:** Keep `TD-292` `L1` (concurrent v37 cutover retry) and `L2` (`migration_v37_claims.go` 19-char fallback) tracked in `TD-292` outside `E43-F03` so `E43-F03` touches zero migration/reconciliation code beyond preserving the existing seams.

## Sources

- `docs/plan/E43-persistence-schema-v37-modernization/E43-F03-unified-db-init-backend-registry-immediate-dsn-har/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/epic.md`
- `docs/plan/E43-persistence-schema-v37-modernization/architecture.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-interaction-map.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-cross-epic-map.md`
- `docs/plan/E43-persistence-schema-v37-modernization/uat-plan.md`
- `internal/db/{config,registry,pool,turso_driver,sqlite_dsn,sqlite_dsn_test,db,sqlite_driver}.go`
- `internal/dbinit/{init,init_test}.go`
- `internal/cli/{db_helper,db_helper_test,db_init}.go`
- `internal/config/config_test.go`
- `internal/init/database.go`
- `internal/runner/integration_test/env.go`
- `internal/test/testdb.go`
- `tests/contracts/e43_interactions_test.go`
- `tests/contracts/e43_f02_sqld_test.go`
