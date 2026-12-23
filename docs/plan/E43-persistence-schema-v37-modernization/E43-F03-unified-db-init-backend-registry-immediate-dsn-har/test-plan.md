---
feature_key: E43-F03
epic_key: E43
title: Unified DB Init, Backend Registry & Immediate DSN Hardening — Test Plan
status: APPROVED
last_updated: 2026-12-22
---

# Test Plan: E43-F03 — Unified DB Init, Backend Registry & Immediate DSN Hardening

**Feature PRD / Description:** [feature.md](feature.md)
**Feature Spec:** [spec.md](spec.md)
**Research Report:** [research-report.md](research-report.md)
**Epic UAT Plan:** [uat-plan.md](../uat-plan.md) (UAT-04)

> **Product critical-path guard (advisory):**
> - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
> - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
> - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
> - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Spec Drift Analysis
No drift between [epic.md](../epic.md) (§2 #3–#4, §6 #4), [uat-plan.md](../uat-plan.md) (UAT-04), [architecture.md](../architecture.md) (ADR-004, ADR-005, §4.1), [feature.md](feature.md), and [spec.md](spec.md).

## Traceability Matrix

| Requirement / NFR / AC | Covered By | Owner Task | Notes |
|---|---|---|---|
| `REQ-F-001` / `AC-01` (shared loader + `ResolveTursoURL`) | `TC-F03-001`, `TC-F03-002`, `TC-F03-003` | `T-E43-F03-002` | `FallbackOnLoadError` true/false, env expansion, missing `database` key uses `filepath.Dir(configPath)`, invalid format, `auth_token_file` & `TURSO_AUTH_TOKEN` |
| `REQ-F-002` / `AC-02` (`"local"` registry + `DetectBackendFromURL`) | `TC-F03-004`, `TC-F03-005` | `T-E43-F03-001` | `NewDatabase` `"local"`, `RegisterDefaultDrivers`, in-place `TestDetectBackendFromURL` |
| `REQ-F-003` / `AC-03` (`EmbeddedReplica` + `dbinit.Init` validation gate) | `TC-F03-006`, `TC-F03-007` | `T-E43-F03-001` (`006`), `T-E43-F03-002` (`007`) | `Validate()` across `"local"`, `"sqlite"`, `"turso"`, `""` (incl. empty URL) + `dbinit.Init` with `DBPath` unset, set, and `backend: ""` |
| `REQ-F-004` / `AC-04` (`TursoDriver` bounded pool + error redaction) | `TC-F03-008`, `TC-F03-017` | `T-E43-F03-001`, `T-E43-F03-002`, `T-E43-F03-004` (`008` single owner) | `TestSQLD_TC002_I02_F03TursoWarmReopenAndReconcile` runs real query before asserting `MaxOpenConnections == 10`; other 3 constants checked via unit test; shared `internal/db/redact.go` covers `Validate()`, `Connect()`, `InitDatabase()`, and `initLocal()` |
| `REQ-F-007.6` / `AC-04` (`initTurso` post-`InitDatabase` `Close()`) | `TC-F03-009` | `T-E43-F03-002` | `internal/dbinit/init_turso_close_test.go` fake `"turso"` driver via `sqlDBProvider` |
| `REQ-F-005` / `AC-05` (`I-02` warm reopen, dual-mode Turso reconcile, CLI equivalence) | `TC-F03-010`, `TC-F03-011`, `TC-F03-012` | `T-E43-F03-004` (seam from `T-E43-F03-003`) | Ordinary `dbinit.Init` via `SetImmediateDBOpenerForTesting` (SQLite) & HTTP proxy (`sqld 0.24.32`); separate `cli.InitializeDatabaseFromConfig` `"local"` equivalence |
| `REQ-F-006` / `AC-06` (0 non-test `db.InitDB` callers + deferred tx docs) | `TC-F03-013` | `T-E43-F03-003` | `internal/runner/integration_test/env_immediate_dsn_test.go` contention probe for `NewEnv`/`NewZeroConfigEnv` + `internal/init/init_immediate_db_test.go` source check + repo grep |
| `REQ-F-007.1..5` / `AC-07` (`TD-289` `testdb.go` + `sqlite_dsn.go` + `sqlite_dsn_test.go`) | `TC-F03-014`, `TC-F03-015`, `TC-F03-016` | `T-E43-F03-003` | `*sqlite.Error` code `787`, `%`-encoded/delimiter/uppercase `FILE:`/`foreign_keys` cross-mark + both override directions opened via `sql.Open("sqlite", SQLiteImmediateDSN(...))`, v37 rename, `_txlock=deferred` counterfactual |
| `NFR-001` (warm-reopen `<= 2` queries, `0` DDL) | `TC-F03-010`, `TC-F03-011` | `T-E43-F03-004` | Verified on SQLite and live `sqld 0.24.32` |
| `NFR-002` (SQLite + live `sqld 0.24.32`, `0` skips) | `TC-F03-008`, `TC-F03-011` | `T-E43-F03-004` | Wired under `make test-sqld` (`TestSQLD_` prefix) |
| `NFR-003` (quality limits, file-length, `0` new `//nolint`) | Repo gate | All (`T-001`..`T-004`) | `make lint`, `make check-file-length`, `NewEnv` `funlen <= 50`, `config_test.go` `<= 1,305`, `init_test.go` `<= 406` |
| `NFR-004` (zero auth-token leakage in errors) | `TC-F03-017` | `T-E43-F03-001` (`redact.go`, `Validate`, `Connect`, `InitDatabase`) & `T-E43-F03-002` (`dbinit`, `initLocal`, `cli`) | Malformed URLs (`libsql://exa mple.io`, `libsql://h:bad`), `%`-encoded variants, wrong-scheme/wrong-backend URLs (`sqlite` + `libsql://h.example?authToken=SECRETTOK`, `turso` + `http://h.example?authToken=SECRETTOK`, `db.InitDatabase` with `turso` + `http://h?authToken=SECRETTOK`), and non-`libsql://` URLs passing `Validate()` (`sqlite` / `""` + `http://h.example?authToken=SECRETTOK`) |
| `NFR-005` (test isolation & stripped DB env) | All tests | All (`T-001`..`T-004`) | All 10 DB env vars unset, `SHELL=/bin/bash TMPDIR=/var/tmp`, temp dirs only |

## ISTQB & ISO 25010 Coverage Matrix

| AC | ISTQB Techniques | Functional | Perf | Compat | Reliability | Security | Maintainability | Portability |
|---|---|---|---|---|---|---|---|---|
| AC-01 | Decision Table, Equivalence Partitioning | ✅ `TC-F03-001..003` | N/A | ✅ missing-file policies preserved | ✅ invalid format errors | ✅ `TC-F03-017` | ✅ single shared loader | ✅ SQLite + Turso |
| AC-02 | Equivalence Partitioning | ✅ `TC-F03-004..005` | N/A | ✅ `"local"` & `"sqlite"` | ✅ unknown backend error | N/A | ✅ `config_test.go` non-growth | ✅ URL detection |
| AC-03 | Decision Table, BVA | ✅ `TC-F03-006..007` | N/A | ✅ JSON field retained | ✅ fail-fast before dial | N/A | ✅ single gate in `Init` | ✅ all backends |
| AC-04 | State Transition, Fault Injection | ✅ `TC-F03-008..009` | ✅ bounded pool | N/A | ✅ `Close()` leak-free | ✅ `TC-F03-017` | ✅ `sqlDBProvider` | ✅ live `sqld` |
| AC-05 | BVA, Counterfactual | ✅ `TC-F03-010..012` | ✅ `<= 2` warm queries | ✅ CLI/Viewer delegate | ✅ dual-mode reconcile | N/A | ✅ `e43_interactions_test.go` untouched | ✅ SQLite + `sqld` |
| AC-06 | Static Audit, State Transition | ✅ `TC-F03-013` | N/A | ✅ `InitImmediateDB` | ✅ immediate lock | N/A | ✅ `NewEnv` `funlen <= 50` | ✅ pure-Go SQLite |
| AC-07 | BVA, Equivalence Partitioning, Fault Injection | ✅ `TC-F03-014..016` | N/A | ✅ v37 test rename | ✅ typed FK error | N/A | ✅ `lint` & `check-file-length` | ✅ `%`-encoded URIs |

## Observability Design

| Behavior | Observable Output | Test Assertion |
|---|---|---|
| `EmbeddedReplica: true` rejection | Explicit error containing `"embedded_replica"` | `TC-F03-006`, `TC-F03-007` |
| Database URL / Turso error redaction | Non-nil error never contains raw `SECRETTOK` or `SECRET%20TOK`; URL-echoing paths (`RedactDatabaseURL`, `Validate()`, `Connect()` URL-parse errors, `initLocal()`, and `InitDatabase()` with a DSN-echoing fake driver) contain `[REDACTED]`, while non-echoing `SQLiteDriver.Connect` omits `SECRETTOK` without requiring `[REDACTED]` | `TC-F03-017` |
| `dbinit.Init` warm reopen query budget | Counting connector via `SetImmediateDBOpenerForTesting` (SQLite) & HTTP proxy counter (`sqld`) | `TC-F03-010`, `TC-F03-011` (`>= 1` `schema_version`, `<= 2` schema/health, `0` DDL) |
| `initTurso` post-`InitDatabase` failure | Fake driver `closeCount == 1` | `TC-F03-009` |
| `TursoDriver` pool settings | `sqlDB.Stats().MaxOpenConnections == 10` after live query | `TC-F03-008` |

## Cross-Feature (`I-02`) & Cross-Epic (`X-15`) Contract Tests

| ID | Producer | Consumer(s) | Gate Mode | Shape source | Contract test pointer |
|---|---|---|---|---|---|
| `I-02` | `E43-F01` | `E43-F03` | `live` | [architecture.md §4.1](../architecture.md#41-unified-config-loader-backend-registry-and-turso-pool) | `tests/contracts/e43_f03_init_test.go#TestTC002_I02_F03DBInitWarmReopenAndEquivalence`, `tests/contracts/e43_f03_sqld_test.go#TestSQLD_TC002_I02_F03TursoWarmReopenAndReconcile` (extend `E43-F01`'s `tests/contracts/e43_interactions_test.go#TestTC002_I02WarmFastPathAndPoolContract`, untouched at 455 LOC) |
| `X-15` | `E43` (`F01..F04`) | `E44` (`F01..F03`) | `contract-only` (staged) | `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2` | Producer UAT-04 (this test plan); consumer deferred under `X-15-E44-persistence-consumer-contract-coverage` (`docs/product/progress.md:67`) |

## Caller-Path Contracts & Counterfactuals (every AC & NFR guarded)

| TC | Production Entrypoint | Lowest Mock Seam | Forbidden Mocks | Counterfactual (must go RED if reverted) |
|---|---|---|---|---|
| `TC-F03-001` | `dbinit.LoadDatabaseConfig` (`FallbackOnLoadError: true`) & `dbinit.Init` | Real temp `.sharkconfig.json` | Do not mock config loader | Ignoring `FallbackOnLoadError: true` breaks `dbinit` missing-config default |
| `TC-F03-002` | `cli.GetDatabaseConfig` (`FallbackOnLoadError: false`) | Real temp `.sharkconfig.json` | Do not bypass `LoadDatabaseConfig` | Falling back on `mgr.Load()` error breaks `TestInitializeDatabase_MissingConfig` |
| `TC-F03-003` | `dbinit.ResolveTursoURL` (via `initTurso` & `cli.InitializeDatabaseFromConfig`) | Real temp token file + env var | Do not inline duplicate token logic | Dropping `AuthTokenFile` or `TURSO_AUTH_TOKEN` branch fails URL resolution assertion |
| `TC-F03-004` | `db.NewDatabase` (`Backend: "local"`) + `RegisterDefaultDrivers()` | Real driver registry | Do not skip `NewDatabase` | Removing `RegisterDriver("local", ...)` fails with `unknown database backend: local` |
| `TC-F03-005` | `db.DetectBackendFromURL` & `db.DetectBackend` | Direct call | None | Returning `"local"` instead of `"sqlite"` fails `TestDetectBackendFromURL` & parity check |
| `TC-F03-006` | `db.DatabaseConfig.Validate()` | Direct struct call | None | Moving `EmbeddedReplica` check below `if dc.Backend == ""` lets empty-backend config pass |
| `TC-F03-007` | `dbinit.Init` (`opts.DBPath` unset, set, and `backend: ""`) | Real temp `.sharkconfig.json` | Do not call `Validate()` directly in place of `Init` | Removing `dbConfig.Validate()` in `Init` allows `embedded_replica: true` on local/`DBPath` open |
| `TC-F03-008` | `TursoDriver.Connect` + real query (`SELECT 1`) | Ephemeral `sqld 0.24.32` | Do not `t.Skip`; do not rely on `Connect` alone | Removing `configureTursoConnectionPool(db)` leaves `MaxOpenConnections == 0` (unbounded) |
| `TC-F03-009` | `dbinit.initTurso` | Registered fake `"turso"` driver returning `sqlDBProvider` | Do not call `Close()` inside test | Removing `defer Close()` on error leaves `fake.closeCount == 0` on all 3 failure paths |
| `TC-F03-010` | Ordinary `dbinit.Init` (local SQLite) | Counting connector installed via `db.SetImmediateDBOpenerForTesting` over real file DB | Do not use `db.RegisterDriver` (local `Init` never calls registry); do not call `ApplySchemaIfNeeded` directly | Skipping `ApplySchemaIfNeeded` yields `0` `schema_version` queries; extra query yields `> 2` |
| `TC-F03-011` | Ordinary `dbinit.Init` (live `sqld 0.24.32`, `skip_migrations: false` & `true`) | HTTP reverse-proxy SQL counter in front of ephemeral `sqld` | Do not `t.Skip`; do not call `ApplySchema*` directly | Removing `unmigrated_task_history` arm leaves drift; extra warm query breaks `<= 2` |
| `TC-F03-012` | `cli.InitializeDatabaseFromConfig` (`backend: "local"`) | Real temp `.sharkconfig.json` | Do not mock registry | Removing `"local"` driver fails `InitializeDatabaseFromConfig` |
| `TC-F03-013` | `integration_test.NewEnv`, `NewZeroConfigEnv`, `internal/init/database.go` | Contention probe on open `Env.DB` (`env_immediate_dsn_test.go`) + automated source check (`init_immediate_db_test.go`) + repo grep | Do not claim lock probe works on `Initializer.createDatabase` (handle closed before return) | Reintroducing `db.InitDB` fails contention probe (`env.go`) and source check (`internal/init/database.go`) |
| `TC-F03-014` | `test.SeedTestData` FK error helper | Real `*sqlite.Error` (code `787`) & synthetic non-FK error containing `"FOREIGN KEY constraint failed"` | Do not match error string | Reverting to `strings.Contains` wrongly returns `true` for non-FK string-matching error |
| `TC-F03-015` | `db.SQLiteImmediateDSN` + `recordDSNToken` + `sql.Open("sqlite", ...)` | Real SQLite connection (NOT `InitImmediateDB`) | Do not test only `_foreign_keys=off` | Removing cross-marking duplicates `_foreign_keys`/`_pragma=foreign_keys` and leaves `PRAGMA foreign_keys == 1` on `_pragma=foreign_keys(0)` |
| `TC-F03-016` | `TestInitImmediateDB_SettingsAndSchemaVersion37` + `_txlock=deferred` probe | Real temp SQLite DBs | Do not call `InitDB` | Wrong schema version or missing `immediate` lock fails probe |
| `TC-F03-017` | `DatabaseConfig.Validate()`, `TursoDriver.Connect`, `db.InitDatabase`, `dbinit.Init` (incl. `initLocal`), `cli.InitializeDatabaseFromConfig` | Malformed URLs (`libsql://exa mple.io?authToken=SECRETTOK`, `libsql://h:bad?auth_token=SECRETTOK`), `%`-encoded variants (`auth%54oken=SECRETTOK`, `authToken=SECRET%20TOK`), wrong-scheme/wrong-backend URLs (`sqlite` + `libsql://h.example?authToken=SECRETTOK`, `turso` + `http://h.example?authToken=SECRETTOK`, `db.InitDatabase` with `turso` + `http://h?authToken=SECRETTOK`), and non-`libsql://` URLs passing `Validate()` (`sqlite` + `http://h.example?authToken=SECRETTOK` via `initLocal`, `""` + `http://h.example?authToken=SECRETTOK` via `InitDatabase`) | Do not bypass `Validate()`, `ResolveTursoURL`, `InitDatabase`, or `Connect` | Removing redaction in any of `DatabaseConfig.Validate()`, `TursoDriver.Connect`, `db.InitDatabase`, or `dbinit.initLocal` leaks `SECRETTOK` / `SECRET%20TOK` in returned error |
