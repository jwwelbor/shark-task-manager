---
epic_key: E43
title: Persistence & Schema v37+ Modernization — Architecture
status: proposed
last_updated: 2026-12-22
---

# E43 Architecture: Persistence & Schema v37+ Modernization

## 1. Component Overview: What Changes and What Stays

E43 modernizes Shark's SQLite (`modernc.org/sqlite`) and Turso (`libsql-client-go`) persistence layer while keeping all CLI flags, JSON envelopes, HTTP response shapes, workflow YAML schemas, and `X-06`–`X-14` contracts unchanged.

```mermaid
flowchart TB
    CLI["CLI / cmd/server / shark init"] --> DBINIT["internal/dbinit + internal/cli/db_helper"]
    DBINIT --> CFG["Shared DB config loader + DatabaseConfig.Validate"]
    DBINIT --> REG["internal/db/registry ('local','sqlite','turso')"]
    REG --> SQLITE["SQLiteDriver (SQLiteImmediateDSN + pool)"]
    REG --> TURSO["TursoDriver (bounded pool + ApplySchemaIfNeeded)"]
    SQLITE --> SCHEMA["Baseline DDL v37 + Ordered Migrations"]
    TURSO --> SCHEMA
    SCHEMA --> TABLES["Core + Polymorphic Tables + Cascade Triggers + Views"]
    REPOS["Repositories (task/epic/feature/sprint/templateenrich)"] --> EH["entity_history (active)"]
    REPOS --> TH["task_history (retained read-only for N-1 rollback)"]
    REPOS --> REPOERR["internal/repository/repoerr"]
```

| Component | Status | Summary of Change |
|---|---|---|
| `internal/db/` (`db.go`, `migrate.go`, `migrate_slug_backfill.go`) | Changed | Split into baseline Schema v37 DDL, ordered versioned migrations (`version > current`), trigger/view definitions, and connection/pool helpers; each file <= 500 LOC, every function C <= 10. Retire `runPreQuestionMigrations` and stop creating `task_notes` / `task_relationships` on fresh installs. |
| `internal/db/config.go`, `internal/db/registry.go` | Changed | Register `"local"` as an alias for `NewSQLiteDriver`; unify `DetectBackendFromURL` and `DetectBackend`; reject `embedded_replica: true` in `DatabaseConfig.Validate()`. |
| `internal/db/turso_driver.go` | Changed | Apply bounded connection pool parameters during `Connect` using the shared pool helper pattern from `SQLiteDriver`. |
| `internal/db/sqlite_dsn.go`, `sqlite_dsn_test.go` | Changed | Align doc comment with `_foreign_keys`; cross-mark `_foreign_keys` and `_pragma=foreign_keys` in `recordDSNToken`; add table tests for `%`-encoded `_pragma`, `=`/space delimiters, uppercase `FILE:` URI, and `foreign_keys` overrides; rename v36 test for v37; fix line-100 rollback comment. |
| `internal/dbinit/init.go`, `internal/cli/db_helper.go` | Changed | Extract a single `.sharkconfig.json` database-config loader with explicit missing-config fallback policy per caller; add post-`InitDatabase` fake-driver `Close()` test in `internal/dbinit/init_test.go`. |
| `internal/init/database.go`, `internal/runner/integration_test/env.go` | Changed | Migrate remaining non-test `db.InitDB` callers to `db.InitImmediateDB`; include `entity_history` alongside `task_history` in `databaseHasData`. |
| `internal/test/testdb.go` | Changed | Replace string matching for FK errors with `errors.As` against `*sqlite.Error` (local SQLite only). |
| `internal/repository/{task,epic,feature,templateenrich,sprint}/`, `internal/taskcreation/creator.go` | Changed | Move active `task_history` writers/readers to `entity_history`; extend `sprint/analytics.go` to `task`, `bug`, `change_card`, and `tech_debt` with `'change_card'` to `'change'` mapping. |
| `internal/repository/worksession/repository.go` | Changed | Implement true statistical median across all 3 analytics methods; extract shared scan/aggregation helper so file is <= 500 LOC. |
| `internal/repository/{worksession,document}/`, `internal/{searchindex,progress}/` | Changed | Add co-located unit test suites without regressing parent-package tests. |
| `internal/repository/{document,entityrel,note,tag,entityhistory,planhierarchy}/` | Changed | Adopt `repoerr` sentinels/helpers consistently; document explicit read-only exemptions. |
| `internal/cli/commands/migrate_statuses.go` | Unchanged | Audit-immutability preserved (history rows remain untouched on status migration). |
| `internal/repository/repoerr/errors.go`, `internal/sharkdata/`, `internal/viewer/web/` | Unchanged | Reused as-is; service/CLI/SPA refactors stay in E44/E45. |

