---
research_schema: 2
rigor: complex
categories:
  - data
  - backend
  - workflow_operations
  - documentation
related_work: true
---

# E43 Research Report: Persistence & Schema v37+ Modernization

## Scope

Assess Shark's SQLite/Turso persistence layer (`internal/db/`, `internal/dbinit/`, `internal/cli/db_helper.go`, `internal/init/database.go`, `internal/runner/integration_test/env.go`, `internal/test/testdb.go`), polymorphic schema triggers/views/migrations, `task_history` → `entity_history` consumers, and repository test/analytics/`repoerr` gaps to inform E43 design and decomposition. Primary scope: [epic.md](epic.md). Shared vocabulary: **Schema v37** (`CurrentSchemaVersion` target), **baseline DDL** (clean fresh-install schema without legacy tables), **versioned migration** (`version > current`), **polymorphic table** (table referencing entities via `(entity_type, entity_id)` or `(entity_type, entity_key)` without SQL FKs), **canonical `entity_type`** (`models.EntityType*` constants in `internal/models/entity_note.go:12-26`), **sprint `entity_type`** (the distinct `'change_card'` key used inside `sprint_assignments`), **immediate DSN** (`SQLiteImmediateDSN`), **N-1 rollback** (retaining `task_history` table during v37).

**Directory clarification (note 8589):** `internal/repository/searchindex/` and `internal/repository/progress/` do not exist as subdirectories. The actual packages are `internal/searchindex/` (`sql.go`, 205 LOC), `internal/progress/` (`calculator.go`, 101 LOC), `internal/repository/document/` (`repository.go`, 145 LOC), `internal/repository/worksession/` (`repository.go`, 615 LOC), and `internal/repository/search/`. Existing tests sit in parent `internal/repository/` (`document_repository_test.go`, `progress_calc_test.go`, `progress_performance_test.go`, `search_index_test.go`, `work_session_repository_test.go`).

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E43-persistence-schema-v37-modernization/epic.md; internal/models/entity_note.go; docs/brownfield-docs/specialized/database/sqlite-turso-schema.md
- [x] `affected_implementation_or_contract` — Evidence: internal/db/db.go; internal/db/migrate.go; internal/db/config.go; internal/db/registry.go; internal/db/sqlite_dsn.go; internal/db/sqlite_driver.go; internal/db/turso_driver.go; internal/dbinit/init.go; internal/cli/db_helper.go; internal/repository/sprint/analytics.go; internal/repository/worksession/repository.go
- [x] `related_work` — Evidence: docs/plan/E21-entity-polymorphism-and-duplication-reduction/research-report.md; docs/plan/E44-core-service-cli-runner-decomposition/epic.md; docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md; docs/plan/sprints/S006.md; docs/brownfield-docs/migration/component-order.md; docs/brownfield-docs/migration/validation-criteria.md; docs/brownfield-docs/technical-debt/summary.md
- [x] `pattern_contract` — Evidence: internal/repository/repoerr/errors.go; internal/db/db.go; internal/db/sqlite_dsn.go; internal/db/sqlite_dsn_test.go; internal/test/testdb.go; internal/dbinit/init_test.go; internal/config/config_test.go
- [x] `dependency_impact` — Evidence: internal/repository/task/history.go; internal/repository/task/dependency_block.go; internal/repository/task/dependency_unblock.go; internal/repository/task/repository_status.go; internal/repository/epic/repository_status.go; internal/repository/feature/repository_status.go; internal/repository/templateenrich/repository.go; internal/taskcreation/creator.go; internal/init/database.go; internal/runner/integration_test/env.go; internal/repository/advanceguard/repository.go; internal/services/sprint_service.go; internal/services/sprint_analytics_service.go
- [x] `cross_boundary_risks` — Evidence: internal/db/db.go; internal/db/registry.go; internal/db/turso_driver.go; internal/dbinit/init.go; internal/cli/db_helper.go; internal/repository/sprint/analytics.go; internal/repository/entityhistory/repository.go; docs/brownfield-docs/migration/validation-criteria.md
- [x] `alternatives` — Evidence: internal/db/db.go; internal/db/config.go; internal/db/registry.go; internal/db/sqlite_dsn.go; internal/repository/repoerr/errors.go; docs/brownfield-docs/migration/validation-criteria.md

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| Polymorphic entity schema & cascade triggers (from E21/E39) | EXTEND | `internal/db/db.go` already defines polymorphic tables (`entity_notes`, `entity_tags`, `entity_documents`, `entity_history`, `entity_relationships`, `entity_claims`, `work_sessions`, `advance_guard_consumptions`, `sprint_assignments`) and complete cascade triggers for `questions` (lines 1231-1280), partial triggers for `entity_notes`/`entity_tags` (7 types, missing `sprint` + `question` separate), and 4 triggers for `sprint_assignments` (missing `epic`, `feature`, `sprint`, `question`, `idea`). Extend trigger coverage for all applicable entity types and rebuild `change_cards` FKs (`db.go:3149-3151`) with `ON DELETE SET NULL`. |
| `entity_history` repository & consolidation (from E21) | EXTEND | `internal/repository/entityhistory/repository.go` already exists alongside deprecated `internal/repository/task/history.go`. Migrate remaining `task_history` readers/writers to `entity_history`, extend `sprint/analytics.go` to query `entity_history` across `task`/`bug`/`change_card`/`tech_debt`, and replace the coarse `existingCount > 0` guard in `migrateHistoryDataToPolymorphic` (`db.go:3743-3750`) with row-level idempotent backfill. Keep `task_history` table in v37 for N-1 rollback safety. |
| Schema version fast-path & migration runner | EXTEND | `ApplySchemaIfNeeded` (`db.go:498-524`) + single-query `schemaHealthQuery` (`db.go:540-553`) already achieve 2 queries on a warm up-to-date DB. Preserve this fast-path contract while decomposing `db.go` (5,379 LOC), `migrate.go` (1,493 LOC), and `migrate_slug_backfill.go` (628 LOC) into baseline Schema v37 DDL plus ordered versioned migrations (`version > current`). |
| Immediate-locking SQLite DSN & initializer (from TD-289) | REUSE | `SQLiteImmediateDSN` and `InitImmediateDB` (`internal/db/sqlite_dsn.go`) are already used by `SQLiteDriver.Connect` (`sqlite_driver.go:23`) and `dbinit.initLocal` (`dbinit/init.go:172`). Reuse them to retire the remaining non-test `db.InitDB` callers (`internal/init/database.go:39`, `internal/runner/integration_test/env.go:145,205`) and address TD-289 follow-ups (notes 8583/8585). |
| `viewer_task_relationships` key resolution | CONTRADICTS | `internal/db/db.go:1721,1730` checks `entity_type = 'change_card'`, contradicting both `models.EntityTypeChange = "change"` (`internal/models/entity_note.go:16`), `entityrel` (`cli/commands/link.go:131`), and Phase 4 migration (`internal/db/db.go:4116,4128,4140`), which all store `'change'` in `entity_relationships`. Reconcile in v37 by changing `'change_card'` → `'change'` and adding `'tech_debt'`, `'question'`, and `'idea'`. |
| Database backend config, URL detection & driver registry | CONTRADICTS | `DatabaseConfig.Validate()` (`internal/db/config.go:50`) and `dbinit.Init` (`internal/dbinit/init.go:57`) accept `"local"`, whereas `internal/db/registry.go:108-113` registers only `"sqlite"` and `"turso"`, causing `cli.InitializeDatabaseFromConfig` (`internal/cli/db_helper.go:87`) to fail on `"local"`. In addition, `db.DetectBackendFromURL` (`config.go:74`) returns `"local"` while `db.DetectBackend` (`registry.go:50`) returns `"sqlite"`. Reconcile onto one canonical helper and register `"local"` as an alias for SQLite. |
| Config loading (`dbinit` vs `cli/db_helper.go`) | EXTEND | `internal/dbinit/init.go:103-163` and `internal/cli/db_helper.go:15-84` duplicate `.sharkconfig.json` parsing (`os.ExpandEnv`, `database` map extraction) with one behavioral drift: `dbinit` swallows `mgr.Load()` errors and falls back to local SQLite (`init.go:108-114`), whereas `db_helper.go:22-24` returns the error. Consolidate into one shared loader (preserving explicit error policy per caller or contract). |
| `repoerr` error-mapping contract | REUSE | `internal/repository/repoerr/errors.go` already defines `ErrNotFound`, `ErrDatabaseFailure`, `ErrConditionalWriteConflict`, `ErrAmbiguousKey`, `IsNotFound`, `IsDatabaseFailure`, and `IsSQLiteUniqueViolation` (explicitly noting SQLite vs Turso driver error-type portability). Reuse directly across applicable non-adopting repository subpackages rather than inventing package-local sentinels like `tag.ErrTagNotFound` (`internal/repository/tag/tag_repository.go:33`). |
| `E44` / `E45` downstream boundaries | REUSE | `E44` (`docs/plan/E44-core-service-cli-runner-decomposition/epic.md`) depends on E43 for retiring `task_history` and god-file/service splits; `E45` depends on E44. E43 preserves all CLI/JSON/HTTP contracts and `make test-bench` (`X-06`–`X-14`), delivers `X-15` (`E43 → E44`), and re-verifies `X-16` (`E43-F02 → E19-F04`). |

