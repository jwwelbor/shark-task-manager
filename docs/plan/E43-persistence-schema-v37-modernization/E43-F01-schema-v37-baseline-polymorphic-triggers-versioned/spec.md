---
feature_key: E43-F01
epic_key: E43
title: Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations
type: combined-spec
status: draft
last_updated: 2026-12-22
---

# E43-F01 Specification: Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations

## 1. Context & Traceability

- **Epic PRD:** See [epic.md](../epic.md) §1–§4 and §6 (business context, dual-backend constraint, N-1 rollback stance, and success criteria #1, #3, #6 are not restated here).
- **Epic Architecture:** See [architecture.md](../architecture.md) §1, §2 (ADR-001, ADR-002, ADR-003), §3.1–§3.3, and §5.
- **Feature Research & Capability Map:** See [research-report.md](research-report.md) (validated capability map and verified source findings).
- **Feature Definition & UAT:** See [feature.md](feature.md) and [uat-plan.md](../uat-plan.md) (`UAT-01`, `UAT-02`, `UAT-06`).
- **Contract Maps:** [E43-interaction-map.md](../E43-interaction-map.md) (`I-01`, `I-02`, `I-03`), [E43-cross-epic-map.md](../E43-cross-epic-map.md) (`X-15`, `X-17`), and [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md).
- **Coding & Migration Standards:** [CLAUDE.md](../../../../CLAUDE.md), [.claude/rules/go/patterns.md](../../../../.claude/rules/go/patterns.md), [.golangci-limits.yml](../../../../.golangci-limits.yml), and [validation-criteria.md](../../../brownfield-docs/migration/validation-criteria.md).
- **Release Coupling:** `E43-F01` is **not released standalone** ahead of `E43-F02`; all four E43 features merge and ship together after E43 `integration_review`.
- **TD-276 Boundary Check:** Schema v37 introduces **zero new database tables** and **zero new columns** (preserving `entity_history`'s 10 columns per `internal/db/migration_polymorphic_test.go:267`). Every schema change matches [architecture.md](../architecture.md) §3.1–§3.3; no TD-276 escalation is triggered.

### Product Critical-Path Guard (Advisory)

- `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
- `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
- `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
- `unresolved prerequisite: docs/plan/product-critical-path.md missing`

No roadmap gate file is present in this repository; advisory notes recorded per workflow guard without blocking specification.

### Capability Map Reuse Summary

Per [research-report.md](research-report.md#capability-map):

| Capability | Disposition | What E43-F01 Reuses / Extends vs. Does Not Re-Implement |
|---|---|---|
| Schema v37 baseline DDL & versioned migration runner | EXTEND | Extends `createSchema` / `ApplySchemaIfNeeded` / `ApplySchemaAndMigrations` (`internal/db/db.go:108-595`); retires `runPreQuestionMigrations` (`db.go:735`). |
| Polymorphic cascade triggers & `change_cards` FK rebuild | EXTEND | Extends the 8-trigger `questions` template (`db.go:1230-1280`) and partial `entity_notes`/`entity_tags`/`sprint_assignments` triggers; does not introduce a new cascade runtime engine. |
| `viewer_task_relationships` view (`X-17`) | CONTRADICTS (REPAIR) | Fixes `'change_card'` → `'change'` and adds `tech_debt`, `question`, `idea`, `sprint` without changing `ViewerService` JSON schema or `taskDisplayRelationshipEntities`. |
| `UnmatchedTaskHistoryQuery` CTE & `BackfillTaskHistoryToEntityHistory` (`I-01`) | NEW | Replaces coarse `existingCount > 0` check (`db.go:3744-3750`) with one shared 1-to-1 causal pairing CTE wired into both startup seams. |
| `configureConnectionPool` helper | REUSE | Relocates existing `configureConnectionPool` (`db.go:71-76`) cleanly during decomposition; does **not** alter `TursoDriver.Connect` (owned by `E43-F03`). |
| `sqld 0.24.32` dual-backend CI harness | NEW | Adds pinned `sqld 0.24.32` provisioning and non-skipped test execution in `.github/workflows/ci.yml` and `Makefile`. |
| Active history cutover (`F02`), DB init/registry/DSN hardening (`F03`), worksession/tests/`repoerr` (`F04`) | OUT OF SCOPE | Not re-implemented here; boundaries match [E43-interaction-map.md](../E43-interaction-map.md). |

---

## 2. Requirements (Incremental over Epic)

### 2.1 Closed Lifecycle Table — Schema Version & Reconciliation State

Schema state determines routing across `ApplySchemaIfNeeded` and `ApplySchemaAndMigrations` (per `skills/quality/workflows/state-space-coverage.md`). Test planning MUST apply **state-transition / decision-table** coverage across every value, cross-entity axis, invalid transition, recovery path, and state-addition regression.

| value | meaning | entry transitions | exit transitions | terminal/no-exit marker | invalid-transition list | failure/recovery behavior |
|---|---|---|---|---|---|---|
| `uninitialized` | `schema_version` table absent or contains no readable version row (fresh DB or empty file). | New empty DB opened via `InitImmediateDB`, `InitDB`, `dbinit.Init`, or `ApplySchemaAndMigrations`. | `ApplySchemaAndMigrations` creates baseline v37 DDL, compat triggers, runs reconciliation check, sets `schema_version = 37` → `v37_healthy`; error → `migration_failed`. | Non-terminal | Skipping directly to `v37_healthy` without creating baseline DDL; running legacy v0–v36 upgrade steps over an empty DB (`ALTER TABLE` on absent tables). | On failure, any active tx rolls back; caller receives wrapped error and `schema_version = 37` is not written; retry re-enters `uninitialized`. |
| `legacy_v0_to_v28` | `schema_version` present with `max(version) <= 28` (includes `initPreQuestionDatabase` v28 fixtures and older DBs). | Existing DB opened with `max(version) <= 28`. | Ordered migrations with `version > current` execute sequentially through v37 (incl. v29–v36 steps + v37 rebuild/triggers/backfill/legacy drops) → `v37_healthy`; error → `migration_failed`. | Non-terminal | Advancing `schema_version` to `37` without executing missing `version > current` steps; replaying steps with `version <= current`; dropping `task_history`. | Failing migration rolls back its tx; `schema_version` stays at last committed version (`<= 28`); caller receives wrapped error; restore from `.shark-backups/` / `cmd/dbdump` or fix data and retry. |
| `legacy_v29_to_v35` | `schema_version` present with `29 <= max(version) <= 35` (post-Questions, pre-harness baseline). | Existing DB opened with `29 <= max(version) <= 35`. | Ordered migrations with `version > current` execute through v37 (incl. v36 `entity_claims` harness columns + v37) → `v37_healthy`; error → `migration_failed`. | Non-terminal | Jumping past missing v30–v36 migrations (e.g., `entity_claims` harness columns or `question_blocks` CHECK); deleting `task_history`. | Failing migration rolls back its tx; `schema_version` remains unchanged; caller receives error; retry resumes from unchanged `max(version)`. |
| `v36` | `schema_version` equals `36` (current deployed schema prior to E43). | Existing v36 DB opened via any startup seam or `cmd/dbrestore`. | Migration v37 runs (`change_cards` FK rebuild, cascade triggers, `viewer_task_relationships` fix, drop `task_notes`/`task_notes_backup`/`task_relationships`, idempotent `entity_history` backfill, `setSchemaVersion(37)`) → `v37_healthy`; error → `migration_failed`. | Non-terminal | Skipping `BackfillTaskHistoryToEntityHistory`; dropping `task_history` or its 3 indexes; leaving `task_notes_backup` or `task_relationships` intact; returning `applied=false`. | Tx rollback restores pre-v37 `change_cards`, views, triggers, and `schema_version = 36`; caller receives error; operator restores backup if needed or retries safely (all v37 steps idempotent). |
| `v37_drifted_structural` | `max(version) >= 37`, but `schemaHealthQuery` reports missing display view (`< 3`), missing `task_history.rejection_reason`, missing `entity_search_fts`, missing `advance_guard_consumptions`, or present legacy relationship table (`task_relationships`, `feature_relationships`, `epic_relationships`). | `ApplySchemaIfNeeded` evaluates `schemaHealthQuery` when `version >= 37` and detects structural drift. | Repair runs `ApplySchemaAndMigrations` (restores missing objects, drops legacy tables, runs reconciliation, records `version = 37` only if needed) → `v37_healthy`; error → `migration_failed`. | Non-terminal | Returning `(applied=false, nil)` while structural drift exists; conflating transient/network errors with structural drift. | Tx rollback leaves DB untouched and returns wrapped error; next open re-detects drift via `schemaHealthQuery` and retries repair. |
| `v37_drifted_history` | `max(version) >= 37` with intact structure, but `unmigrated_task_history` CTE arm returns a row (e.g., intervening legacy writes after v37, or partial-table fixture reporting `"no such table: task_history|entity_history|tasks"`). | `ApplySchemaIfNeeded` (`schemaHealthQuery`) or `ApplySchemaAndMigrations` (post-migrations hook) evaluates `UnmatchedTaskHistoryQuery` and finds `>= 1` unmatched row or missing history/tasks table. | Runs `BackfillTaskHistoryToEntityHistory` inside a write tx (and missing schema creation if partial-table drift) → `v37_healthy`; error → `migration_failed`. | Non-terminal | Skipping backfill because `version >= 37`; inserting duplicate rows for dual-written pairs; silently ignoring non-table transient/network errors. | Tx rollback leaves `entity_history` and `task_history` unchanged; caller receives error; next open re-detects unmatched rows via the exact same CTE and retries idempotently. |
| `v37_healthy` | `max(version) >= 37`, `schemaHealthQuery` returns all required objects, zero legacy relationship tables, and zero `unmigrated_task_history` rows. | Fresh install, completed upgrade/repair, or warm open passing `schemaHealthQuery` in `<= 2` queries. | Remains `v37_healthy` on warm reads/writes (`applied=false`); external structural corruption → `v37_drifted_structural`; intervening legacy `task_history` write → `v37_drifted_history`. | Terminal for current open (steady state; only external drift exits it) | Executing `ALTER TABLE`, table rebuilds, or DDL replay on a healthy warm open; returning `applied=true` from `ApplySchemaIfNeeded`. | Read-only check failure (e.g., transient Turso error) transitions the call to `migration_failed` without mutating `schema_version` or silently marking the DB drifted. |
| `migration_failed` | Any unrecoverable DDL, constraint, tx-commit, or non-table query/network error during health check, migration, or backfill. | Any prior state hitting a SQL, I/O, or network failure (other than missing `schema_version` in `uninitialized` or partial-table `"no such table: "` in `v37_drifted_history`). | No automatic in-call transition; returns wrapped error to caller. A subsequent open re-classifies the DB from its persisted `schema_version` and `schemaHealthQuery` state (`uninitialized`, `legacy_*`, `v36`, `v37_drifted_*`). | Terminal for the failing call (recoverable on next open after cause resolves) | Swallowing the error and returning `nil` / `(false, nil)`; advancing `schema_version` to `37` after failure. | Uncommitted transactions roll back; workspace DB is never deleted; operator inspects error, restores from `.shark-backups/` / `cmd/dbrestore` if needed, or resolves network/lock condition and retries. |

### 2.2 Functional Requirements

| ID | Requirement | Traces To |
|---|---|---|
| **REQ-F-001** | **Clean baseline Schema v37 DDL:** Fresh database initialization SHALL create all active Schema v37 tables, indexes, triggers, and views directly (including `entity_claims` harness columns, `questions`, `sprints*`, `tags`, `entity_tags`, `work_sessions` entity-generic, `advance_guard_consumptions`, `entity_notes` without CHECKs, `entity_relationships` without `entity_type` CHECKs and with `'question_blocks'`, and `entity_search_fts`). Baseline DDL SHALL **omit** `task_notes`, `task_notes_backup`, `task_relationships`, `feature_relationships`, `epic_relationships`, and their legacy indexes (incl. the 5 `task_relationships` indexes at `db.go:330-334`). Baseline DDL SHALL **create `task_history`** (`0` rows) with identical DDL and **all three v36 indexes**: `idx_task_history_task_id`, `idx_task_history_timestamp`, and partial index `idx_task_history_rejection_reason` (`ON task_history(rejection_reason) WHERE rejection_reason IS NOT NULL`, `db.go:2346`). `entity_history` SHALL retain exactly 10 columns. The five `entity_documents` compatibility views (`epic_documents`, `feature_documents`, `task_documents`, `bug_documents`, `change_card_documents`) and their `INSTEAD OF INSERT`/`DELETE` triggers SHALL remain in baseline v37 for v36 `sqlite_master` parity. | `epic.md` §2.1, `architecture.md` §3.1, `UAT-01`, `X-15` |
| **REQ-F-002** | **Ordered versioned migrations & `runPreQuestionMigrations` retirement:** The migration runner SHALL register ordered versioned migrations keyed by integer version and execute **only** entries where `version > current` (plus idempotent structural repair when `v37_drifted_structural`). All migration helpers called inside a transaction SHALL accept the active executor (`*sql.Tx` / query interface) rather than calling `tableExistsInDB(db, ...)`, removing the `MaxOpenConns(0)` uncapping workaround (`db.go:418-428`). `runPreQuestionMigrations` (`db.go:735`) SHALL be removed, and `initPreQuestionDatabase` (`internal/db/db_test.go:1344-1353`) SHALL construct its v28 fixture via the ordered migration runner up to version `28`. Upgrading from `v36` (or earlier) SHALL execute `DROP TABLE IF EXISTS` for `task_notes_backup`, `task_notes`, `task_relationships`, `feature_relationships`, and `epic_relationships`. `CurrentSchemaVersion` SHALL be incremented from `36` to `37`. | `epic.md` §2.1 & §2.3, `architecture.md` ADR-001 & §3.1, `UAT-01`, `UAT-06`, `I-02` |
| **REQ-F-003** | **Complete polymorphic `AFTER DELETE` cascade triggers:** Baseline DDL and Migration v37 SHALL install deterministic `AFTER DELETE` triggers matching the matrix in §4.2.2 for all 9 entity tables (`epics`, `features`, `tasks`, `bugs`, `change_cards`, `ideas`, `tech_debts`, `questions`, `sprints`): all 9 types across `entity_notes`, `entity_tags`, `entity_documents`, `entity_history`, `entity_relationships` (both `from_` and `to_`), `entity_claims` (`entity_key = OLD.key` plus unambiguous accepted aliases), `work_sessions` (`entity_key = OLD.key` plus unambiguous accepted aliases), and `advance_guard_consumptions`; and the 8 non-sprint types on `sprint_assignments` (`sprints` cascades via existing SQL FK `ON DELETE CASCADE`). `ClaimService` / `claim.Repository` canonicalize unambiguous accepted key aliases on write/lookup (rejecting ambiguous shorthand feature keys), and Migration v37 canonicalizes persisted unambiguous alias rows. `sprint_assignments` triggers SHALL match `'change_card'` for `change_cards`; all other 8 polymorphic tables SHALL match `'change'` for `change_cards` (per `models.EntityTypeChange`). Trigger names SHALL be identical on fresh v37 and upgraded v36 databases. | `epic.md` §2.1, `architecture.md` ADR-002 & §3.2, `UAT-02` |
| **REQ-F-004** | **`change_cards` FK rebuild (`ON DELETE SET NULL`):** Migration v37 (and baseline v37 DDL) SHALL define `change_cards` with `ON DELETE SET NULL` on `epic_id REFERENCES epics(id)`, `feature_id REFERENCES features(id)`, and `related_task_id REFERENCES tasks(id)`. On upgrade from v36, the rebuild SHALL execute inside one transaction: query `sqlite_master` to verify all views referencing `change_cards`, drop `epic_display_data`, `feature_display_data`, `task_display_data`, and `viewer_task_relationships` (plus any other discovered dependent view), create `change_cards_new` with the new FKs, copy all existing rows verbatim (preserving `id`, `context_data`, `slug`, `size`, timestamps), drop `change_cards`, rename `change_cards_new` → `change_cards`, recreate all 5 indexes (`idx_change_cards_key`, `status`, `epic_id`, `feature_id`, `slug`), recreate `change_cards_updated_at` and all `change_cards` cascade-delete triggers, and recreate all dropped views. Deleting a referenced `epic`, `feature`, or `task` SHALL succeed, leave the `change_card` row intact, and null only the matching FK column. | `epic.md` §2.1, `architecture.md` §3.2, `UAT-02` |
| **REQ-F-005** | **`viewer_task_relationships` full 9-type parity (`X-17`):** `viewerTaskRelationshipsViewSQL` SHALL resolve `entity_key` in **both** outgoing and incoming branches for all 9 `models.ValidEntityTypes`: `'task'` (`tasks`), `'feature'` (`features`), `'epic'` (`epics`), `'bug'` (`bugs`), `'change'` (`change_cards`, replacing `'change_card'`), `'tech_debt'` (`tech_debts`), `'question'` (`questions`), `'idea'` (`ideas`), and `'sprint'` (`sprints`). JSON output shape SHALL remain `direction`, `relationship_type`, `entity_type`, `entity_key`, with `'[]'` when a task has no relationships. `taskDisplayRelationshipEntities` (`db.go:2916-2927`) SHALL remain at its 7 linkable entity types so `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` (`db_test.go:38-58`) stays unchanged. | `epic.md` §2.1, `architecture.md` §3.2, `UAT-02`, `X-17` |
| **REQ-F-006** | **Single shared `WITH RECURSIVE` 1-to-1 `UnmatchedTaskHistoryQuery` CTE (`I-01`):** Package `db` SHALL export `UnmatchedTaskHistoryQuery` implementing the exact 1-to-1 causal pairing semantics in §4.2.4: no metadata columns in the pairing key; partition by `(task_id, COALESCE(NULLIF(old_or_from_status, ''), ''), new_or_to_status)`; order causally by `(datetime(ts), id)`; explicit `LAST_VALUE` window frame (`ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING`); no `INNER JOIN tasks` (orphans stay visible); exact match `e.changed_at = t.timestamp` OR forward-only dual-write `0.0 <= (julianday(e.changed_at) - julianday(t.timestamp)) * 86400.0 <= 2.05` with tail guard using `EXISTS (SELECT 1 FROM tasks tk ...)`; monotonic 1-to-1 walk advancing `(th_rn+1, eh_rn+1)` on match, `eh_rn+1` if `datetime(e.changed_at) < datetime(t.timestamp)`, else `th_rn+1`; final `unmatched_th` via `NOT EXISTS`. Reused verbatim by `schemaHealthQuery`, `BackfillTaskHistoryToEntityHistory`, `ApplySchemaAndMigrations`, and parity verification queries. | `epic.md` §2.2, `architecture.md` §3.3, `UAT-01`, `UAT-03`, `I-01` |
| **REQ-F-007** | **Exported `BackfillTaskHistoryToEntityHistory` helper (`I-01`):** Package `db` SHALL export `BackfillTaskHistoryToEntityHistory` accepting an executor/DB connection (and optional tx helper, see §4.3) that executes `WITH RECURSIVE ... INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, rejection_reason, changed_at) SELECT 'task', th.task_id, th.old_status, th.new_status, th.agent, th.notes, COALESCE(th.forced, 0), th.rejection_reason, th.timestamp FROM task_history th WHERE EXISTS (SELECT 1 FROM unmatched_th u WHERE u.th_id = th.id) ORDER BY th.id`, using `UnmatchedTaskHistoryQuery` verbatim and returning `(inserted int64, err error)`. Re-running immediately after backfill SHALL insert `0` rows and produce `0` unmatched rows. | `epic.md` §2.2, `architecture.md` ADR-003 & §3.3, `UAT-01`, `UAT-03`, `I-01` |
| **REQ-F-008** | **Dual startup reconciliation seams (`I-01`):** Both schema-application entry points SHALL invoke the shared reconciliation logic even when `max(version) >= 37`: (a) `ApplySchemaIfNeeded` evaluates `schemaHealthQuery` containing the `unmigrated_task_history` arm (built from `UnmatchedTaskHistoryQuery`); if missing-table error matches `"no such table: "` for `task_history`, `entity_history`, or `tasks`, `needsSchemaRepair` returns `(true, nil)` (all other errors propagate as-is); when drift is detected, `ApplySchemaIfNeeded` runs repair inside a write tx; (b) `ApplySchemaAndMigrations` unconditionally runs reconciliation (checking `UnmatchedTaskHistoryQuery` and calling `BackfillTaskHistoryToEntityHistory` inside a write tx when unmatched rows exist) after schema setup and versioned migrations (`version > current`), even when `currentVersion >= 37`. | `architecture.md` §3.1 & §3.3, `UAT-03`, `I-01`, `I-02` |
| **REQ-F-009** | **Warm fast-path query budget (`I-02`):** On a healthy up-to-date Schema v37 database, `ApplySchemaIfNeeded` SHALL execute `<= 2` schema/health SQL queries total (`getSchemaVersion` + single `schemaHealthQuery` including `unmigrated_task_history`) and return `(false, nil)` without executing DDL or replaying migrations. | `epic.md` §2.3, `architecture.md` §3.1 & §4.1, `UAT-04`, `I-02` |
| **REQ-F-010** | **Fresh-vs-upgraded `sqlite_master` parity & integrity:** Automated tests SHALL initialize a fresh v37 DB and upgrade a populated v36 fixture (all 9 entity types, relationships, claims, notes, tags, documents, work sessions, sprint assignments, `change_cards`, `advance_guard_consumptions`, `task_history`), then assert normalized `sqlite_master` sets (tables, indexes, triggers, views — normalizing whitespace/IF NOT EXISTS/autoindex names only) match identically, `task_history` holds `0` rows on fresh v37 and unmodified original rows on upgraded v36, `task_notes`/`task_notes_backup`/`task_relationships` are absent on both, `PRAGMA integrity_check` returns `ok`, `PRAGMA foreign_key_check` returns `0` rows, and re-running migrations is idempotent. | `epic.md` §2.1, `UAT-01` |
| **REQ-F-011** | **Pool helper placement & v37 constant test alignment (`I-02`, `I-03`):** Preserve `configureConnectionPool` cleanly in its own focused file inside `internal/db/` (reused by `SQLiteDriver.Connect` and `InitDB` / `InitImmediateDB`, and available for `E43-F03`'s `TursoDriver` work). Update `TestMigration_SchemaVersion` (`internal/db/db_test.go:679`) to expect `CurrentSchemaVersion == 37`, and confirm `TestInitImmediateDB_SettingsAndSchemaVersion36` (`internal/db/sqlite_dsn_test.go:46`) passes at `37` (do **not** rename it or touch DSN parsing here; `E43-F03` owns rename and DSN hardening). Update `TestMigration_EntityClaimsAddHarness_*` (`db_test.go:759`) message wording if hardcoded to `36`. | `feature.md`, `architecture.md` §4.1, `I-02`, `I-03` |
| **REQ-F-012** | **Dual-backend live `sqld 0.24.32` CI & Makefile harness:** `.github/workflows/ci.yml` and `Makefile` SHALL provision/invoke `sqld 0.24.32` (honoring `SHARK_SQLD_BIN` or `/home/jwwel/.turso/sqld` locally, downloading pinned `v0.24.32` with checksum verification in CI) and run a dedicated dual-backend verification target executing `UAT-01`, `UAT-02` (`change_cards` FK rebuild, triggers, `viewer_task_relationships`), and `REQ-F-006`/`REQ-F-007`/`REQ-F-008` counterexample tests (incl. `"no such table: "` substring check) live over HTTP against `sqld 0.24.32` using `libsql-client-go` **with zero `t.Skip` bypasses** (missing binary fails the target explicitly). | `feature.md`, `architecture.md` §5, `UAT-01` |
| **REQ-F-013** | **Shipped `X-17` consumer re-verification:** Live DB regression tests SHALL verify `viewer_task_relationships` through the real production callers — `TaskRepository.ListWithViewerRelationships` (`repository_list.go:270`), `TaskRepository.ListByFeatureWithViewerRelationships` (`repository_list.go:322`) → `ViewerService.FeatureTasks()` (`viewer_service.go:2192`), and `parseViewerRelationships` (`viewer_service.go:1133`) — covering all 9 `models.ValidEntityTypes` in both outgoing and incoming directions, existing `task`/`feature`/`epic`/`bug` relationships (`depends_on`, `blocks`, `related_to`), and `"relationships": []` (`E07-F39` AC-5 `TC-5.5`). Tests SHALL also confirm `ViewerService.Hierarchy()` (`viewer_service.go:1170`) preserves the B017 lazy-load contract (never calling `ListWithViewerRelationships`, per `viewer_service_test.go:3259`). | `feature.md`, `uat-plan.md` UAT-02, `X-17`, `research-report.md` §4 |

### 2.3 Non-Functional Requirements

| ID | Requirement | Measurement / Gate |
|---|---|---|
| **REQ-N-001** | **File-length & complexity limits:** Every changed or new production Go file in `internal/db/` SHALL be `<= 500` LOC, cyclomatic complexity `<= 10`, function length `<= 50` non-comment lines, and nesting depth `<= 4`. | `make lint` (`.golangci-limits.yml --whole-files`) and `make check-file-length BASELINE=<base>`. |
| **REQ-N-002** | **Warm startup latency & CTE query plan:** `ApplySchemaIfNeeded` executes `<= 2` queries on healthy v37 DBs (local SQLite and instrumented `sqld`/Turso). `EXPLAIN QUERY PLAN` for `UnmatchedTaskHistoryQuery` on a multi-thousand-row fixture (e.g., `5,000` `task_history` + `5,000` `entity_history` rows) uses `idx_entity_history_lookup` / `idx_entity_history_entity_time` and `idx_task_history_task_id` (no quadratic nested full-table scans) and completes within a documented CI-safe threshold (`< 500 ms` locally on SQLite). | Unit query-counter test + `EXPLAIN QUERY PLAN` benchmark test in `internal/db/`. |
| **REQ-N-003** | **libSQL / Turso DDL compatibility:** Every `CREATE TRIGGER` (with `BEGIN...END`), `CREATE VIEW`, `CREATE TABLE`, `CREATE INDEX`, and `ALTER TABLE` executes as an individual SQL statement (never packed into a multi-statement `Exec` string). No migration relies on `MaxOpenConns(0)`. | Live execution against `sqld 0.24.32` (REQ-F-012) + code inspection. |
| **REQ-N-004** | **Security & single-DB safety:** All data queries remain parameterized with `?` placeholders (zero string interpolation of user keys/values; static table/entity-type DDL identifiers come solely from compile-time Go slices). No test deletes/mutates workspace `shark-tasks.db*` or `.sharkconfig.json`; all tests use `t.TempDir()` or `:memory:` (or ephemeral `sqld` temp DB dirs removed in `t.Cleanup`). Test harness never prints auth tokens. | Code review + `make test` + `git status` clean of DB/config edits. |
| **REQ-N-005** | **N-1 binary rollback safety:** `task_history` (schema + all 3 indexes + existing rows) remains untouched on v36→v37 upgrade; `'change_card'` remains the stored `entity_type` in `sprint_assignments`; `entity_history` stays at 10 columns. | Parity & upgrade tests (`AC-01`, `AC-03`, `AC-07`). |
| **REQ-N-006** | **Universal CI & benchmark gate:** `make fmt && make lint && make test`, `make test-bench`, and the new `sqld 0.24.32` target pass with zero warnings and zero skipped tests in `E43-F01`'s new/modified suites. | CI job (`ci-success`) + local execution before completion. |

### 2.4 Acceptance Criteria

- **AC-01 (Fresh vs. v36 parity — REQ-F-001, REQ-F-002, REQ-F-010):** Normalized `sqlite_master` tables, indexes, triggers, and views match identically between fresh v37 and upgraded populated v36 on both SQLite and `sqld 0.24.32`; `SELECT MAX(version) FROM schema_version` returns `37`; `task_history` has all 3 v36 indexes (`idx_task_history_task_id`, `idx_task_history_timestamp`, `idx_task_history_rejection_reason`) with `0` rows fresh / unmodified rows upgraded; `task_notes`, `task_notes_backup`, `task_relationships`, and their legacy indexes are absent on both; `PRAGMA integrity_check` returns `ok`; `PRAGMA foreign_key_check` returns `0` rows; re-running `ApplySchemaAndMigrations` is idempotent.
- **AC-02 (Polymorphic cascade deletes — REQ-F-003):** Seeded child rows across `entity_notes`, `entity_tags`, `entity_documents`, `entity_history`, `entity_relationships` (both `from_` and `to_`), `entity_claims` (`entity_key`), `work_sessions` (`entity_key`), `advance_guard_consumptions`, and `sprint_assignments` (8 non-sprint types) leave `0` orphan rows after deleting each of the 9 parent entity types one by one (verifying `'change'` deleted on `change_cards` delete for 8 tables and `'change_card'` deleted in `sprint_assignments`, and SQL FK cascade on `sprints` delete). Verified on both SQLite and `sqld 0.24.32`.
- **AC-03 (`change_cards` FK safety — REQ-F-004):** Deleting an `epic`, `feature`, or `task` referenced by a `change_card` succeeds with foreign keys enabled, leaves the `change_card` row intact, and nulls only the matching FK column (`epic_id`, `feature_id`, or `related_task_id`). All 5 `change_cards` indexes, `change_cards_updated_at`, cascade triggers, `task_display_data`, and `viewer_task_relationships` remain present and readable. Verified on both SQLite and `sqld 0.24.32`.
- **AC-04 (`viewer_task_relationships` & `X-17` — REQ-F-005, REQ-F-013):** Querying through `TaskRepository.ListWithViewerRelationships` AND `ViewerService.FeatureTasks()` (plus `parseViewerRelationships`) resolves exact non-empty `entity_key` values in both outgoing and incoming directions for all 9 `models.ValidEntityTypes` (`task`, `feature`, `epic`, `bug`, `change` → `change_cards`, `tech_debt`, `question`, `idea`, `sprint`), preserves `depends_on`/`blocks`/`related_to` shipped cases, emits `"relationships": []` (non-null) when empty (`TC-5.5`), and keeps `ViewerService.Hierarchy()` B017 lazy-load compliant (zero calls to `ListWithViewerRelationships`). `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` passes unchanged.
- **AC-05 (`UnmatchedTaskHistoryQuery` counterexample matrix — REQ-F-006, REQ-F-007):** On both SQLite and `sqld 0.24.32`, detector (`schemaHealthQuery`), backfill (`BackfillTaskHistoryToEntityHistory`), and parity (`SELECT COUNT(*) FROM unmatched_th`) agree on every case:
  1. Close repeated transition (exact timestamps): `eh` has `review→development @ 00:00:00` and `development→review @ 00:00:01`; `th` has those two plus missing `review→development @ 00:00:01` → detects `1`, backfills verbatim to total `3`, post-repair parity `0`.
  2. Close repeated transition (`dbconn.FormatTime`): same with `eh` at `00:00:00.100+00:00` and `00:00:01.100+00:00` → detects `1`, backfills verbatim to total `3`, parity `0`.
  3. Legitimate dual-write (forward timestamp delta + blank `UpdateStatusIfCurrentTx` metadata on `th`): `00:00:00` vs `00:00:00.123456789+00:00`, cross-second `00:00:05` vs `00:00:06.001+00:00`, and exact `2.0s` boundary `12:15:00` vs `12:15:02+00:00` (with populated `eh` `changed_by`/`notes`/`forced`/`rejection_reason`) → detects `0`, inserts `0`, retains `1` logical row.
  4. Same-second rapid cycle + N-1 rollback: `eh` has `review→development @ 00:00:01.100+00:00` and `development→review @ 00:00:01.200+00:00` with `tasks.status = 'development'`, plus unmatched `th` `review→development @ 00:00:01` → detects `1`, backfills verbatim to total `3`, parity `0`.
  5. Orphan `task_id` absent from `tasks` → detected and backfilled (`NOT EXISTS`, no `INNER JOIN tasks`).
  6. `NULL` `old_status` matches `NULL` or `''` and preserves `NULL` on insert.
  7. Duplicate multiplicity: 2 identical `th` rows vs 1 `eh` row → detects `1` unmatched, backfills `1` row (total `2`).
  8. Audit metadata preservation (`changed_by`, `notes`, `COALESCE(forced, 0)`, `rejection_reason`, verbatim `th.timestamp` → `eh.changed_at`) and idempotent retry (`0` inserted on second call).
- **AC-06 (Dual reconciliation seams & missing-table handling — REQ-F-008):** Already-v37 DB receiving new legacy `task_history` rows is repaired by **both** `ApplySchemaIfNeeded` (`applied=true`) and `ApplySchemaAndMigrations` (`currentVersion >= 37`). Counterfactual test removing either call fails. Partial-table fixture missing `task_history`, `entity_history`, or `tasks` triggers `needsRepair = true`; simulated transient/network error propagates unchanged. Verified on both SQLite and `sqld 0.24.32`.
- **AC-07 (Warm fast path & no `MaxOpenConns(0)` — REQ-F-002, REQ-F-009):** On a healthy v37 DB, `ApplySchemaIfNeeded` executes `<= 2` SQL queries (`getSchemaVersion` + `schemaHealthQuery`) and returns `(false, nil)`. Migration runner succeeds with `MaxOpenConns(1)` without uncapping to `0`.
- **AC-08 (Legacy v28–v35 upgrades — REQ-F-002):** `initPreQuestionDatabase` builds a v28 fixture without `runPreQuestionMigrations` (`runPreQuestionMigrations` symbol absent from codebase); existing v16–v35 upgrade tests in `internal/db/` pass unchanged (including `TestMigration_EntityClaimsAddHarness_*` and `TestMigration_QuestionBlocks*`).
- **AC-09 (File-length, complexity & quality — REQ-N-001, REQ-N-006):** Every changed/new production file in `internal/db/` is `<= 500` LOC with `gocyclo <= 10`, `funlen <= 50`, nesting `<= 4`; `make fmt && make lint && make test`, `make test-bench`, and `make check-file-length BASELINE=<base>` exit `0`.
- **AC-10 (`sqld 0.24.32` live harness — REQ-F-012):** Running the `Makefile` `sqld` test target (locally against `/home/jwwel/.turso/sqld` and in `.github/workflows/ci.yml`) executes all dual-backend assertions live with zero `t.Skip`; missing `sqld` binary causes non-zero exit.
- **AC-11 (CTE query plan — REQ-N-002):** `EXPLAIN QUERY PLAN` test on a 5,000-row `task_history` / `entity_history` fixture confirms index usage (`idx_entity_history_lookup` or `idx_entity_history_entity_time`) and completes `< 500 ms` locally.
- **AC-12 (Version constant tests — REQ-F-011):** `TestMigration_SchemaVersion` asserts `37`; `TestInitImmediateDB_SettingsAndSchemaVersion36` passes with `schemaVer == 37` (not yet renamed — owned by `E43-F03`).

### 2.5 Out of Scope

- Active runtime `task_history` writer/reader cutover, multi-entity `SprintAnalyticsRepository` changes, `databaseHasData` update, and already-v37 end-to-end cutover verification (`E43-F02`).
- Shared `.sharkconfig.json` DB config loader, `"local"` registry alias, `DetectBackendFromURL` unification, `EmbeddedReplica` validation rejection, `TursoDriver` pool tuning, `db.InitDB` caller migration (`internal/init/database.go`, `internal/runner/integration_test/env.go`), and `TD-289` follow-ups (`sqlite_dsn.go`, `sqlite_dsn_test.go` rename, `testdb.go` `*sqlite.Error`, `dbinit/init_test.go` fake-driver `Close()`) (`E43-F03`).
- `worksession/repository.go` median fix & split, co-located subpackage tests, and `repoerr` standardization (`E43-F04`).
- Dropping the `task_history` table or adding a correlation-ID column to `entity_history` (deferred to N+1 release post-v37).
- Service/CLI/runner decomposition (`E44`) and HTTP API / SPA / release changes (`E45`).

---

## 3. Dependency Discovery & Shipped Consumer Re-Verification

### 3.1 Five-Source Dependency Discovery

Per `skills/quality/workflows/state-space-coverage.md#dependency-discovery-by-interaction-and-caller-path`:

| Source | Candidate Axis | Disposition | Rationale |
|---|---|---|---|
| **1. I-## / X-## maps** | `I-01` (`E43-F01 → E43-F02`) | **Included** | F01 produces `UnmatchedTaskHistoryQuery`, `BackfillTaskHistoryToEntityHistory`, and both startup seams consumed by F02. |
| **1. I-## / X-## maps** | `I-02` (`E43-F01 → E43-F03`) | **Included** | F01 produces decomposed `internal/db/` entry points, `configureConnectionPool`, `<= 2` warm query budget, and `CurrentSchemaVersion = 37`. |
| **1. I-## / X-## maps** | `I-03` (`E43-F01 → E43-F04`) | **Included** | F01 produces the clean Schema v37 `InitImmediateDB` test DB baseline with cascade triggers and `entity_history`. |
| **1. I-## / X-## maps** | `I-04` (`E43-F02 → E43-F04`) | **Excluded** | Touches only `entityhistory`/`templateenrich` query signatures and `repoerr`; F01 does not touch either repository. |
| **1. I-## / X-## maps** | `X-15` (`E43 → E44`) | **Included** | F01 delivers the decomposed `internal/db/` + Schema v37 integrity portion of `X-15` (`E44-F01..F03` draft). |
| **1. I-## / X-## maps** | `X-16` (`E43-F02 → E19-F04`) | **Excluded** | Sprint analytics repository widening belongs to `E43-F02`, not F01. |
| **1. I-## / X-## maps** | `X-17` (`E43-F01 → E07-F39, E27-F02`) | **Included** | F01 fixes `viewer_task_relationships` and owns live shipped-consumer re-verification. |
| **2. Production caller paths** | `db.InitImmediateDB`, `db.InitDB`, `dbinit.Init` (`applyTursoSchema`), `cmd/dbrestore/main.go:49` | **Included** | Every non-test caller of `ApplySchemaIfNeeded` / `ApplySchemaAndMigrations` (`internal/dbinit/init.go:235,240`, `internal/db/sqlite_dsn.go:117`, `internal/db/db.go:41`, `cmd/dbrestore/main.go:49`) must preserve signatures and reconciliation semantics. |
| **2. Production caller paths** | `internal/cli/commands/migrate_backfill_slugs.go:71` (`db.BackfillSlugsFromFilePaths`) | **Included** | External caller of `migrate_slug_backfill.go`; exported `BackfillSlugsFromFilePaths` and `MigrationStats` must remain unchanged during decomposition. |
| **2. Production caller paths** | `internal/db/migrate.go` (`MigrateAddExecutionOrder`, `MigrateRemoveAgentTypeConstraint`, `MigrateRemoveStatusCheckConstraints`, `MigrateFixFeaturesOldForeignKeys`) | **Included** | Exported migration functions kept compatible while splitting `migrate.go` under 500 LOC. |
| **2. Production caller paths** | `TaskRepository.ListWithViewerRelationships` (`repository_list.go:270`), `ListByFeatureWithViewerRelationships` (`repository_list.go:322`) → `ViewerService.FeatureTasks()` (`viewer_service.go:2192`) | **Included** | Live SQL callers of `viewer_task_relationships` (`X-17`). |
| **2. Production caller paths** | `ViewerService.Hierarchy()` (`viewer_service.go:1170`) | **Included (constraint)** | Explicitly does **not** call `ListWithViewerRelationships` (B017 lazy-load contract); must stay lazy-load. |
| **2. Production caller paths** | `internal/init/database.go:39`, `internal/runner/integration_test/env.go:145,205` | **Excluded** | Call `db.InitDB` — kept working unchanged in F01; migrated to `InitImmediateDB` by `E43-F03`. |
| **3. Persistence readers** | `schemaHealthQuery` / `needsSchemaRepair` / `getSchemaVersion` (`db.go:540-613`) | **Included** | Directly determines `v37_healthy` vs. `v37_drifted_*` dispatch. |
| **3. Persistence readers** | `task_display_data` (`db.go:2916-2980`), `epic_display_data` (`db.go:2783`), `feature_display_data` (`db.go:2848`) | **Included** | `task_display_data` references `change_cards` via `taskDisplayRelationshipEntities`; all 3 display views drop/recreate safely on `change_cards` rebuild; `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` locks `taskDisplayRelationshipEntities` at 7 types. |
| **3. Persistence readers** | `entity_documents` compat views (`epic_documents`, `feature_documents`, `task_documents`, `bug_documents`, `change_card_documents`) | **Included** | Retained in baseline v37 for exact `sqlite_master` parity with v36; project `entity_documents` (not `change_cards`). |
| **3. Persistence readers** | `sprint_assignments` readers (`internal/repository/sprint/repository_backlog.go:23,166,312,417`) | **Included** | Reads `'change_card'` exclusively; F01 preserves `'change_card'` on `sprint_assignments` trigger. |
| **3. Persistence readers** | `entity_notes`, `entity_tags`, `entity_history`, `entity_relationships`, `entity_documents`, `entity_claims`, `work_sessions`, `advance_guard_consumptions` | **Included** | Store `'change'` (`models.EntityTypeChange`); triggers must match exact stored `entity_type` and key/id column. |
| **3. Persistence readers** | `internal/repository/task/repository_status.go:79-89` (`UpdateStatusIfCurrentTx`) | **Included (design input)** | Writes blank `agent`/`notes`/`rejection_reason`/`forced` to `task_history`, confirming metadata MUST be omitted from `UnmatchedTaskHistoryQuery`. |
| **4. Deduplication / short-circuit logic** | `existingCount > 0` in `migrateHistoryDataToPolymorphic` (`db.go:3744-3750`) | **Included (replaced)** | Silently skips backfill on partially dual-written v36 DBs; replaced by `UnmatchedTaskHistoryQuery`. |
| **4. Deduplication / short-circuit logic** | `version >= CurrentSchemaVersion` short-circuit (`db.go:508-516`) | **Included** | Bypasses repair unless `schemaHealthQuery` flags drift; adding `unmigrated_task_history` closes the already-v37 gap without adding a 3rd query. |
| **4. Deduplication / short-circuit logic** | `skip_migrations` branch in `applyTursoSchema` (`internal/dbinit/init.go:233-243`) | **Included** | Both `true` (`ApplySchemaIfNeeded`) and `false` (`ApplySchemaAndMigrations`) must reconcile already-v37 missing history. |
| **4. Deduplication / short-circuit logic** | `strings.Contains(schema, "'question_blocks'")` (`db.go:685`), `tableExists == 0`, `columnExists == 0`, `changeCardsExists == 0`, `entityDocsExists == 0`, `viewExists == 0` | **Included** | Replaced or preserved as explicit idempotent guards inside versioned migrations and compat-trigger setup. |
| **4. Deduplication / short-circuit logic** | `parseViewerRelationships` early return on `"" || "[]"` (`viewer_service.go:1134`) | **Included** | Preserves non-null `[]ViewerRelatedEntity{}` serialization (`TC-5.5`). |
| **5. Named downstream obligations** | `E43-F02` (cutover reconciliation), `E43-F03` (`dbinit.Init` warm reopen), `E43-F04` (`InitImmediateDB` v37 tests), `E44-F01..F03` (`X-15`), `E07-F39` AC-5 & `E27-F02` (`X-17`) | **Included** | Tracked in §§5–6 below. |

### 3.2 Shipped Consumer Re-Verification & Design Divergence (`X-17`)

- **Owning consumer feature keys:** `E07-F39` (`completed`, AC-5 `TC-5.1`–`TC-5.5`) and `E27-F02` (`completed`, `Hierarchy()` and `FeatureTasks()` read-only API endpoints).
- **Verified live caller paths:**
  - `internal/repository/task/repository_list.go:270,280` (`TaskRepository.ListWithViewerRelationships`, `LEFT JOIN viewer_task_relationships`)
  - `internal/repository/task/repository_list.go:322,332` (`TaskRepository.ListByFeatureWithViewerRelationships`, `LEFT JOIN viewer_task_relationships`)
  - `internal/services/viewer_service.go:1133` (`parseViewerRelationships`)
  - `internal/services/viewer_service.go:2192,2207,2295` (`ViewerService.FeatureTasks`)
- **Cited design divergence (per `state-space-coverage.md#design-divergence`):**
  - *Original pointer:* `E43-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, `uat-plan.md` UAT-02, and `feature.md` cite `viewer_service.go:1131,1170,2192,2291` (`Hierarchy()` and `FeatureTasks()`).
  - *New evidence:* `internal/services/viewer_service.go:1170-1190` and `internal/services/viewer_service_test.go:3259` enforce the B017 lazy-load contract (`"Hierarchy must not call ListWithViewerRelationships (B017 lazy-load contract)"`). Additionally, `E07-F39` `spec.md:48,70` and `test-plan.md:77-92` predate both the SQL view optimization and B017.
  - *Affected consumers:* `E07-F39` AC-5 (`TC-5.1`–`TC-5.5`) and `E27-F02` (`Hierarchy()`, `FeatureTasks()`).
  - *Resulting amendment:* `E43-F01`'s `X-17` regression suite exercises `TaskRepository.ListWithViewerRelationships` directly, `ViewerService.FeatureTasks()` end-to-end, `parseViewerRelationships` JSON shape and `"relationships": []` (`TC-5.5`), and explicitly preserves `Hierarchy()`'s lazy-load behavior without re-introducing `ListWithViewerRelationships` into `Hierarchy()`. Parent map wording (`viewer_service.go:1170`) is logged as a non-blocking doc-hygiene follow-up (not silently rewritten here).
- **Regression-test pointer:** Planned live test `TestViewerTaskRelationships_AllNineEntityTypes` in `tests/contracts/e43_interactions_test.go` (plus `internal/services/viewer_service_test.go:3259` staying green unchanged).

### 3.3 Existing Test-Invariant Non-Regression

- `internal/db/db_test.go:38-58` (`TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory`): `taskDisplayRelationshipEntities` stays at 7 types.
- `internal/db/migration_polymorphic_test.go:267`: `entity_history` stays at 10 columns.
- `internal/db/change_cards_table_test.go:221`: `change_cards_updated_at` trigger preserved after rebuild.
- `internal/db/db_test.go:203,251`: `idx_task_history_rejection_reason` present on fresh and upgraded DBs.

---

## 4. Architecture (Detailed Design)

```mermaid
flowchart TB
    CALLERS["InitImmediateDB / InitDB / dbinit.Init / cmd/dbrestore"] --> ENTRY["ApplySchemaIfNeeded / ApplySchemaAndMigrations"]
    ENTRY --> VER["schema_version.go (get/set version, CurrentSchemaVersion=37)"]
    ENTRY --> HEALTH["health.go (schemaHealthQuery + needsSchemaRepair)"]
    HEALTH --> CTE["history_reconcile.go (UnmatchedTaskHistoryQuery + BackfillTaskHistoryToEntityHistory)"]
    ENTRY --> BASE["baseline_ddl.go + baseline_views.go + baseline_triggers.go"]
    ENTRY --> MIG["migrations.go (ordered registry: version > current)"]
    MIG --> V16_35["migrations_legacy_*.go (compact v16-v36 tx-scoped steps)"]
    MIG --> V37["migration_v37.go (change_cards FK rebuild, triggers, view fix, drop legacy tables, backfill)"]
    V37 --> CTE
    POOL["pool.go (configureConnectionPool)"] --> CALLERS
```

### 4.1 Component & File Plan (`internal/db/` Decomposition)

All modified/new production files under `internal/db/` target `<= 500` LOC (aiming for `150–400` LOC headroom) and every function `C <= 10`, `funlen <= 50`:

| File | Action | Responsibility |
|---|---|---|
| `internal/db/db.go` | Shrink (`<= 250` LOC) | `InitDB`, `configureSQLite`, `CheckIntegrity`, `BackupDatabase`, `CurrentSchemaVersion = 37`, `ApplySchemaAndMigrations`, `ApplySchemaIfNeeded` (delegating to focused helpers). |
| `internal/db/pool.go` | Create (`<= 100` LOC) | Relocated `configureConnectionPool` (unchanged SQLite pool constants `25/25/0/0`). |
| `internal/db/executor.go` | Create (`<= 100` LOC) | Unexported `sqlExecutor` interface (`Exec`, `Query`, `QueryRow`), `tableExists(exec, name)`, `columnExists(exec, table, col)`, `readTableSQL(exec, name)`, `execStatements(exec, []namedSQL)`. Eliminates `tableExistsInDB(db, ...)` inside tx and removes `MaxOpenConns(0)` hack. |
| `internal/db/baseline_tables.go` | Create (`<= 450` LOC) | Fresh Schema v37 `CREATE TABLE` + `CREATE INDEX` statements for all active tables (incl. `task_history` + all 3 v36 indexes, `entity_history` 10 cols, `change_cards` with `ON DELETE SET NULL`, `entity_claims` w/ harness cols, `questions`, `sprints*`, `tags`, `entity_tags`, `work_sessions`, `advance_guard_consumptions`; omits `task_notes`, `task_notes_backup`, `task_relationships`, `feature_relationships`, `epic_relationships`). |
| `internal/db/baseline_triggers.go` | Create (`<= 350` LOC) | `updated_at` triggers, table-driven generator for all 9-type polymorphic `AFTER DELETE` triggers (§4.2.2) executed as individual statements, and `entity_documents` compat `INSTEAD OF` triggers. |
| `internal/db/baseline_views.go` | Create (`<= 350` LOC) | `epicDisplayDataViewSQL`, `featureDisplayDataViewSQL`, `taskDisplayRelationshipEntities` (7 linkable types — preserved), `taskDisplayDataViewSQL`, `viewerTaskRelationshipEntities` (all 9 `models.ValidEntityTypes`), `viewerTaskRelationshipsViewSQL`, and 5 `entity_documents` compat views. |
| `internal/db/health.go` | Create (`<= 150` LOC) | `schemaHealthQuery` (single query incl. `unmigrated_task_history` CTE arm), `needsSchemaRepair` (maps missing `task_history`/`entity_history`/`tasks` `"no such table: "` errors to `true`, propagates all other errors), `getSchemaVersion`, `setSchemaVersion`. |
| `internal/db/history_reconcile.go` | Create (`<= 500` LOC) | Exported `UnmatchedTaskHistoryQuery` pairing CTE and shared SQL definitions for causal 1-to-1 `task_history` ↔ `entity_history` matching. |
| `internal/db/history_reconcile_order.go` (+ `history_reconcile_causal.go`) | Create (`<= 500` LOC each) | Exported `BackfillTaskHistoryToEntityHistory`, pre-insert pairing snapshot, `RowsAffected` check, whole-second + ID causal rank re-sequencing via two-phase `UPDATE`, `verifyTaskHistoryParityTx`, and `reconcileTaskHistoryIfNeeded`. |
| `internal/db/migrations.go` | Create (`<= 500` LOC) | `versionedMigration` struct (`version int`, `name string`, `up func(*sql.DB) error`), atomic single-tx runner (`withMigrationTx`, `txMigration`, `runWithFKOffTx`), ordered slice registry, `runVersionedMigrations(db, currentVersion)` executing only `version > current` (no `runPreQuestionMigrations`). |
| `internal/db/migrations_legacy_core.go` | Create (`<= 450` LOC) | Compacted v16–v24 upgrade helpers (columns, `bugs`, `change_cards`, `tech_debts`, `ideas`, `entity_notes`/`entity_documents`/`entity_history`/`entity_relationships`, `sprints`, `tags`, `entity_search_fts`, `task_history.rejection_reason`). |
| `internal/db/migrations_legacy_recent.go` | Create (`<= 450` LOC) | Compacted v25–v36 upgrade helpers (`work_sessions` entity-generic, drop `entity_notes.note_type` CHECK, `advance_guard_consumptions`, `questions` v29–v32, display views v33–v34, `sprint_admission_overrides`/`sprint_goal_reviews` v35, `entity_claims` harness cols v36). |
| `internal/db/migration_v37.go` | Create (`<= 500` LOC) | `migrateV37`: transactional `change_cards` FK rebuild (dynamic dependent-view discovery + drop/recreate), drop legacy tables (`task_notes_backup`, `task_notes`, `task_relationships`, `feature_relationships`, `epic_relationships`), ensure `task_history` + 3 indexes, install all 9-type cascade triggers, recreate `viewer_task_relationships`, invoke `canonicalizePersistedClaimAndSessionKeysTx(tx)`, `backfillTaskHistoryToEntityHistoryTx(tx)`, and `verifyForeignKeyCheckCleanExec(tx)`. |
| `internal/db/migration_v37_claims.go` | Create (`<= 500` LOC) | `canonicalizePersistedClaimAndSessionKeysTx`: epoch-ordered winner-first dedup of duplicate alias `entity_claims` and canonicalization/backfill of `work_sessions.entity_key` (plus missing `task_id`). |
| `internal/repository/claim/canonical_key.go`, `internal/services/claim_service.go`, `internal/services/note_service.go`, `internal/services/note_service_tx.go` | Modify/Create | Canonicalize unambiguous accepted entity key aliases on claim/session write/lookup and session-note verification, rejecting ambiguous shorthand feature keys (`repoerr.ErrAmbiguousKey`). |
| `internal/db/migrate.go` | Split / shrink (`<= 450` LOC) + `migrate_constraints.go` (`<= 450` LOC) + `migrate_fk_fix.go` (`<= 450` LOC) | Preserves exported `MigrateAddExecutionOrder`, `MigrateRemoveAgentTypeConstraint`, `MigrateRemoveStatusCheckConstraints`, `MigrateFixFeaturesOldForeignKeys` while meeting `<= 500` LOC and `C <= 10`. |
| `internal/db/migrate_slug_backfill.go` | Split (`<= 400` LOC) + `migrate_slug_helpers.go` (`<= 350` LOC) | Preserves exported `MigrationStats` and `BackfillSlugsFromFilePaths` under 500 LOC / `C <= 10`. |
| `internal/db/db_test.go`, `internal/db/sqlite_dsn_test.go` | Modify | Update `TestMigration_SchemaVersion` to `37`, update `initPreQuestionDatabase` (`db_test.go:1351`) to use ordered migrations through v28, update v36 message wording at `db_test.go:759`. Do **not** rename `TestInitImmediateDB_SettingsAndSchemaVersion36` (`F03`). |
| `internal/db/v37_parity_test.go`, `internal/db/history_reconcile_test.go`, `internal/db/dual_backend_sqld_test.go` | Create | Fresh-vs-v36 `sqlite_master` parity, 9-type cascade deletes, `change_cards` FK rebuild, `UnmatchedTaskHistoryQuery` counterexamples, warm `<= 2` query counter, `EXPLAIN QUERY PLAN` benchmark, live `sqld 0.24.32` dual-backend test runner (zero `t.Skip`). |
| `tests/contracts/e43_interactions_test.go` | Create (shared across E43) | Adds F01-owned `TC-001` (I-01 CTE/reconciliation seam proof), `TC-002` (I-02 warm-path query budget), `TC-003` (I-03 clean v37 `InitImmediateDB` baseline), and `TestViewerTaskRelationships_AllNineEntityTypes` (`X-17`). |
| `.github/workflows/ci.yml`, `Makefile` | Modify | Add `make test-sqld` target (honoring `SHARK_SQLD_BIN` / `/home/jwwel/.turso/sqld`, failing fast if absent) and a CI step installing pinned `sqld` v0.24.32 (with SHA-256 verification) and running `make test-sqld`. |

*Note:* Existing `internal/db/auth.go`, `config.go`, `database.go`, `registry.go`, `sqlite_dsn.go`, `sqlite_driver.go`, and `turso_driver.go` are already `<= 205` LOC and stay untouched in F01 (owned by `E43-F03`).

### 4.2 Data Model Changes & Schema v37 Design

#### 4.2.1 Baseline Table Inventory Changes (v36 → v37)

- **Omitted from fresh baseline & dropped on upgrade:** `task_notes`, `task_notes_backup`, `task_relationships` (+ 5 legacy indexes), `feature_relationships`, `epic_relationships`.
- **Retained identically (N-1 rollback & `sqlite_master` parity):** `task_history` (`0` rows fresh, existing rows unmodified on upgrade) with `idx_task_history_task_id`, `idx_task_history_timestamp`, and partial index `idx_task_history_rejection_reason` (`WHERE rejection_reason IS NOT NULL`).
- **Unchanged column count:** `entity_history` remains at exactly 10 columns (`id`, `entity_type`, `entity_id`, `from_status`, `to_status`, `changed_by`, `notes`, `forced`, `rejection_reason`, `changed_at`).
- **Rebuilt in-place (FK constraint change only):** `change_cards` gains `ON DELETE SET NULL` on `epic_id`, `feature_id`, and `related_task_id`.
- **Kept compatibility views:** `epic_documents`, `feature_documents`, `task_documents`, `bug_documents`, `change_card_documents` + their `INSTEAD OF INSERT`/`DELETE` triggers.
- **No new tables or columns added.**

#### 4.2.2 Polymorphic `AFTER DELETE` Trigger Matrix

Generated from a single compile-time table definition slice (one `CREATE TRIGGER IF NOT EXISTS` call per `exec`, libSQL-safe). Naming convention matches existing triggers verbatim (`<table>_cascade_delete_<suffix>`):

| Parent Table | Suffix | `sprint_assignments` `entity_type` | Other 8 Tables `entity_type` | Key Column (`entity_claims` / `work_sessions`) |
|---|---|---|---|---|
| `epics` | `epic` | `'epic'` | `'epic'` | `OLD.key` |
| `features` | `feature` | `'feature'` | `'feature'` | `OLD.key` |
| `tasks` | `task` | `'task'` | `'task'` | `OLD.key` |
| `bugs` | `bug` | `'bug'` | `'bug'` | `OLD.key` |
| `change_cards` | `change` (`sprint_assignments`: `change_card`) | `'change_card'` | `'change'` | `OLD.key` |
| `ideas` | `idea` | `'idea'` | `'idea'` | `OLD.key` |
| `tech_debts` | `tech_debt` | `'tech_debt'` | `'tech_debt'` | `OLD.key` |
| `questions` | `question` | `'question'` | `'question'` | `OLD.key` |
| `sprints` | `sprint` | *(SQL FK `ON DELETE CASCADE` — no trigger)* | `'sprint'` | `OLD.key` |

Target tables and `DELETE` predicates:
- `entity_notes`, `entity_tags`, `entity_documents`, `entity_history`, `advance_guard_consumptions`: `WHERE entity_type = '<t>' AND entity_id = OLD.id`.
- `entity_relationships`: `WHERE (from_entity_type = '<t>' AND from_entity_id = OLD.id) OR (to_entity_type = '<t>' AND to_entity_id = OLD.id)`.
- `entity_claims`, `work_sessions`: `WHERE entity_type = '<t>' AND entity_key = OLD.key` (case-insensitive `UPPER(...)` matching canonical keys and unambiguous accepted aliases, using `NOT EXISTS` for shorthand `F##`/`F##-slug` and pure `GLOB` zero-padding for `change_cards`, with zero `REGEXP`). (On `tasks`, existing nullable `work_sessions.task_id` FK `ON DELETE CASCADE` also remains.)
- `sprint_assignments`: `WHERE entity_type = '<st>' AND entity_id = OLD.id` (8 non-sprint types; `sprints` uses SQL FK).

Total polymorphic `AFTER DELETE` triggers in Schema v37: `(9 * 8) + 8 = 80` triggers (replacing the existing 26 partial triggers — 8 `entity_notes`, 8 `entity_tags`, 4 `sprint_assignments`, and 6 remaining `question` triggers — with zero name collisions; existing `sprint_assignments_cascade_delete_change_card` keeps its exact name).

#### 4.2.3 `change_cards` FK Rebuild Sequence

```mermaid
sequenceDiagram
    participant M as migrateV37 (tx)
    participant SM as sqlite_master
    participant DB as SQLite / sqld
    M->>SM: SELECT name FROM sqlite_master WHERE type='view' AND sql LIKE '%change_cards%'
    M->>DB: DROP VIEW IF EXISTS epic_display_data, feature_display_data, task_display_data, viewer_task_relationships (+ any discovered view)
    M->>DB: DROP TRIGGER IF EXISTS change_cards_updated_at + change_cards cascade triggers
    M->>DB: CREATE TABLE change_cards_new (... epic_id/feature_id/related_task_id REFERENCES ... ON DELETE SET NULL)
    M->>DB: INSERT INTO change_cards_new (...) SELECT ... FROM change_cards (explicit column list)
    M->>DB: DROP TABLE change_cards
    M->>DB: ALTER TABLE change_cards_new RENAME TO change_cards
    M->>DB: CREATE 5 indexes (key UNIQUE, status, epic_id, feature_id, slug)
    M->>DB: CREATE change_cards_updated_at + 9 change_cards cascade triggers (individual Exec calls)
    M->>DB: Recreate all dropped views (incl. updated viewer_task_relationships)
    M->>DB: Commit tx (rollback on any error)
```

*Skip check:* When `change_cards` DDL already contains `ON DELETE SET NULL` for all three FK columns (`epic_id`, `feature_id`, `related_task_id`), skip the table copy/rename and ensure indexes, triggers, and views idempotently.

#### 4.2.4 `UnmatchedTaskHistoryQuery` CTE Contract (Exact 1-to-1 Causal Pairing)

Exported as `const UnmatchedTaskHistoryQuery` in `internal/db/history_reconcile.go`, returning single column `th_id` (matching [architecture.md §3.3](../architecture.md#33-history-consolidation-and-sprint-analytics-contract) verbatim — no metadata columns in the pairing key, because `TaskRepository.UpdateStatusIfCurrentTx` at `repository_status.go:79-89` writes blank metadata to `task_history`):

1. **`th_ord`:** Select `id AS th_id`, `task_id`, `COALESCE(NULLIF(old_status, ''), '') AS norm_from`, `new_status`, `timestamp`, `ROW_NUMBER() OVER (PARTITION BY task_id, COALESCE(NULLIF(old_status, ''), ''), new_status ORDER BY datetime(timestamp), id) AS th_rn`, and `CASE WHEN ROW_NUMBER() OVER (PARTITION BY task_id ORDER BY datetime(timestamp) DESC, id DESC) = 1 THEN 1 ELSE 0 END AS th_is_last`.
2. **`eh_last` & `eh_ord`:** From `entity_history WHERE entity_type = 'task'`, compute per-`entity_id` `LAST_VALUE(to_status)` and `LAST_VALUE(id)` with explicit frame `ORDER BY datetime(changed_at), id ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING` (`eh_last_to_status`, `eh_last_id`), plus `ROW_NUMBER() OVER (PARTITION BY entity_id, COALESCE(NULLIF(from_status, ''), ''), to_status ORDER BY datetime(changed_at), id) AS eh_rn` (`norm_from`, `to_status`, `changed_at`, `eh_id`).
3. **`walk` (`WITH RECURSIVE`):** Seed per `(task_id, norm_from, new_status)` partition at `(th_rn = 1, eh_rn = 1, matched_th_id = NULL)`. At each step joining `th_ord t` and `eh_ord e` on matching partition key + `(th_rn, eh_rn)`:
   - **Match rule:** `e.changed_at = t.timestamp` **OR** (`0.0 <= (julianday(e.changed_at) - julianday(t.timestamp)) * 86400.0 <= 2.05` **AND NOT** (`t.th_is_last = 1` AND `e.eh_id != e.eh_last_id` AND `EXISTS (SELECT 1 FROM tasks tk WHERE tk.id = t.task_id AND tk.status = t.new_status AND tk.status != e.eh_last_to_status)`)).
   - **Advance rule:** Match → emit `matched_th_id = t.th_id`, step `(th_rn + 1, eh_rn + 1)`; else if `datetime(e.changed_at) < datetime(t.timestamp)` → emit `matched_th_id = NULL`, step `(th_rn, eh_rn + 1)`; else → emit `matched_th_id = NULL`, step `(th_rn + 1, eh_rn)`.
   - *(Note on libSQL/SQLite recursion guard: terminate cleanly when either `t.th_id IS NULL` or `e.eh_id IS NULL` via `INNER JOIN` on both `t` and `e`.)*
4. **`unmatched_th`:** `SELECT th.id AS th_id FROM task_history th WHERE NOT EXISTS (SELECT 1 FROM walk w WHERE w.matched_th_id = th.id)` — or the equivalent O(N log N) `EXCEPT` form (`SELECT id AS th_id FROM task_history EXCEPT SELECT matched_th_id FROM walk WHERE matched_th_id IS NOT NULL`, used in `internal/db/history_reconcile.go` to avoid SQLite's quadratic re-scan of the recursive `walk` CTE at 5,000 rows). Never `INNER JOIN tasks` (orphan `task_id` survives); never use `NOT IN`.

**Pairing rule decision table:**

| Case | Condition | `walk` Action | Result in `unmatched_th` |
|---|---|---|---|
| Exact timestamp match | `e.changed_at = t.timestamp` | Emit `t.th_id`; advance both | Excluded (matched) |
| Forward dual-write (`<= 2.05s`) | `0.0 <= delta_s <= 2.05` and tail guard false | Emit `t.th_id`; advance both | Excluded (matched — 1 logical row) |
| Tail-guarded latest row | `0.0 <= delta_s <= 2.05` and `t` is latest, `e` is non-latest, `tk.status = t.new_status != eh_last_to_status` | Emit `NULL`; advance `th_rn` or `eh_rn` per `datetime` ordering | Kept (detected & backfilled) |
| Earlier `entity_history` row | No match and `datetime(e.changed_at) < datetime(t.timestamp)` | Emit `NULL`; advance `eh_rn + 1` | Pending next `eh` row |
| Missing `task_history` row | No match and `datetime(e.changed_at) >= datetime(t.timestamp)` (or `eh` exhausted) | Emit `NULL`; advance `th_rn + 1` | Kept (detected & backfilled) |
| Orphan `task_id` | No row in `tasks` for `th.task_id` | `EXISTS(tasks...)` is false; matched only if matching `eh` row exists | Kept if unmatched |
| Excess duplicate | 2 identical `th` rows, 1 matching `eh` row | First pair consumes both; second `th` has no remaining `eh` | 1 row kept |

**Documented residual caveat (accepted in `architecture.md §3.3`):** Without a correlation-ID column in v37, a *non-latest* legacy-only `task_history` row landing within `[0, 2.05s]` after an earlier dual-written `entity_history` row followed by a later transition would not trigger the tail guard.

#### 4.2.5 `viewer_task_relationships` 9-Type Entity Slice

Keep `taskDisplayRelationshipEntities` (`7` types) untouched; define `viewerTaskRelationshipEntities` with all 9 `models.ValidEntityTypes` (`task`→`tasks`, `feature`→`features`, `epic`→`epics`, `bug`→`bugs`, `change`→`change_cards`, `tech_debt`→`tech_debts`, `question`→`questions`, `idea`→`ideas`, `sprint`→`sprints`). Generate both outgoing and incoming `COALESCE((SELECT key FROM <table> WHERE id = ... AND ... = '<type>'), ..., '')` branches from that single slice so future entity additions cannot silently drift (guard with a unit test iterating `models.ValidEntityTypes`).

### 4.3 API / Interface Contracts (`internal/db`)

Preserve all existing exported symbols verbatim, plus add the two `I-01` exports:

- `const CurrentSchemaVersion = 37` (bumped from `36`).
- `const UnmatchedTaskHistoryQuery string` — canonical `WITH RECURSIVE` query returning column `th_id` (reusable in `schemaHealthQuery`, backfill, and parity tests).
- `func BackfillTaskHistoryToEntityHistory(db *sql.DB) (int64, error)` — opens a write transaction (or delegates to unexported `backfillTaskHistoryToEntityHistoryTx(tx *sql.Tx) (int64, error)`), inserts unmatched rows verbatim in `ORDER BY th.id`, commits, and returns inserted row count.
- Existing preserved exports: `InitDB`, `InitImmediateDB`, `SQLiteImmediateDSN`, `ApplySchemaAndMigrations`, `ApplySchemaIfNeeded`, `CheckIntegrity`, `BackupDatabase`, `MigrateDataToEntityRelationships`, `BackfillSlugsFromFilePaths`, `MigrationStats`, `MigrateAddExecutionOrder`, `MigrateRemoveAgentTypeConstraint`, `MigrateRemoveStatusCheckConstraints`, `MigrateFixFeaturesOldForeignKeys`.
- Unexported reused helpers: `configureConnectionPool(db *sql.DB)` (in `pool.go`), `sqlExecutor` interface (in `executor.go`).

*Error handling for `needsSchemaRepair`:* When `db.Query(schemaHealthQuery)` fails, check whether `strings.Contains(err.Error(), "no such table: ")` targets `task_history`, `entity_history`, or `tasks`; if so, return `(true, nil)` so repair creates/rebuilds the missing table. Any other error (lock timeout, network, auth, unexpected SQL error) is returned wrapped unchanged (`fmt.Errorf("failed to read schema health: %w", err)`).

*Note on `ApplySchemaAndMigrations`:* After baseline DDL (fresh) or ordered migrations (`version > current`), run `reconcileTaskHistoryIfNeeded(db)`: execute a read check using `SELECT 1 FROM (<UnmatchedTaskHistoryQuery>) LIMIT 1` (fast no-write path when already reconciled); only open a write tx and call `backfillTaskHistoryToEntityHistoryTx` if at least one unmatched row exists (or call `BackfillTaskHistoryToEntityHistory(db)`).

### 4.4 Key Technical Decisions & Rationale

1. **Executor-scoped migrations over `MaxOpenConns(0)`:** Follows `architecture.md` ADR-001; passing `sqlExecutor` eliminates connection self-deadlocks inside `migrateDataToEntityRelationshipsWithCounts` (`db.go:4045-4166`).
2. **Drop `task_notes_backup` and legacy relationship tables on v36→v37 upgrade:** Resolves `uat-plan.md` UAT-01 ("Neither `task_notes`, `task_notes_backup`, nor `task_relationships` exists on either fresh v37 or upgraded v36"); no production code or test asserts `task_notes_backup` exists (only a stale comment at `db_test.go:273`).
3. **Separate `viewerTaskRelationshipEntities` from `taskDisplayRelationshipEntities`:** Preserves `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` (`db_test.go:38-58`) while ensuring `viewer_task_relationships` covers all 9 `models.ValidEntityTypes` (`X-17`).
4. **Keep `entity_documents` compat views & triggers in baseline v37:** Matches existing v36 `sqlite_master` objects and `migration_polymorphic_test.go`; `epic.md` excludes only `task_notes`, `task_notes_backup`, and `task_relationships`.
5. **Dual `entity_type` preserved (`'change_card'` in `sprint_assignments`, `'change'` elsewhere):** Follows `architecture.md` ADR-002; zero breakage to `sprint/repository_backlog.go` or N-1 binaries.
6. **Table-driven individual-statement trigger execution:** Guarantees compatibility with `sqld 0.24.32` / libSQL HTTP transport where multi-statement `BEGIN...END` blocks fail.
7. **Pinned `sqld 0.24.32` harness with fail-fast (no `t.Skip`):** Local binary verified at `/home/jwwel/.turso/sqld` (`sqld 0.24.32 (40c272de 2025-02-14)`). `Makefile` `test-sqld` checks `SHARK_SQLD_BIN`, then `/home/jwwel/.turso/sqld`, then `PATH`, failing with exit `1` if absent. Test harness launches `sqld --http-listen-addr 127.0.0.1:<ephemeral-port> --db-path <t.TempDir()>/test.db`, polls health endpoint, connects via `sql.Open("libsql", "http://127.0.0.1:<port>")`, and terminates cleanly in `t.Cleanup`. CI downloads the pinned `v0.24.32` Linux archive with SHA-256 verification before running `make test-sqld`.

### 4.5 Integration with Existing Code

- `internal/db/sqlite_driver.go:33` — continues calling `configureConnectionPool(db)` (relocated to `pool.go`, same package `db`).
- `internal/db/sqlite_dsn.go:117` — continues calling `ApplySchemaIfNeeded(db)` (unchanged signature).
- `internal/dbinit/init.go:171,235,240` — calls `db.InitImmediateDB`, `db.ApplySchemaIfNeeded`, `db.ApplySchemaAndMigrations` (unchanged signatures; both Turso modes inherit `I-01` reconciliation automatically).
- `cmd/dbrestore/main.go:49` — calls `sharkdb.ApplySchemaAndMigrations` (unchanged signature; inherits reconciliation).
- `internal/cli/commands/migrate_backfill_slugs.go:71` — calls `db.BackfillSlugsFromFilePaths` (unchanged signature).
- `internal/db/db_test.go:273,679,759,1351` — update stale `task_notes_backup` comment, assert `37`, update message wording, rewrite `initPreQuestionDatabase` onto ordered versioned migrations through v28.
- `internal/db/sqlite_dsn_test.go:46` — passes at `37` via `CurrentSchemaVersion` (rename deferred to `E43-F03`).
- `internal/repository/task/repository_list.go:280,332` and `internal/services/viewer_service.go:1133,2192` — unchanged production code; exercised live by `X-17` regression tests.
- `internal/services/viewer_service_test.go:3259` — unchanged B017 lazy-load assertion stays green.

### 4.6 Durable Unresolved Decisions

No material unresolved requirement or architecture decisions exist requiring a `Q###` record:
- `task_history` retention & 3 v36 indexes, 10-column `entity_history`, `'change_card'`/`'change'` split, and `UnmatchedTaskHistoryQuery` forward `2.05s` epsilon + residual caveat are ratified in [architecture.md](../architecture.md) ADR-001–003 and §3.3.
- `sqld 0.24.32` CI download checksum pin will be captured from the official `tursodatabase/libsql` v0.24.32 release artifact when implementing the CI step (standard implementation detail, not an architecture fork).
- Stale `viewer_service.go:1170` (`Hierarchy()`) wording in parent docs (`E43-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, `uat-plan.md`, `feature.md`) is noted in §3.2 as a non-blocking doc-hygiene follow-up.

---

## 5. Cross-Feature Interactions

Mirrors [E43-interaction-map.md](../E43-interaction-map.md) verbatim (all `live` gate mode; zero `contract-only` intra-epic edges). Note: `I-04` is between `E43-F02` and `E43-F04` and is not touched by `E43-F01`.

- **Produces**: `I-01` — Shared `WITH RECURSIVE` 1-to-1 `UnmatchedTaskHistoryQuery` CTE, `BackfillTaskHistoryToEntityHistory` helper, and dual reconciliation seams (`ApplySchemaIfNeeded` + `ApplySchemaAndMigrations`), retained `task_history` (3 v36 indexes), and 9-type `AFTER DELETE` triggers
  - Consumer feature(s): `E43-F02` — `entity_history` Consolidation & Multi-Entity Sprint Analytics (status read live from Shark: `draft`)
  - Gate mode: `live`
  - **Shape source**: `architecture.md#33-history-consolidation-and-sprint-analytics-contract`
  - **Contract tests**: `tests/contracts/e43_interactions_test.go#TC-001` *(planned; created during E43 implementation, shared verbatim with `E43-F02`)*

- **Produces**: `I-02` — Decomposed `internal/db/` entry points (`InitImmediateDB`, `SQLiteImmediateDSN`, `ApplySchemaIfNeeded` `<= 2` warm queries, `ApplySchemaAndMigrations` reconciliation), `configureConnectionPool`, and `CurrentSchemaVersion = 37`
  - Consumer feature(s): `E43-F03` — Unified DB Init, Backend Registry & Immediate DSN Hardening (status read live from Shark: `draft`)
  - Gate mode: `live`
  - **Shape source**: `architecture.md#41-unified-config-loader-backend-registry-and-turso-pool`
  - **Contract tests**: `tests/contracts/e43_interactions_test.go#TC-002` *(planned; created during E43 implementation, shared verbatim with `E43-F03`)*

- **Produces**: `I-03` — Clean Schema v37 test database baseline (`InitImmediateDB` + polymorphic cascade triggers + `entity_history`)
  - Consumer feature(s): `E43-F04` — Worksession Median Fix, Co-Located Tests & `repoerr` Standardization (status read live from Shark: `draft`)
  - Gate mode: `live`
  - **Shape source**: `architecture.md#42-repository-error-contract-and-co-located-test-layout`
  - **Contract tests**: `tests/contracts/e43_interactions_test.go#TC-003` *(planned; created during E43 implementation, shared verbatim with `E43-F04`)*

---

## 6. Cross-Epic Integrations

Mirrors [E43-cross-epic-map.md](../E43-cross-epic-map.md) and [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md) verbatim. Note: `X-16` is owned by `E43-F02` and is not touched by `E43-F01`.

- **Produces**: `X-15` — Supply the decomposed `internal/db/` + Schema v37 polymorphic integrity foundation (alongside `E43-F02`–`E43-F04`) required before `E44` decomposes `SprintService`/`ViewerService`, removes raw SQL from `taskcreation/creator.go`, and cleans up CLI/runner paths
  - Producer feature(s): `E43-F01`, `E43-F02`, `E43-F03`, `E43-F04` (`E43-F01` live status read at task generation: `task_generation`; `E43-F02..F04` read live as `draft`)
  - Consumer epic(s)/feature(s): `E44` (`draft`) — activation owners `E44-F01`, `E44-F02`, `E44-F03` (all read live from Shark as `draft`)
  - Gate mode: `contract-only` (staged cross-epic handoff; closure key `X-15-E44-persistence-consumer-contract-coverage`, shared-contract evidence `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`, review basis producer artifacts + consumer declarations per `E43-cross-epic-map.md`)
  - **Contract / shape source**: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`
  - UX / CX handoff notes: CX handoff is not applicable (internal persistence-to-service refactor; no user-facing workflow copy changes; safer deletes).
  - **Test coverage**: Producer: E43 `uat-plan.md` UAT-01, UAT-02, UAT-06 (F01 share); consumer: deferred to `E44-F01`, `E44-F02`, `E44-F03` test planning (`X-15-E44-persistence-consumer-contract-coverage`, logged in [progress.md](../../../product/progress.md)).

- **Produces & Validates**: `X-17` — Fix `viewer_task_relationships` to resolve `'change'` (`change_cards`, replacing `'change_card'`) and add `'tech_debt'`, `'question'`, `'idea'`, and `'sprint'` (`sprints`) so all 9 `models.ValidEntityTypes` resolve in both outgoing and incoming directions while preserving shipped `E07-F39` AC-5 / `E27-F02` behavior
  - Producer & live shipped-consumer re-verification owner: `E43-F01`
  - Shipped consumer epic(s)/feature(s): `E07` / `E07-F39` (read live from Shark: `completed`, AC-5 `TC-5.1`–`TC-5.5`) and `E27` / `E27-F02` (read live from Shark: `completed`, `Hierarchy()` and `FeatureTasks()`)
  - **Contract / shape source**: `E43 architecture.md §3.2; E07-F39 spec.md AC-5 & test-plan.md TC-5.1–TC-5.5; E27-F02 spec.md (Hierarchy, FeatureTasks)`
  - UX / CX handoff notes: Internal SQL view correction preserving JSON object shape (`direction`, `relationship_type`, `entity_type`, `entity_key`) and non-null `"relationships": []` serialization (`TC-5.5`).
  - **Test coverage**: E43 `uat-plan.md` UAT-02; live regression test `tests/contracts/e43_interactions_test.go#TestViewerTaskRelationships_AllNineEntityTypes` exercising `internal/repository/task/repository_list.go:280,332` and `internal/services/viewer_service.go:1133,2192,2207,2295` (`FeatureTasks()` + `parseViewerRelationships`) while preserving `Hierarchy()` B017 lazy-load (`internal/services/viewer_service_test.go:3259` — see §3.2 divergence note).

---

## 7. Exit Gate Verification

- [x] Every requirement (`REQ-F-001`–`REQ-F-013`, `REQ-N-001`–`REQ-N-006`) is testable and traced to `epic.md` / `uat-plan.md` / `I-##` / `X-##`.
- [x] Behavior-bearing Schema Version & Reconciliation State has a closed 7-column lifecycle table (§2.1) with test-design technique specified.
- [x] Dependency discovery walked all 5 sources with inclusion/exclusion rationale per axis (§3.1).
- [x] Shipped consumer re-verification and `viewer_service.go:1170` B017 divergence cited (§3.2).
- [x] Every architecture decision references existing patterns or explains deviation (§4.4); zero contradicting tables/migrations (`TD-276` clear).
- [x] File paths listed for all production, test, and CI/Makefile changes (§4.1).
- [x] Zero TBDs in critical sections; zero material unresolved decisions requiring `Q###` (§4.6).
- [x] Cross-feature interactions (`I-01`, `I-02`, `I-03`) declared with verbatim shape sources and shared planned contract test pointers (§5).
- [x] Cross-epic integrations (`X-15`, `X-17`) declared with live-verified counterpart statuses, matching shape sources, UX/CX notes, and coverage pointers / explicit `progress.md` deferral (§6).