## 2. Key Technical Decisions (ADRs)

**ADR-001 — Clean Baseline DDL v37 + Ordered Versioned Migrations**
- **Status:** Accepted. **Context:** `db.go` (5,379 LOC) and `runPreQuestionMigrations` (416 LOC, C=81) replay 36 historical migrations, leave legacy tables on fresh DBs, and force `MaxOpenConns(0)` to avoid nested `tableExistsInDB` deadlocks.
- **Decision:** Separate fresh-install baseline Schema v37 DDL from an ordered slice of versioned migrations (`version > current`) that receive the active transaction/executor rather than querying `*sql.DB` directly. Keep `ApplySchemaIfNeeded` at <= 2 queries on a warm up-to-date DB (`getSchemaVersion` + single `schemaHealthQuery`).
- **Rationale:** Guarantees identical fresh-vs-upgrade `sqlite_master` objects, retires the C=81 hotspot, removes the `MaxOpenConns(0)` workaround, and meets Turso latency targets. Refactoring `runPreQuestionMigrations` in place would still replay dead history.

**ADR-002 — Preserve Both `entity_type` Conventions in Schema v37**
- **Status:** Accepted. **Context:** `models.EntityTypeChange = "change"` is stored across `entity_notes`, `entity_tags`, `entity_history`, `entity_relationships`, `entity_documents`, `entity_claims`, `work_sessions`, and FTS; `'change_card'` is stored exclusively in `sprint_assignments`. `viewer_task_relationships` mistakenly checks `'change_card'`.
- **Decision:** Keep `'change_card'` in `sprint_assignments` and `'change'` in all other polymorphic tables for v37. Fix `viewer_task_relationships` to check `'change'` (against `change_cards`) and add `'tech_debt'`, `'question'`, `'idea'`, and `'sprint'` so all 9 `models.ValidEntityTypes` resolve. Map `'change_card'` to `'change'` explicitly in `sprint/analytics.go`.
- **Rationale:** Avoids breaking `sprint_service.go`, `repository_backlog.go`, and N-1 binary compatibility while fixing the live view bug and enabling multi-entity sprint analytics.

**ADR-003 — Row-Level Idempotent `task_history` Backfill & N-1 Retention**
- **Status:** Accepted. **Context:** `migrateHistoryDataToPolymorphic` skips copying entirely when any `entity_history` task row already exists, risking lost rows on partially dual-written v36 DBs.
- **Decision:** Run a row-level idempotent backfill from `task_history` into `entity_history` matching on entity type, entity id, null-safe old/from status, new/to status, and timestamp. Switch all runtime writers/readers to `entity_history`, while retaining the `task_history` table in v37.
- **Rationale:** Eliminates silent data loss during upgrades and preserves N-1 binary rollback safety (`docs/brownfield-docs/migration/validation-criteria.md` §5). Dropping `task_history` moves to a post-v37 N+1 cleanup item.

**ADR-004 — Unified Backend Registry, Config Loader & Immediate-Locking SQLite**
- **Status:** Accepted. **Context:** `config.go`/`dbinit` accept `"local"` while `registry.go` rejects it; `DetectBackendFromURL` and `DetectBackend` disagree (`"local"` vs `"sqlite"`); `dbinit` and `cli/db_helper.go` duplicate config parsing; `TursoDriver` leaves pool unbounded; zero production callers use deferred SQLite transactions.
- **Decision:** Register `"local"` in `registry.go` mapped to `NewSQLiteDriver`; delegate `DetectBackendFromURL` to one canonical helper (normalizing `"local"`/`"sqlite"` in docs and validation); share one loader with an explicit `fallbackToDefault` option preserving caller error semantics; apply bounded pool defaults on `TursoDriver` (`MaxOpenConns`, `MaxIdleConns`, `ConnMaxLifetime`, `ConnMaxIdleTime`); migrate remaining non-test `db.InitDB` callers to `InitImmediateDB` and document deferred write transactions as unsupported.
- **Rationale:** Eliminates silent divergence and connection-pool leaks without changing existing CLI error behavior. The counterfactual test in `sqlite_dsn_test.go` retains coverage via an explicit `_txlock=deferred` DSN rather than a production `InitDB` caller.