## Findings

### 1. Polymorphic `entity_type` heterogeneity & cascade-delete matrix (verified)

Direct inspection of `internal/models/entity_note.go:12-26`, `internal/db/db.go`, `internal/repository/sprint/`, and `internal/repository/entityhistory/repository.go:304-306` proves a **split naming convention** for change cards:
- **`models.EntityTypeChange = "change"`** is stored in `entity_notes` (`db.go:1524,5230`), `entity_tags` (`db.go:4794,5355`), `entity_history` (`entityhistory/repository.go:304,306`), `entity_relationships` (Phase 4 migration `db.go:4116,4128,4140` + `entityrel` via `cli/commands/link.go:131`), `entity_documents` (`db.go:3775`), `entity_claims`, `work_sessions`, and `entity_search_fts` (`search/repository.go:42`).
- **`'change_card'`** is stored **only** in `sprint_assignments` (`sprint_service.go:745`, `repository_backlog.go:23,166,312,418`, `analytics.go:132,223`, trigger `db.go:4433`).
- **`viewer_task_relationships` (`db.go:1721,1730`)** mistakenly checks `'change_card'`, so change-card relationships currently resolve to `''` alongside the omitted `'tech_debt'`, `'question'`, and `'idea'` types.

**Current trigger coverage across the 9 entity types (`internal/db/db.go`):**

