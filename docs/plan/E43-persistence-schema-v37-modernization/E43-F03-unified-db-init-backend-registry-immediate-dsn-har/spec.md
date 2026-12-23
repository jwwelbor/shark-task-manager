---
feature_key: E43-F03
epic_key: E43
title: Unified DB Init, Backend Registry & Immediate DSN Hardening — Specification
status: proposed
last_updated: 2026-12-22
---

# E43-F03 Specification: Unified DB Init, Backend Registry & Immediate DSN Hardening

## Upstream Context & Critical-Path Guard

- **Business context & epic goals:** See [epic.md](../epic.md) §1–§2 (#3, #4) and §6 (#4). Do not restate here.
- **System architecture & ADRs:** See [architecture.md](../architecture.md) §1, §2 (ADR-004, ADR-005), and §4.1.
- **Research report & verified facts:** See [research-report.md](research-report.md) (Schema v2, `rigor: complex`).
- **Schema boundary:** **Zero new database tables, zero new columns, and zero new migrations.** `CurrentSchemaVersion` stays `37`. `task_history` remains unmodified for N-1 binary rollback.
- **Product critical-path guard (advisory — missing files do not block):**
  - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
  - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
  - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
  - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Requirements

Incremental over [epic.md](../epic.md) §2 #3–#4, §6 #4, and [uat-plan.md](../uat-plan.md) UAT-04.

### Functional Requirements

- **REQ-F-001 (Shared `.sharkconfig.json` DB config loader & Turso URL resolver):** Extract a single shared `.sharkconfig.json` database config loader in `internal/dbinit/config_loader.go` (`LoadDatabaseConfig(configPath, defaultDir string, opts LoadConfigOptions) (db.DatabaseConfig, error)` with `FallbackOnLoadError bool`) plus `ResolveTursoURL(dbConfig db.DatabaseConfig) (string, error)` (handling `AuthTokenFile` via `db.LoadAuthToken` and `TURSO_AUTH_TOKEN` via `db.BuildTursoConnectionString`), backing both `internal/dbinit/init.go` and `internal/cli/db_helper.go`. When `cfg.RawData == nil` or the `"database"` key is absent, `LoadDatabaseConfig` uses `filepath.Dir(configPath)` (intentional normalization matching `cli.GetDatabaseConfig`; no production caller passes distinct `projectRoot` and `filepath.Dir(configPath)`). Preserve caller missing-file policies per the closed policy table below.
- **REQ-F-002 (`"local"` driver registration & canonical URL detection):** Register `"local"` in `internal/db/registry.go` mapped to `NewSQLiteDriver`, expose `RegisterDefaultDrivers()` (invoked by `init()`), and have `DetectBackendFromURL` (`internal/db/config.go:75`) delegate directly to `DetectBackend` (`internal/db/registry.go:50`) returning `"turso"` for `libsql://` or `https://` and `"sqlite"` for file paths / empty string. Update `TestDetectBackendFromURL` (`internal/config/config_test.go:210-231`) in place without growing the 1,305-LOC file.
- **REQ-F-003 (`EmbeddedReplica` fast-fail & `dbinit.Init` validation gate):** Keep `EmbeddedReplica bool` (`json:"embedded_replica,omitempty"`) in `db.DatabaseConfig` for JSON visibility (`TestDatabaseConfig_Marshaling`). In `DatabaseConfig.Validate()` (`internal/db/config.go`), reject `dc.EmbeddedReplica == true` with a clear unsupported-feature error **immediately after `if dc == nil`** — before both `if dc.URL == ""` and `if dc.Backend == ""`. In `dbinit.Init` (`internal/dbinit/init.go`), invoke `dbConfig.Validate()` **after** the `if opts.DBPath != ""` override and **before** `switch dbConfig.Backend`, so ordinary startup cannot bypass validation for `opts.DBPath` unset, `opts.DBPath` set, or `backend: ""`.
- **REQ-F-004 (Bounded `TursoDriver` connection pool & token-redacted errors):** Add `configureTursoConnectionPool(db *sql.DB)` in `internal/db/pool.go` with documented constants (`TursoMaxOpenConns = 10`, `TursoMaxIdleConns = 5`, `TursoConnMaxLifetime = 5 * time.Minute`, `TursoConnMaxIdleTime = 1 * time.Minute`) and invoke it inside `TursoDriver.Connect` (`internal/db/turso_driver.go`) before `db.PingContext(ctx)`. Add a single shared redaction helper in `internal/db/redact.go` (`RedactDatabaseURL(raw string) string` and `RedactAuthTokenInError(err error) error`, replacing `authToken`/`auth_token` query values with `[REDACTED]` without relying solely on `url.Parse`, and preserving `errors.Is`/`errors.As` when unchanged while returning `errors.New(redacted)` when mutated so raw tokens cannot be unwrapped). Apply it across all four chokepoints: `DatabaseConfig.Validate()` (`internal/db/config.go:62,66`), `TursoDriver.Connect` (`sql.Open` and `PingContext` errors), `db.InitDatabase` (`Connect` and `Ping` errors, covering `Backend == ""` auto-detected to `"sqlite"`), and `dbinit.initLocal` (`internal/dbinit/init.go:169,173` formatting `dbPath`/errors).
- **REQ-F-005 (`I-02` warm-reopen fast-path, dual-mode Turso reconciliation, and separate CLI config-loader equivalence):**
  - Provide a minimal overridable opener seam in `internal/db/sqlite_dsn.go` (`SetImmediateDBOpenerForTesting(fn func(dsn string) (*sql.DB, error)) (restore func())`, defaulting to `sql.Open("sqlite", dsn)`) consumed by `InitImmediateDB` so `tests/contracts/e43_f03_init_test.go` can attach a counting connector mirroring `e43CountConnector` (`tests/contracts/e43_interactions_test.go:28-74`) to ordinary local `dbinit.Init`.
  - Ordinary `dbinit.Init` warm reopen of a healthy v37 database MUST invoke `ApplySchemaIfNeeded` (`>= 1` `schema_version` query observed), execute `<= 2` schema/health queries inside `ApplySchemaIfNeeded` (excluding `db.Ping()` and local SQLite connection PRAGMAs), and execute `0` DDL statements — verified on both local SQLite (via `SetImmediateDBOpenerForTesting`) and live ephemeral `sqld 0.24.32` (`skip_migrations: true`, via HTTP reverse-proxy SQL counter).
  - `applyTursoSchema` (`internal/dbinit/init.go`) MUST preserve already-v37 `BackfillTaskHistoryToEntityHistory` reconciliation in **both** `skip_migrations: false` (`ApplySchemaAndMigrations`) and `skip_migrations: true` (`ApplySchemaIfNeeded`) modes against live `sqld 0.24.32`.
  - Verify `cli.InitializeDatabaseFromConfig` (`backend: "local"`) separately as config-loader equivalence evidence (connect + ping only; no schema application), returning identical normalized `db.DatabaseConfig` values from the shared loader.
- **REQ-F-006 (Migrate remaining non-test `db.InitDB` callers & document deferred write tx unsupported):** Migrate `internal/init/database.go:39` and `internal/runner/integration_test/env.go:145,205` to `db.InitImmediateDB`, leaving **0** non-test production callers of `db.InitDB` outside `internal/db/db.go`. Extract `defaultEnvDispatchers()` in `internal/runner/integration_test/env.go` so `NewEnv` complies with `funlen <= 50`. Document deferred SQLite write transactions as unsupported in `internal/db/sqlite_dsn.go`, `internal/db/db.go`, and `internal/db/README.md`.
- **REQ-F-007 (`TD-289` follow-ups — notes 8583 & 8585):**
  1. `internal/test/testdb.go:114,135`: replace `strings.Contains(err.Error(), "FOREIGN KEY constraint failed")` with `errors.As(err, &sqliteErr)` against `*sqlite.Error` checking `sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY` (`787`).
  2. `internal/db/sqlite_dsn.go`: align `SQLiteImmediateDSN` doc comment with `_foreign_keys` / `_pragma=foreign_keys` preservation and cross-mark `_foreign_keys` and `_pragma=foreign_keys` inside `recordDSNToken` (both directions).
  3. `internal/db/sqlite_dsn_test.go`: add table tests for `%`-encoded `_pragma`, `=` and space pragma delimiters, uppercase `FILE:` URI with `#fragment`, and `foreign_keys` overrides in both directions (`_foreign_keys=off` AND `_pragma=foreign_keys(0)`), plus live `PRAGMA foreign_keys == 0` checks opened with `sql.Open("sqlite", SQLiteImmediateDSN(...))` (NOT `InitImmediateDB`, which forces `PRAGMA foreign_keys = ON`).
  4. `internal/db/sqlite_dsn_test.go`: rename `TestInitImmediateDB_SettingsAndSchemaVersion36` to `TestInitImmediateDB_SettingsAndSchemaVersion37`.
  5. `internal/db/sqlite_dsn_test.go:86-105`: replace `db.InitDB` in the counterfactual subtest with explicit `sql.Open("sqlite", SQLiteImmediateDSN(dbPath+"?_txlock=deferred"))` + `configureConnectionPool` + `configureSQLite` + `ApplySchemaIfNeeded` (no `InitDB` call), and fix the inaccurate line-100 rollback comment.
  6. `internal/dbinit/init.go` & `internal/dbinit/init_turso_close_test.go`: replace the concrete `database.(*db.TursoDriver)` assertion in `initTurso` with `type sqlDBProvider interface { GetSQLDB() (*sql.DB, error) }` and add deterministic post-`InitDatabase` fake-driver `Close()` tests covering: (a) driver does not implement `sqlDBProvider`, (b) `GetSQLDB()` returns error, and (c) `applyTursoSchema` fails on closed/errored `*sql.DB`.

#### Closed Caller-Policy Table: Shared Config Loader (`REQ-F-001`)

| Caller | `FallbackOnLoadError` | Unreadable/Malformed File (`mgr.Load()` error) | File Without `database` Key (incl. `os.IsNotExist` per `Manager.Load()`) | Invalid `database` Format |
|---|---|---|---|---|
| `dbinit.Init` (`internal/dbinit/init.go`) | `true` | Falls back to `{Backend: "sqlite", URL: filepath.Join(projectRoot, "shark-tasks.db")}`, `err == nil` | Falls back to local SQLite in `filepath.Dir(configPath)`, `err == nil` | Returns error |
| `cli.GetDatabaseConfig` (`internal/cli/db_helper.go`) | `false` | Returns wrapped `mgr.Load()` error | Falls back to local SQLite in `filepath.Dir(configPath)`, `err == nil` (note: `cli.InitializeDatabaseFromConfig` still errors if that directory does not exist when opening SQLite) | Returns error |

#### Closed Backend Detection & Registry Table (`REQ-F-002`)

| Input URL / `Backend` | `DetectBackend(url)` / `DetectBackendFromURL(url)` | `NewDatabase(cfg)` | `Validate()` (`EmbeddedReplica: false`) |
|---|---|---|---|
| `"local"` + file path | `"sqlite"` (for path) | `*SQLiteDriver` | Valid |
| `"sqlite"` + file path | `"sqlite"` (for path) | `*SQLiteDriver` | Valid |
| `""` + file path | `"sqlite"` | `*SQLiteDriver` | Valid |
| `"turso"` + `libsql://...` or `https://...` | `"turso"` | `*TursoDriver` | Valid |
| Any backend (incl. `""`) + `EmbeddedReplica: true` | n/a | n/a (fails in `Validate()`) | **Error** (unsupported) |
| `"postgres"` (or unknown) | n/a | Error (unknown backend) | Error (invalid backend) |

### Non-Functional Requirements

- **NFR-001 (Warm-reopen query budget):** `ApplySchemaIfNeeded` executes `<= 2` schema/health queries (`>= 1` `schema_version` query, `0` DDL) on healthy warm v37 reopen via ordinary `dbinit.Init` on both SQLite (via `SetImmediateDBOpenerForTesting`) and live `sqld 0.24.32` (`skip_migrations: true`).
- **NFR-002 (Dual-backend parity):** `I-02`, Turso reconciliation (`skip_migrations: false` and `true`), and `TursoDriver` pool checks execute live against both SQLite and ephemeral `sqld 0.24.32` with `0` `t.Skip` bypasses.
- **NFR-003 (Code quality & size caps):** Zero new `//nolint` pragmas; every changed/new production and test `.go` file obeys `make check-file-length BASELINE=e3337845a17942db4212cbcb17e2ef9f86061f71` (`<= 500` LOC for new/under-500 files; non-growth on existing `config_test.go` at `1,305` LOC and `init_test.go` at `406` LOC); `funlen <= 50` (incl. `NewEnv` in `env.go`); `gocyclo <= 10`; nesting `<= 4`.
- **NFR-004 (Security — zero auth-token leakage):** Never print, log, or include auth tokens (`authToken=...` / `auth_token=...` / raw secret substring, including `%`-encoded keys/values such as `auth%54oken=` or `SECRET%20TOK`) in errors returned by `DatabaseConfig.Validate()`, `TursoDriver.Connect`, `db.InitDatabase`, `dbinit.ResolveTursoURL`, `dbinit.Init`, or `cli.InitializeDatabaseFromConfig`. This covers malformed `libsql://` URLs that pass prefix validation (`libsql://exa mple.io`, `libsql://h:bad`), wrong-scheme/wrong-backend URLs rejected by `Validate()` (`turso` + `http://h.example?authToken=SECRETTOK`, `sqlite` + `libsql://h.example?authToken=SECRETTOK`, `db.InitDatabase` with `turso` + `http://h?authToken=SECRETTOK`), and non-`libsql://` URLs passing `Validate()` (`sqlite` / `""` + `http://h.example?authToken=SECRETTOK`).
- **NFR-005 (Test isolation):** All tests use `t.TempDir()`, `:memory:`, or ephemeral `sqld`, clearing all 10 DB env vars (`SHARK_DB_BACKEND`, `SHARK_DB_URL`, `SHARK_DB_AUTH_TOKEN`, `SHARK_AUTH_TOKEN_FILE`, `TURSO_DATABASE_URL`, `TURSO_AUTH_TOKEN`, `WW_SHARK_DB_BACKEND`, `WW_SHARK_DB_URL`, `WW_SHARK_AUTH_TOKEN_FILE`, `WW_SHARK_DB_AUTH_TOKEN`) and setting `SHELL=/bin/bash TMPDIR=/var/tmp`.

### Acceptance Criteria

- **AC-01 (Shared loader & Turso URL resolver — `REQ-F-001`, `NFR-004`):** `dbinit.Init` and `cli.GetDatabaseConfig` both call `dbinit.LoadDatabaseConfig` with identical normalized output for valid configs, `os.ExpandEnv` expansion, and missing `"database"` key (using `filepath.Dir(configPath)`); an unreadable/malformed config file (`mgr.Load()` error) returns an error in `cli.GetDatabaseConfig` (`FallbackOnLoadError: false`) and falls back in `dbinit.Init` (`FallbackOnLoadError: true`), while pre-existing `config.Manager.Load()` continues treating `os.IsNotExist` as empty config (and `cli.InitializeDatabaseFromConfig` still errors when opening a nonexistent directory). `ResolveTursoURL` resolves `auth_token_file` and `TURSO_AUTH_TOKEN` identically in both callers and never leaks tokens on error.
- **AC-02 (`"local"` registry & URL detection — `REQ-F-002`):** `db.NewDatabase(db.DatabaseConfig{Backend: "local", URL: path})` returns `*SQLiteDriver`; `DetectBackendFromURL` delegates to `DetectBackend` and returns `"sqlite"` for file paths / empty string and `"turso"` for `libsql://` / `https://`. `TestDetectBackendFromURL` passes in place with zero line growth in `internal/config/config_test.go`.
- **AC-03 (`EmbeddedReplica` & `dbinit.Init` validation gate — `REQ-F-003`):** `DatabaseConfig.Validate()` rejects `EmbeddedReplica: true` for `"local"`, `"sqlite"`, `"turso"`, and `""` (including empty `URL`). `dbinit.Init` rejects `EmbeddedReplica: true` with `opts.DBPath` unset, `opts.DBPath` set, and `backend: ""` before touching the DB or dialing.
- **AC-04 (`TursoDriver` pool, token redaction & `initTurso` `Close()` — `REQ-F-004`, `REQ-F-007.6`, `NFR-004`):**
  - `TursoDriver.Connect` configures `TursoMaxOpenConns = 10` (verified live on ephemeral `sqld 0.24.32` **after a real `SELECT 1` query** via `sqlDB.Stats().MaxOpenConnections == 10`) alongside `TursoMaxIdleConns = 5`, `TursoConnMaxLifetime = 5m`, `TursoConnMaxIdleTime = 1m` (verified via exported constants/unit check since `sql.DBStats` exposes only `MaxOpenConnections`).
  - Shared token redaction (`internal/db/redact.go`) ensures every tested error is non-nil and **never contains `SECRETTOK` or `SECRET%20TOK`** across `DatabaseConfig.Validate()`, `TursoDriver.Connect`, `db.InitDatabase`, `dbinit.Init`, and `cli.InitializeDatabaseFromConfig`. URL-echoing error paths (`RedactDatabaseURL`, `DatabaseConfig.Validate()`, `TursoDriver.Connect` URL-parse errors, `dbinit.initLocal`, and `db.InitDatabase` with a DSN-echoing fake driver) replace the token value with `[REDACTED]`; `db.InitDatabase` with `""` + `http://h.example?authToken=SECRETTOK` (`SQLiteDriver.Connect`, whose `modernc.org/sqlite` error does not echo the DSN) must return a non-nil error omitting `SECRETTOK` without requiring `[REDACTED]`. Covered inputs: malformed `libsql://` URLs (`libsql://exa mple.io?authToken=SECRETTOK`, `libsql://h:bad?auth_token=SECRETTOK`), `%`-encoded key/value variants (`auth%54oken=SECRETTOK`, `authToken=SECRET%20TOK`), wrong-scheme/wrong-backend URLs (`sqlite` + `libsql://h.example?authToken=SECRETTOK`, `turso` + `http://h.example?authToken=SECRETTOK`, `db.InitDatabase` with `turso` + `http://h?authToken=SECRETTOK`), and non-`libsql://` URLs passing `Validate()` (`sqlite` + `http://h.example?authToken=SECRETTOK` via `initLocal`, `""` + `http://h.example?authToken=SECRETTOK` via `InitDatabase`).
  - Fake-driver unit tests in `internal/dbinit/init_turso_close_test.go` prove `database.Close()` is invoked once on non-`sqlDBProvider`, `GetSQLDB()` error, and `applyTursoSchema` error paths.
- **AC-05 (`I-02` warm reopen, dual-mode reconciliation, and equivalence — `REQ-F-005`, `NFR-001`, `NFR-002`):**
  - Ordinary `dbinit.Init` warm reopen executes `>= 1` `schema_version` query, `<= 2` schema/health queries inside `ApplySchemaIfNeeded`, and `0` DDL on SQLite (counted connector installed via `SetImmediateDBOpenerForTesting`) and live `sqld 0.24.32` (`skip_migrations: true`, HTTP reverse-proxy SQL counter).
  - Already-v37 missing-history reconciliation still repairs to `0` unmatched rows and `0` duplicates on retry via `dbinit.Init` for both `skip_migrations: false` and `skip_migrations: true` on live `sqld 0.24.32`.
  - `cli.InitializeDatabaseFromConfig` succeeds identically for `backend: "local"` (separate config-loader equivalence evidence).
- **AC-06 (Zero non-test `db.InitDB` callers — `REQ-F-006`):** `internal/init/database.go:39` and `internal/runner/integration_test/env.go:145,205` call `db.InitImmediateDB`; `NewEnv` / `NewZeroConfigEnv` pass an immediate-lock contention probe (`env_immediate_dsn_test.go`); automated source check confirms `internal/init/database.go` calls `db.InitImmediateDB` (not `db.InitDB`) and zero non-test production callers of `db.InitDB` remain outside `internal/db/db.go`; deferred write tx documented as unsupported in `sqlite_dsn.go`, `db.go`, and `internal/db/README.md`.
- **AC-07 (`TD-289` follow-ups & gates — `REQ-F-007`, `NFR-001`..`005`):** `testdb.go` matches FK errors via `errors.As` `*sqlite.Error` `SQLITE_CONSTRAINT_FOREIGNKEY` (unit-tested for both FK error = `true` and non-FK error containing `"FOREIGN KEY constraint failed"` = `false`); `recordDSNToken` cross-marks `_foreign_keys` and `_pragma=foreign_keys` (table-tested incl. `%`-encoded, `=`/space delimiters, uppercase `FILE:` URI + `#fragment`, and live `PRAGMA foreign_keys == 0` for **both** `_foreign_keys=off` and `_pragma=foreign_keys(0)` opened with `sql.Open("sqlite", SQLiteImmediateDSN(...))`); `TestInitImmediateDB_SettingsAndSchemaVersion37` passes; `_txlock=deferred` counterfactual passes without calling `InitDB` and with corrected comment; `make fmt && go vet ./... && make lint && make check-file-length BASELINE=e3337845a17942db4212cbcb17e2ef9f86061f71 && make test && make test-sqld && make test-bench` all pass cleanly.

## Cross-feature interactions

- **Consumes**: `I-02` — Decomposed `internal/db/` Entry Points, Warm Fast-Path, Pool Helper, and Reconciliation Seams; producer feature: `E43-F01` — Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations; gate mode: `live` (`E43-F01` UAT R11 `APPROVED` at `bc4b1212`; `E43-F01`–`E43-F04` merge/ship together before E43 `integration_review`).
  - **Shape source**: [architecture.md#41-unified-config-loader-backend-registry-and-turso-pool](../architecture.md#41-unified-config-loader-backend-registry-and-turso-pool) (verbatim from `E43-interaction-map.md`).
  - **Contract tests**: `tests/contracts/e43_f03_init_test.go#TestTC002_I02_F03DBInitWarmReopenAndEquivalence` and `tests/contracts/e43_f03_sqld_test.go#TestSQLD_TC002_I02_F03TursoWarmReopenAndReconcile`. These extend `E43-F01`'s `tests/contracts/e43_interactions_test.go#TestTC002_I02WarmFastPathAndPoolContract` (which stays in place untouched at 455 LOC) to verify warm reopen through ordinary `dbinit.Init` on SQLite and live `sqld 0.24.32` plus separate `cli.InitializeDatabaseFromConfig` equivalence.

## Cross-epic integrations

- **Produces**: `X-15` — Supply the decomposed `internal/db/` + `internal/dbinit/` persistence layer, Schema v37 polymorphic integrity, `entity_history` consolidation, unified backend/config loader, bounded `TursoDriver` pooling, and `repoerr`-standardized repositories required before `E44` decomposes `SprintService`/`ViewerService`, removes raw SQL from `taskcreation/creator.go`, and cleans up CLI/runner paths.
  - **Consumer epic(s)/feature(s)**: `E44` — Core Service, CLI & Runner Decomposition; activation owners: `E44-F01` (CLI/server init & shared config loader), `E44-F02` (`SprintService` & `ViewerService` decomposition), `E44-F03` (`taskcreation` & legacy path retirement).
  - **Contract / shape source**: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2` (verbatim from `docs/product/cross-epic-integration-map.md` and `E43-cross-epic-map.md`).
  - **UX / CX handoff notes**: CX handoff is not applicable: this is an internal persistence/initialization refactor with no user-facing workflow copy changes. Operators receive equivalent CLI/JSON/HTTP contracts plus explicit fast-fail errors on `embedded_replica: true` and redacted connection errors.
  - **Staged-readiness (`contract-only`)**:
    - Gate mode: `contract-only` (cross-epic staged handoff; `E43` merges independently before `E44` executes).
    - Counterpart status (read live from Shark during E43 planning): `E44` `draft`; `E44-F01` `draft`, `E44-F02` `draft`, `E44-F03` `draft`.
    - Activation owners: `E44-F01`, `E44-F02`, `E44-F03`.
    - Closure key: `X-15-E44-persistence-consumer-contract-coverage` (logged in `docs/product/progress.md`).
    - Review basis: Producer artifacts (`E43` `epic.md`, `architecture.md`, `uat-plan.md` UAT-01–UAT-06) plus consumer declarations (`Consumes: X-15` in `E44-F01..F03` `feature.md`).
  - **Test coverage**: Producer: [uat-plan.md](../uat-plan.md) UAT-04 (and epic UAT-01–UAT-06); consumer: deferred to `E44-F01`, `E44-F02`, `E44-F03` test planning (`X-15-E44-persistence-consumer-contract-coverage` in `docs/product/progress.md`).

### Out of Scope

- Schema/table/column/migration changes (`CurrentSchemaVersion` stays `37`).
- Implementing Turso offline embedded-replica sync.
- Modifying `tests/contracts/e43_interactions_test.go` (455 LOC).
- `TD-292` `L1`/`L2` (deferred under `TD-292`).
- `E43-F04` (`worksession` median, co-located tests, `repoerr`) and `E44` service/CLI/runner decomposition.