**ADR-005 — Fail Fast on Unimplemented `EmbeddedReplica`**
- **Status:** Accepted. **Context:** `DatabaseConfig.EmbeddedReplica` has no driver implementation. Removing the struct field silently ignores `"embedded_replica": true` under Go's default JSON decoder.
- **Decision:** Keep the JSON field in `DatabaseConfig` for visibility and fail fast in `Validate()` whenever `EmbeddedReplica` is true with a clear unsupported-feature error — placing the check **before** the `if dc.Backend == ""` early return in `internal/db/config.go:42-46` so empty-backend configs cannot bypass it. Ensure ordinary initialization calls `dbConfig.Validate()` in `internal/dbinit/init.go:50-67` **after** the `opts.DBPath` override and **before** `switch dbConfig.Backend` (in addition to `db.InitDatabase` and `cli.InitializeDatabaseFromConfig`). Update `config_test.go` and initialization tests accordingly.
- **Rationale:** Non-material scope decision per `epic.md` §4; fails loudly instead of becoming a silent no-op. No Question (`Q###`) is needed.

**ADR-006 — Selective `repoerr` Standardization with Turso Portability**
- **Status:** Accepted. **Context:** Six repository subpackages map missing/duplicate errors ad hoc; four read-only/join packages carry no domain error mapping. `modernc/sqlite` and `libsql` expose different unexported error types.
- **Decision:** Standardize `document`, `entityrel`, `note`, and `tag` (plus `entityhistory`/`planhierarchy` missing-record returns) onto `repoerr.ErrNotFound` / `IsSQLiteUniqueViolation` / `ErrDatabaseFailure`. Keep `repoerr.IsSQLiteUniqueViolation` string-based for Turso portability; convert `internal/test/testdb.go` (SQLite-only) to `errors.As` against `*sqlite.Error`. Explicitly exempt `templateenrich`, `entitydoc`, `portfolio`, `search`, `advanceguard`, `dbconn`, `repoerr`, and `repoutil`.
- **Rationale:** Achieves uniform error contracts without inventing speculative wrappers on pure read/join packages or breaking Turso compatibility.

## 3. Data Model and Schema v37 Design

```mermaid
erDiagram
    EPICS ||--o{ FEATURES : contains
    FEATURES ||--o{ TASKS : contains
    EPICS ||--o{ CHANGE_CARDS : "ON DELETE SET NULL"
    FEATURES ||--o{ CHANGE_CARDS : "ON DELETE SET NULL"
    TASKS ||--o{ CHANGE_CARDS : "ON DELETE SET NULL"
    SPRINTS ||--o{ SPRINT_ASSIGNMENTS : "FK ON DELETE CASCADE"
    TASKS ||..o{ ENTITY_HISTORY : "entity_type='task', entity_id"
    BUGS ||..o{ ENTITY_HISTORY : "entity_type='bug', entity_id"
    CHANGE_CARDS ||..o{ ENTITY_HISTORY : "entity_type='change', entity_id"
    TECH_DEBTS ||..o{ ENTITY_HISTORY : "entity_type='tech_debt', entity_id"
    QUESTIONS ||..o{ ENTITY_CLAIMS : "entity_type, entity_key"
    QUESTIONS ||..o{ WORK_SESSIONS : "entity_type, entity_key"
```

### 3.1 Baseline DDL and Versioned Migration Contract