| Polymorphic table | Key column | Current `AFTER DELETE` triggers in `db.go` | Missing entity types (among applicable) |
|---|---|---|---|
| `entity_notes` | `entity_id` | 8 (`task`, `feature`, `epic`, `bug`, `change`, `idea`, `tech_debt`, `question`) | `sprint` (note: `models.Sprint` supports polymorphic notes per B030, `internal/models/entity.go:104`) |
| `entity_tags` | `entity_id` | 8 (`epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `question`) | `sprint` (if taggable; confirm during design) |
| `sprint_assignments` | `entity_id` | 4 (`task`, `bug`, `change_card`, `tech_debt`) | `epic`, `feature` (and confirm whether `sprint_assignments` can hold other types; `sprints` already cascades via FK) |
| `entity_relationships` | `from_/to_entity_id` | 1 (`question`, line 1249) | `epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `sprint` |
| `entity_documents` | `entity_id` | 1 (`question`, line 1243) | `epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `sprint` |
| `entity_history` | `entity_id` | 1 (`question`, line 1237) | `epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `sprint` |
| `entity_claims` | **`entity_key`** | 1 (`question`, line 1263) | `epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `sprint` |
| `work_sessions` | **`entity_key`** (+ nullable `task_id` FK CASCADE) | 1 (`question`, line 1269) | `epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `sprint` |
| `advance_guard_consumptions` | `entity_id` | 1 (`question`, line 1275) | `epic`, `feature`, `task`, `bug`, `change`, `tech_debt`, `sprint`, `idea` (table is generic via `internal/repository/advanceguard/repository.go`; no type filter restricts callers) |

**Table rebuild constraint:** `change_cards` FKs (`epic_id`, `feature_id`, `related_task_id` at `internal/db/db.go:3149-3151`) omit `ON DELETE`. Rebuilding `change_cards` with `ON DELETE SET NULL` requires dropping and recreating dependent views (`epic_display_data`, `feature_display_data`, `task_display_data`, `viewer_task_relationships`) inside the same transaction to satisfy SQLite `ALTER TABLE RENAME` view revalidation (note: `change_card_documents` is a compat view over `entity_documents`, not `change_cards`, so verify all views referencing `change_cards` in `sqlite_master` during migration authoring).

### 2. `task_history` → `entity_history` consolidation & silent backfill gap

Active non-test `task_history` references found across the repo:
- **Writers:** `internal/repository/task/history.go:46`, `repository_status.go:248`, `dependency_block.go:128,186`, `dependency_unblock.go:238`; `internal/repository/feature/repository_status.go:149`; `internal/repository/epic/repository_status.go:189`; `internal/taskcreation/creator.go:324`.
- **Readers:** `internal/repository/task/history.go:76,118,165,265,308,335`; `internal/repository/templateenrich/repository.go:29`; `internal/repository/sprint/analytics.go:294,364-369`.
- **Indirect/doc/audit refs:** `internal/init/database.go:70` (`databaseHasData` table list — should also check `entity_history`), `internal/cli/commands/migrate_statuses.go:112,250,298` (intentionally leaves audit history untouched), `internal/services/sprint_analytics_service.go:123`, `internal/cli/commands/task_note.go:19`, `internal/config/template/helpers_related.go:285`, `internal/services/task_repo_adapter.go:24`, `internal/services/entity_adapter.go:58`, `internal/services/entity_history_service.go:20`, `internal/services/entity_transition.go:126`.

**Two critical migration defects found:**
1. **Coarse re-run guard (`internal/db/db.go:3743-3750`):** `migrateHistoryDataToPolymorphic` aborts completely if `SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task'` is `> 0`. On any v36 DB that already received partial dual writes to `entity_history`, missing `task_history` rows would never be backfilled. Schema v37 MUST use a row-level idempotent `INSERT INTO entity_history ... SELECT ... FROM task_history th WHERE NOT EXISTS (...)`.
2. **Sprint analytics `change_card` ↔ `'change'` join mismatch:** When `internal/repository/sprint/analytics.go` switches `GetCompletionEvents` and `GetCycleTimeByPhase` from `task_history` to `entity_history` to cover `task`, `bug`, `change_card`, and `tech_debt`, it MUST map `sa.entity_type = 'change_card'` → `eh.entity_type = 'change'` (using a `CASE` expression), otherwise `change_card` rows will return zero history events silently.

### 3. `internal/db/` decomposition & warm-path contract

- Current file sizes: `internal/db/db.go` (5,379 LOC), `internal/db/migrate.go` (1,493 LOC), `internal/db/migrate_slug_backfill.go` (628 LOC); test files `db_test.go` (1,794 LOC), `sprint_tables_migration_test.go` (1,411 LOC), `migration_polymorphic_test.go` (727 LOC), `migrate_test.go` (530 LOC).
- `runPreQuestionMigrations` spans `db.go:735-1151` (416 LOC, C=81). `createSchema()` still creates obsolete `task_notes` (`db.go:278`) and `task_relationships` (`db.go:309`) with 5 legacy indexes (`db.go:330-334`) that `runMigrations()` immediately renames or drops.
- `ApplySchemaAndMigrations` (`db.go:425-428`) temporarily uncaps `MaxOpenConns(0)` solely because legacy migrations call `tableExistsInDB(db, ...)` inside an open transaction. Passing `tx` (or `*dbconn.QueryExecutor`) removes this deadlock workaround in versioned migrations.
- `ApplySchemaIfNeeded` (`db.go:498-524`) runs exactly 2 queries on a warm up-to-date DB: `getSchemaVersion` + `schemaHealthQuery` (`db.go:540-553`). Note: `applyTursoSchema` (`internal/dbinit/init.go:225-236`) calls `ApplySchemaAndMigrations` directly when `skip_migrations` is `false` (default), bypassing the 2-query fast path on Turso unless the user explicitly opts into `skip_migrations: true`.
- `CurrentSchemaVersion = 36` (`db.go:492`); bumping to `37` requires updating `TestInitImmediateDB_SettingsAndSchemaVersion36` (`internal/db/sqlite_dsn_test.go:36`).

### 4. Backend registration, duplicate config, `TursoDriver`, and TD-289 follow-ups

- **Confirmed `"local"` bug:** `db.NewDatabase` (`internal/db/registry.go:31-45`) looks up `drivers["local"]` and fails because `init()` (`registry.go:108-113`) only registers `"sqlite"` and `"turso"`. `dbinit.Init` (`internal/dbinit/init.go:57`) avoids the bug via its own `switch`, while `cli.InitializeDatabaseFromConfig` (`internal/cli/db_helper.go:87`) hits `db.NewDatabase` and fails.
- **Duplicate URL detection:** `db.DetectBackendFromURL` (`config.go:74`) returns `"local"`, whereas `db.DetectBackend` (`registry.go:50`) returns `"sqlite"`.
- **Dead `EmbeddedReplica`:** Parsed in `db/config.go:24`, `dbinit/init.go:150-151`, `cli/db_helper.go:66-67`, and marshaled in `internal/config/config_test.go:41-43`, with zero driver implementation.
- **`TursoDriver` pool:** `internal/db/turso_driver.go:23-36` opens `sql.Open("libsql", dsn)` without calling `SetMaxOpenConns`, `SetMaxIdleConns`, or `SetConnMaxLifetime` (compare `SQLiteDriver`, which calls `configureConnectionPool`).
- **Remaining non-test `db.InitDB` callers:** `internal/init/database.go:39` and `internal/runner/integration_test/env.go:145,205` (no other non-test callers exist; `internal/init/database_test.go:38,106,172` and `sqlite_dsn_test.go:87` are test callers — note `sqlite_dsn_test.go:87` intentionally uses deferred `InitDB` as its counterfactual probe!).
- **Deferred-mode transactions:** Repo-wide grep for `txlock`, `SQLITE_BUSY_SNAPSHOT`, `BEGIN IMMEDIATE`, and `BEGIN DEFERRED` shows zero production callers opting into deferred transactions; only `SQLiteImmediateDSN` (`sqlite_dsn.go:14,16,37`) sets `_txlock=immediate`. Deferred mode is only exercised by the counterfactual test in `sqlite_dsn_test.go:85-106`.
- **TD-289 follow-ups (notes 8583 & 8585) verified:**
  - `internal/test/testdb.go:114,135`: `strings.Contains(err.Error(), "FOREIGN KEY constraint failed")` (local `modernc.org/sqlite` only — safe for `errors.As` against `*sqlite.Error`).
  - `internal/db/sqlite_dsn.go:12-17,75-90`: doc comment omits `_foreign_keys` from the preserved-overrides sentence, and `recordDSNToken` records `_foreign_keys` in `seenKeys` separately from `_pragma=foreign_keys` in `seenPragmas` (no cross-marking).
  - `internal/db/sqlite_dsn_test.go:14-34,100`: lacks cases for `%`-encoded `_pragma`, `=`/` ` pragma delimiters, uppercase `FILE:` URI, and `foreign_keys` overrides; line 100 comment reads `// no-op after close; test cleanup` even though `txA` is still open before `t.Cleanup` closes `dbA`.
  - `internal/dbinit/init_test.go`: has no test exercising the post-`InitDatabase` failure `Close()` defer in `initTurso` (`init.go:196-200`) with a fake registered driver.

### 5. `worksession` median, co-located tests, and `repoerr` audit (verified)

- **`internal/repository/worksession/repository.go` (615 LOC):** Hardcodes `MedianDuration = AverageDuration` at lines **396**, **502**, and **603**. `GetSessionAnalyticsByEpic` (line 416) and `GetSessionAnalyticsByFeature` (line 517) duplicate ~95 LOC of scan/aggregation logic; extracting a shared helper brings the file well below 500 LOC.
- **Missing local test files:** `internal/repository/document/` (0 tests, 145 LOC), `internal/repository/worksession/` (0 tests, 615 LOC), `internal/progress/` (0 tests, 101 LOC), `internal/searchindex/` (0 tests, 205 LOC).
- **11 non-`repoerr` repository subpackages classified:**

| Package | Evidence of domain/SQL error mapping | E43 action |
|---|---|---|
| `document` | `sql.ErrNoRows` → `fmt.Errorf("document not found...")` (`repository.go:73-74,99-100,125`) and string check `err.Error() != "document not found"` (line 30) | **Adopt `repoerr.ErrNotFound` / `IsNotFound`** |
| `entityrel` | `strings.Contains(err.Error(), "UNIQUE constraint failed")` (`repository.go:54`); `RowsAffected()==0` → `"not found"` (lines 95,122) | **Adopt `repoerr.IsSQLiteUniqueViolation` & `ErrNotFound`** |
| `note` | `sql.ErrNoRows` / `RowsAffected()==0` → `"entity note not found"` (`repository.go:76-77,124-130`) | **Adopt `repoerr.ErrNotFound`** |
| `tag` | Local `var ErrTagNotFound` (`tag_repository.go:33`) + UNIQUE constraint docs (`interfaces.go:21,25,29,38`) | **Adopt/wrap `repoerr.ErrNotFound` & `IsSQLiteUniqueViolation`** |
| `entityhistory` | `sql.ErrNoRows` check (`repository.go:198`) | **Adopt `repoerr` if missing-record semantics apply (or document raw `nil`/empty return)** |
| `planhierarchy` | `sql.ErrNoRows` check (`repository.go:85`) | **Adopt `repoerr.ErrNotFound` or document explicit contract** |
| `templateenrich` | `sql.ErrNoRows` checks (`repository.go:81,142,202`) — doc says returns zero-valued struct, not error | **Confirm read-only exemption / `ErrDatabaseFailure` wrapping** |
| `advanceguard` | Uses `RowsAffected()` only (`repository.go:54,104`); no not-found/unique sentinel | **Confirm whether conflict/not-found mapping applies** |
| `entitydoc`, `portfolio`, `search` | Zero `sql.ErrNoRows`, `"not found"`, or constraint checks found | **Document exemption or optional `ErrDatabaseFailure` wrapping** |

## Decisions

1. **Preserve both `entity_type` conventions inside v37 (do NOT rename `sprint_assignments.entity_type` in E43):** Keep `'change_card'` in `sprint_assignments` and `'change'` in all other polymorphic tables to avoid breaking `sprint_service.go` / `repository_backlog.go` and N-1 binary compatibility. Fix `viewer_task_relationships` to match `'change'` (plus add `'tech_debt'`, `'question'`, `'idea'`), and map `'change_card'` ↔ `'change'` explicitly in `sprint/analytics.go`.
2. **Use row-level idempotent backfill for `task_history` → `entity_history` and keep `task_history` in v37:** Do not reuse `migrateHistoryDataToPolymorphic`'s `existingCount > 0` skip guard. Retaining the `task_history` table guarantees N-1 binary rollback safety (`docs/brownfield-docs/migration/validation-criteria.md` §5); dropping it is tracked as a post-v37 N+1 follow-up.
3. **Architecture alternative — Baseline DDL + ordered versioned migrations (chosen) vs. incremental refactor of `runPreQuestionMigrations`:** Splitting into a clean Schema v37 baseline DDL (zero `task_notes`/`task_relationships` artifacts on fresh DBs) plus ordered versioned migrations (`version > current`) removes the C=81 hotspot, guarantees fresh-vs-upgrade `sqlite_master` parity, and eliminates the `MaxOpenConns(0)` deadlock hack. In-place refactoring of `runPreQuestionMigrations` would keep replaying 36 dead migrations and fail the fresh-baseline requirement.
4. **Architecture alternative — `EmbeddedReplica` explicit rejection vs. field removal:** Removing the struct field breaks existing JSON configs/tests (`internal/config/config_test.go:41-43`) silently (stdlib `encoding/json` ignores unknown fields unless `DisallowUnknownFields` is set). Rejecting `embedded_replica: true` in `DatabaseConfig.Validate()` with a clear error fails fast without silently ignoring user intent — recommend validating fast-fail unless design prefers strict removal with config warning.
5. **Deferred-mode transaction stance:** Because zero production code paths request deferred SQLite transactions, design should explicitly document deferred write transactions as unsupported (keep the counterfactual test in `sqlite_dsn_test.go:85-106` using explicit `_txlock=deferred` or local `InitDB` test helper rather than leaving non-test `db.InitDB` callers).
6. **Register `"local"` in `internal/db/registry.go` and unify backend detection:** Register `"local"` alongside `"sqlite"` pointing to `NewSQLiteDriver`, unify `DetectBackendFromURL` and `DetectBackend`, share one `.sharkconfig.json` DB-config loader across `internal/dbinit` and `internal/cli/db_helper.go`, and configure explicit bounded pool defaults on `TursoDriver.Connect`.
7. **Reuse `repoerr` selectively with documented read-only exemptions:** Standardize `document`, `entityrel`, `note`, and `tag` (plus `entityhistory`/`planhierarchy`/`advanceguard` where applicable) onto `repoerr`, and explicitly exempt pure read-only/join packages (`templateenrich`, `entitydoc`, `portfolio`, `search`) plus infrastructure (`dbconn`, `repoerr`, `repoutil`). Keep `repoerr.IsSQLiteUniqueViolation` string-matching for Turso portability; convert `internal/test/testdb.go:114,135` to `errors.As` against `*sqlite.Error`.
8. **Produce `E43-interaction-map.md` in Design phase:** Cross-feature handoffs span 4 natural feature slices (F01: Schema v37 baseline/triggers/FKs/views + versioned migration runner; F02: `task_history` → `entity_history` consolidation & multi-entity sprint analytics; F03: `dbinit`/`cli/db_helper`/registry/Turso pool/`InitImmediateDB`/TD-289 hardening; F04: `worksession` median split, co-located tests, and `repoerr` uniformity).

## Sources

- `docs/plan/E43-persistence-schema-v37-modernization/epic.md`
- `docs/plan/E21-entity-polymorphism-and-duplication-reduction/research-report.md`
- `docs/plan/E44-core-service-cli-runner-decomposition/epic.md`
- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md`
- `docs/plan/sprints/S006.md`
- `docs/brownfield-docs/specialized/database/sqlite-turso-schema.md`
- `docs/brownfield-docs/migration/component-order.md`
- `docs/brownfield-docs/migration/validation-criteria.md`
- `docs/brownfield-docs/technical-debt/summary.md`
- `internal/db/db.go`, `internal/db/migrate.go`, `internal/db/migrate_slug_backfill.go`, `internal/db/config.go`, `internal/db/registry.go`, `internal/db/sqlite_dsn.go`, `internal/db/sqlite_dsn_test.go`, `internal/db/sqlite_driver.go`, `internal/db/turso_driver.go`
- `internal/dbinit/init.go`, `internal/dbinit/init_test.go`, `internal/cli/db_helper.go`, `internal/config/config_test.go`
- `internal/init/database.go`, `internal/runner/integration_test/env.go`, `internal/test/testdb.go`
- `internal/models/entity.go`, `internal/models/entity_note.go`, `internal/models/change_card_test.go`
- `internal/repository/repoerr/errors.go`, `internal/repository/entityhistory/repository.go`, `internal/repository/entityrel/repository.go`, `internal/repository/entitydoc/repository.go`, `internal/repository/advanceguard/repository.go`, `internal/repository/document/repository.go`, `internal/repository/note/repository.go`, `internal/repository/tag/tag_repository.go`, `internal/repository/templateenrich/repository.go`, `internal/repository/planhierarchy/repository.go`, `internal/repository/worksession/repository.go`
- `internal/repository/task/history.go`, `internal/repository/task/repository_status.go`, `internal/repository/task/dependency_block.go`, `internal/repository/task/dependency_unblock.go`, `internal/repository/epic/repository_status.go`, `internal/repository/feature/repository_status.go`, `internal/taskcreation/creator.go`
- `internal/repository/sprint/analytics.go`, `internal/repository/sprint/repository_backlog.go`, `internal/services/sprint_service.go`, `internal/services/sprint_analytics_service.go`, `internal/cli/commands/migrate_statuses.go`, `internal/cli/commands/link.go`
- `internal/progress/calculator.go`, `internal/searchindex/sql.go`, `internal/repository/search/repository.go`
- `shark data get research/recipes.yaml` (universal research recipe v2)
- Shark notes on E43: 8535, 8583, 8585, 8588, 8589, 8590