- **Fresh installs:** Create all active v37 tables, indexes, triggers, and views directly, omitting obsolete `task_notes`, `task_notes_backup`, and `task_relationships` tables and their 5 legacy indexes. Baseline DDL MUST create `task_history` (with `0` rows and identical DDL plus all three v36 indexes — `idx_task_history_task_id`, `idx_task_history_timestamp`, and partial index `idx_task_history_rejection_reason` on `task_history(rejection_reason) WHERE rejection_reason IS NOT NULL`, matching `migrateTaskHistoryRejectionReason` at `internal/db/db.go:2346` and `internal/db/db_test.go:203,251` — to upgraded v36) so fresh v37 and upgraded v36 `sqlite_master` inventories match identically and N-1 binary rollback remains safe.
- **Upgrades (current < 37):** Execute only registered migrations with `version > current` inside transactions, passing the transaction executor to every helper. Maintain `CurrentSchemaVersion = 37`.
- **Legacy v0–v36 compatibility:** Preserve upgrade support from v36 databases (and existing v16–v35 test fixtures) via compact, modular migration files (`<= 500` LOC each) without replaying steps already reflected by `schema_version`.
- **Warm fast path and full-schema reconciliation seam:** `ApplySchemaIfNeeded` executes at most 2 queries (`getSchemaVersion` + single `schemaHealthQuery`, which includes the shared `unmigrated_task_history` CTE arm from §3.3) when `version >= 37` and no structural or history drift is detected. `schemaHealthQuery` drops legacy `task_relationships` checks only after repair confirms absence, preserving drift detection for older DBs. When `ApplySchemaAndMigrations` is invoked directly (for example, default Turso startup with `skip_migrations: false` in `internal/dbinit/init.go:233-243`), it runs the same shared `BackfillTaskHistoryToEntityHistory` helper unconditionally after schema setup and versioned migrations (`version > current`), even when `version >= 37`.

### 3.2 Polymorphic Cascade Triggers, `change_cards` FKs, and View Parity

| Polymorphic Table | Match Column | Trigger Coverage in v37 |
|---|---|---|
| `entity_notes` | `entity_id` | All 9 entity types (`epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `question`, `sprint`) |
| `entity_tags` | `entity_id` | All 9 entity types (`epic`, `feature`, `task`, `bug`, `change`, `idea`, `tech_debt`, `question`, `sprint`) |
| `entity_documents` | `entity_id` | All 9 entity types |
| `entity_history` | `entity_id` | All 9 entity types |
| `entity_relationships` | `from_entity_id` / `to_entity_id` | All 9 entity types (both directions) |
| `entity_claims` | `entity_key` | All 9 entity types (key-based delete, matching `questions` pattern) |
| `work_sessions` | `entity_key` | All 9 entity types (key-based delete, alongside existing nullable `task_id` FK CASCADE) |
| `advance_guard_consumptions` | `entity_id` | All 9 entity types |
| `sprint_assignments` | `entity_id` | 8 non-sprint types (`epic`, `feature`, `task`, `bug`, `change_card`, `tech_debt`, `idea`, `question`); `sprints` cascades via SQL FK |

- **`change_cards` rebuild:** Inside one transaction, drop dependent views (`epic_display_data`, `feature_display_data`, `task_display_data`, `viewer_task_relationships` — plus verify `sqlite_master` for any view referencing `change_cards`), recreate `change_cards` with `ON DELETE SET NULL` on `epic_id`, `feature_id`, and `related_task_id`, copy all rows, swap via rename, recreate all indexes and `AFTER DELETE`/`AFTER UPDATE` triggers, and recreate all views.
- **`viewer_task_relationships` view:** Fix `'change_card'` to `'change'` (against `change_cards`) in both incoming and outgoing `CASE` branches, and add correlated key lookups for `'tech_debt'` (`tech_debts`), `'question'` (`questions`), `'idea'` (`ideas`), and `'sprint'` (`sprints`) so all 9 `models.ValidEntityTypes` (`task`, `feature`, `epic`, `bug`, `change`, `tech_debt`, `question`, `idea`, `sprint`) resolve. Existing JSON output shape (`direction`, `relationship_type`, `entity_type`, `entity_key`) and non-null empty array `[]` behavior are unchanged.
- **Fresh-vs-upgrade parity:** Trigger names follow a single deterministic naming pattern across both baseline DDL and migration v37 so `sqlite_master` diffs match exactly.

### 3.3 History Consolidation and Sprint Analytics Contract

- **Field mapping (`task_history` → `entity_history`):** `task_id` → `entity_id` with `entity_type = 'task'`; `old_status` → `from_status`; `new_status` → `to_status`; `agent` → `changed_by`; `notes` → `notes`; `COALESCE(forced, 0)` → `forced`; `rejection_reason` → `rejection_reason`; `timestamp` → `changed_at`.
- **Unified event-identity and parity rule (single shared `UnmatchedTaskHistoryQuery` CTE):** `E43-F01` defines and exports one canonical `WITH RECURSIVE` order-preserving 1-to-1 causal pairing CTE (`unmatched_task_history`) reused identically by (a) `schemaHealthQuery`'s `'unmigrated_task_history'` detector arm (treating SQLite/libSQL `"no such table: task_history|entity_history|tasks"` as `needsRepair = true` on partial-table fixtures while propagating transient/network errors), (b) `BackfillTaskHistoryToEntityHistory` (`WITH RECURSIVE ... INSERT INTO entity_history (...) SELECT ... FROM task_history th WHERE EXISTS (SELECT 1 FROM unmatched_th u WHERE u.th_id = th.id) ORDER BY th.id`), (c) `ApplySchemaAndMigrations`'s post-versioned-migrations reconciliation hook (`currentVersion >= 37`), and (d) the parity verification query (`SELECT COUNT(*) FROM unmatched_th` == `0` — generalizing `docs/brownfield-docs/migration/validation-criteria.md:61-67` for sub-second `dbconn.FormatTime` dual-writes without many-to-one collapse):
  - **Why metadata columns are NOT in the pairing key:** `TaskRepository.UpdateStatusIfCurrentTx` (`internal/repository/task/repository_status.go:79-89`) writes blank `agent`/`notes`/`rejection_reason`/`forced` to `task_history` while `EntityService` populates them on `entity_history`. Including metadata columns in the match key would falsely treat legitimate dual-writes as unmatched and double-insert them. `entity_history` stays at 10 columns (no new columns/tables; preserves `internal/db/migration_polymorphic_test.go:267` and `CurrentSchemaVersion = 37`).
  - **Exact 1-to-1 causal pairing semantics:** Partition `task_history` (`th_ord`) and `entity_history WHERE entity_type = 'task'` (`eh_ord`) by `(task_id, COALESCE(NULLIF(old_or_from_status, ''), ''), new_or_to_status)` ordered causally by `(datetime(ts), id)` (`datetime(...)` normalizes both `CURRENT_TIMESTAMP` and `dbconn.FormatTime` to UTC whole seconds so insertion order `id` is preserved within the same second even after backfill). Compute `LAST_VALUE(eh.to_status)` and `LAST_VALUE(eh.id)` over `PARTITION BY eh.entity_id ORDER BY datetime(eh.changed_at), eh.id ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING` (explicit frame required). Never `INNER JOIN tasks` (orphan `task_id` rows must remain visible). Walk `(th_rn, eh_rn)` monotonically **1-to-1** per partition so each `entity_history` row matches **at most one** `task_history` row:
    - Match iff `e.changed_at = t.timestamp` (exact backfilled/legacy match) **OR** (`0.0 <= (julianday(e.changed_at) - julianday(t.timestamp)) * 86400.0 <= 2.05` [forward-only dual-write direction plus 50ms epsilon for `julianday` float rounding] **AND NOT** (`t` is the task's latest `task_history` row while `e` is not the task's latest `entity_history` row and `EXISTS (SELECT 1 FROM tasks tk WHERE tk.id = t.task_id AND tk.status = t.new_status AND tk.status != eh_last_to_status)`)).
    - On match, emit `matched_th_id = t.th_id` and advance both `th_rn + 1` and `eh_rn + 1`. Otherwise, if `datetime(e.changed_at) < datetime(t.timestamp)` (earlier `entity_history` event such as `00:00:00` before `00:00:01`), advance `eh_rn + 1`; else advance `th_rn + 1` (`t` is unmatched).
    - Define `unmatched_th` with `NOT EXISTS (SELECT 1 FROM walk w WHERE w.matched_th_id = th.id)` (never `NOT IN`).
  - **Backfill, idempotency & documented caveats:** `BackfillTaskHistoryToEntityHistory` inserts unmatched `task_history` rows verbatim (`th.timestamp` → `eh.changed_at`, preserving `NULL` `from_status`, `changed_by`, `notes`, `COALESCE(forced, 0)`, and `rejection_reason`), so subsequent checks match them via exact timestamp (`0` unmatched rows, `0` duplicates on retry, `1` logical row for legitimate dual-writes, and distinct preservation of close repeated transitions such as `review→development` at `00:00:00`, `development→review` at `00:00:01`, missing `review→development` at `00:00:01`). Because detector, backfill, and parity execute the exact same `unmatched_th` CTE, `EXISTS(unmatched_th) <=> COUNT(unmatched_th) > 0` by construction. Residual caveat (no correlation-ID column in v37): if a *non-latest* legacy-only `task_history` row landed in `[0, 2.05s]` after an earlier dual-written `entity_history` row and another transition occurred later, the tail guard would not fire. `E43-F01` verifies `sqld 0.24.32` CTE + `"no such table: "` substring compatibility and benchmarks `EXPLAIN QUERY PLAN` on a multi-thousand-row fixture.
- **Shared reconciliation entry contract across all normal startup paths (`E43-F01` → `E43-F02` → `E43-F03`):**
  - Because Migration v37 itself is version-gated (`version < 37`), an already-v37 database that received intervening legacy `task_history` writes (e.g., from an F01-only build or N-1 rollback window) has no v37 migration step to run. `E43-F01` therefore exposes the reusable `BackfillTaskHistoryToEntityHistory` helper and wires it into **both** schema-application entry points:
    1. **Checked fast path (`ApplySchemaIfNeeded`):** Evaluates `schemaHealthQuery` (containing the single `unmigrated_task_history` CTE arm, keeping healthy warm opens at `<= 2` queries total). When `unmigrated_task_history` returns a row, `ApplySchemaIfNeeded` runs the repair path (`ApplySchemaAndMigrations` / `BackfillTaskHistoryToEntityHistory` inside a write transaction). Covers local SQLite (`InitImmediateDB`) and Turso with `skip_migrations: true`.
    2. **Full-schema path (`ApplySchemaAndMigrations`):** Unconditionally executes a post-versioned-migrations reconciliation check using `UnmatchedTaskHistoryQuery` (checking before opening a write transaction or passing the active tx executor per ADR-001) and runs `BackfillTaskHistoryToEntityHistory` inside a write transaction whenever missing rows exist — even when `currentVersion >= 37`. Covers default Turso startup (`skip_migrations: false`, `internal/dbinit/init.go:233-243`, `internal/db/config.go:29`) and direct full-schema callers.
  - **Ownership:** `E43-F01` owns the shared CTE, `BackfillTaskHistoryToEntityHistory`, and both runner seams (and is not released standalone ahead of `E43-F02`; all E43 features ship together after `integration_review`). `E43-F02` owns runtime writer cutover and must verify already-v37 parity repair end-to-end **before its own acceptance** through existing startup paths (local SQLite `InitImmediateDB`/`dbinit.Init`, and Turso `dbinit.Init` for both `skip_migrations: false` and `skip_migrations: true`, with no dependency on `E43-F03`). `E43-F03` preserves that proven seam across both Turso modes during initialization unification.
- **Active cutover:** All writers/readers in `internal/repository/task/` (`history.go`, `repository_status.go`, `dependency_block.go`, `dependency_unblock.go`), `internal/repository/epic/repository_status.go`, `internal/repository/feature/repository_status.go`, `internal/repository/templateenrich/repository.go`, and `internal/taskcreation/creator.go` target `entity_history`. `internal/init/database.go`'s `databaseHasData` checks both `entity_history` and `task_history`.
- **Multi-entity sprint analytics:** `SprintAnalyticsRepository.GetCompletionEvents` joins `sprint_assignments` to `entity_history` across `task`, `bug`, `change_card`, and `tech_debt`, translating `sa.entity_type = 'change_card'` to `eh.entity_type = 'change'` via `CASE` in the join predicate while emitting `sa.entity_type` (`'change_card'`) in `TaskCompletionEvent{EntityID, EntityType, NewStatus, Timestamp}`. `SprintAnalyticsRepository.GetCycleTimeByPhase` pairs consecutive `entity_history` transitions per `(entity_type, entity_id)` in **both** the self-join (`eh2.entity_type = eh1.entity_type AND eh2.entity_id = eh1.entity_id`) and the `MIN(eh3.changed_at)` subquery (`eh3.entity_type = eh1.entity_type AND eh3.entity_id = eh1.entity_id AND eh3.changed_at > eh1.changed_at`), translates `sa.entity_type = 'change_card'` to `eh.entity_type = 'change'` in the CTE/join predicate, and **groups by `phase` only** (`GROUP BY phase ORDER BY phase`). Shipped DTOs are preserved verbatim with **no `entity_type` field** on phase-duration rows: `sprint.PhaseTimeRow{Phase, AverageDays}`, `services.AnalyticsPhaseTimeRow{Phase, AverageDays}`, and `services.PhaseTime{Phase, AverageDays}` (`cycle_time_by_phase` JSON array of `{"phase", "average_days"}` objects). When `GetCycleTimeByPhase` returns an empty slice (no paired `entity_history` transitions — e.g. Case 3b), `SprintSummaryResult.CycleTimeByPhase` is `nil`, marshaling as `"cycle_time_by_phase": null`, and the CLI prints `No session data available (install E13 for cycle-time tracking)` (`internal/cli/commands/sprint_reports.go:193`). When `entity_history` has paired transitions and `work_sessions` is empty (Case 3a), `cycle_time_by_phase` MUST be non-nil and populated from `entity_history`.
- **Retained table:** `task_history` remains intact (unmodified) in Schema v37 for N-1 rollback; `migrate_statuses.go` continues leaving audit history untouched.

## 4. Integration Approach and Runtime Contracts

### 4.1 Unified Config Loader, Backend Registry, and Turso Pool

- **Shared config loader:** A single helper (in `internal/dbinit` or `internal/db` — place in `internal/db` only if free of `internal/config` import cycle; otherwise place in `internal/dbinit` and import from `internal/cli`) parses `.sharkconfig.json` `database` maps, expands environment variables (`os.ExpandEnv`), and defaults empty backend/URL to local SQLite. A caller option preserves `dbinit`'s fallback-on-missing-file behavior and `cli.GetDatabaseConfig`'s return-error behavior.
- **Backend registry:** `internal/db/registry.go` registers `"local"`, `"sqlite"`, and `"turso"`. `DetectBackendFromURL` delegates to `DetectBackend` (canonicalizing local detection; `"local"` remains accepted everywhere `"sqlite"` is accepted).
- **Turso pool defaults:** `TursoDriver.Connect` applies bounded pool settings (separate tuned constants documented for HTTP/remote libSQL, or shared helper with explicit parameters — e.g., modest open/idle limits and finite `ConnMaxLifetime` so stale remote HTTP connections recycle cleanly).
- **Validation on ordinary initialization paths:** `DatabaseConfig.Validate()` (`internal/db/config.go:42-46`) rejects `embedded_replica: true` **before** the `if dc.Backend == ""` early return. `dbinit.Init` (`internal/dbinit/init.go:50-67`) calls `dbConfig.Validate()` **after** the `if opts.DBPath != ""` override and **before** `switch dbConfig.Backend`, matching `cli.InitializeDatabaseFromConfig` and `db.InitDatabase` so no ordinary startup path can bypass validation.
- **Turso schema modes and warm-reopen proof boundary:** `applyTursoSchema` (`internal/dbinit/init.go:233-243`) MUST preserve already-v37 `BackfillTaskHistoryToEntityHistory` reconciliation in **both** modes: `skip_migrations: false` (default, calling `ApplySchemaAndMigrations`) and `skip_migrations: true` (calling `ApplySchemaIfNeeded`, `<= 2` round trips on a healthy warm DB). Note that `cli.InitializeDatabaseFromConfig` (`internal/cli/db_helper.go:116-122`) only calls `db.InitDatabase` (connect + ping, no schema application); ordinary CLI startup (`internal/cli/db_init.go:37-44`) and Viewer startup (`internal/viewer/server/server.go:181-189`) delegate to `dbinit.Init`. Therefore, I-02 warm-reopen verification (asserting `>= 1` `schema_version` query observed and `<= 2` healthy warm-reopen **schema/health queries executed by `ApplySchemaIfNeeded`**, explicitly excluding `db.Ping()` and local SQLite connection PRAGMAs) MUST exercise `dbinit.Init`, while `cli.InitializeDatabaseFromConfig` provides separate config-loader and `"local"` backend equivalence evidence.
- **Caller migration:** `internal/init/database.go` and `internal/runner/integration_test/env.go` call `db.InitImmediateDB`; `internal/db/sqlite_dsn.go` cross-marks `_foreign_keys` and `_pragma=foreign_keys` in `recordDSNToken` and documents preserved overrides accurately.

### 4.2 Repository Error Contract and Co-Located Test Layout

- **Adopting packages:** `document`, `entityrel`, `note`, `tag`, `entityhistory` (where missing-record lookup returns error rather than empty slice/nil), and `planhierarchy` wrap missing rows as `repoerr.ErrNotFound`, unique violations via `repoerr.IsSQLiteUniqueViolation`, and DB failures with `repoerr.ErrDatabaseFailure` while preserving `%w` chains. `tag.ErrTagNotFound` either aliases or wraps `repoerr.ErrNotFound` for caller compatibility.
- **Exempt packages (documented in package doc or ADR):** `templateenrich` (returns zero-valued struct on `sql.ErrNoRows`), `entitydoc`, `portfolio`, `search` (no not-found/unique domain errors), `advanceguard` (rows-affected boolean contract), `dbconn`, `repoerr`, and `repoutil`.
- **Worksession median and split:** Sort completed-session durations; return `0` for empty, middle element for odd count, and mean of two middle elements for even count across `GetTaskSessionStats`, `GetSessionAnalyticsByEpic`, and `GetSessionAnalyticsByFeature`. Extract shared scan/aggregate helper to keep `repository.go` <= 500 LOC.
- **Co-located tests:** Add focused `*_test.go` suites directly in `internal/repository/worksession/`, `internal/repository/document/`, `internal/searchindex/`, and `internal/progress/` using `InitImmediateDB` / isolated Schema v37 temp DBs (for DB-backed suites), keeping all existing parent `internal/repository/` tests green.

## 5. Migration, Rollback, and Performance Strategy

- **Upgrade sequence:** Pre-migration backup (`.shark-backups/` for local SQLite; `cmd/dbdump` for Turso) → apply Schema v37 transaction (tables/FK rebuild → backfill `entity_history` → triggers/views → `schema_version = 37`) → run post-migration `PRAGMA integrity_check`, `PRAGMA foreign_key_check`, orphan-row query across all 9 polymorphic tables, and `task_history`→`entity_history` parity query (must return 0 missing rows).
- **Turso safety:** Run all DDL statements individually (no multi-statement `BEGIN...END` trigger blocks inside a single `Exec`), never rely on `MaxOpenConns(0)` inside migrations, and verify live against **local + CI `sqld 0.24.32`** (`sqld 0.24.32 (40c272de 2025-02-14)`, installed locally at `/home/jwwel/.turso/sqld` and provisioned via a dedicated CI harness target in `.github/workflows/ci.yml` / `Makefile`) so backend verification executes without `t.Skip` masking missing libSQL coverage.
- **Rollback:** N-1 binary rollback remains safe because `task_history` is retained and `'change_card'` in `sprint_assignments` is unchanged. Local SQLite restores from `.shark-backups/` (clearing stale `-wal`/`-shm`); Turso restores from `cmd/dbrestore` or PITR. `task_history` drop is deferred to a separate N+1 follow-up release after parity is confirmed in production.
- **Performance guardrails:** Warm `ApplySchemaIfNeeded` <= 2 queries (local and Turso with `skip_migrations: true`); median sort is `O(n log n)` in memory over bounded per-task/feature/epic session slices; new `entity_history` joins hit existing `idx_entity_history_lookup` and `idx_entity_history_entity_time`.
