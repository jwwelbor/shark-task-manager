---
feature_key: E43-F01
epic_key: E43
title: Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations — Test Plan
status: APPROVED
created: 2026-12-22
last_updated: 2026-12-22
---

# Test Plan: E43-F01 — Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations

**Created:** 2026-12-22
**Feature Spec:** [spec.md](spec.md)
**Feature Definition:** [feature.md](feature.md)
**Feature Research Report:** [research-report.md](research-report.md)
**Epic Architecture:** [architecture.md](../architecture.md)
**Epic UAT Plan:** [uat-plan.md](../uat-plan.md) (`UAT-01`, `UAT-02`, `UAT-06`; contributes to `UAT-03`, `UAT-04`, `UAT-05`)
**Contract Maps:** [E43-interaction-map.md](../E43-interaction-map.md) (`I-01`, `I-02`, `I-03`), [E43-cross-epic-map.md](../E43-cross-epic-map.md) (`X-15`, `X-17`), [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
**Testing Rules:** [CLAUDE.md](../../../../CLAUDE.md), [.claude/rules/testing/architecture.md](../../../../.claude/rules/testing/architecture.md), [.golangci-limits.yml](../../../../.golangci-limits.yml)
**Status:** APPROVED

> **Release Coupling Reminder:** `E43-F01` is **not released standalone** ahead of `E43-F02`; all four E43 features merge and ship together after E43 `integration_review`.

---

## 1. Product Critical-Path Guard (Advisory)

Checked repository paths before test planning:

- `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
- `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
- `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
- `unresolved prerequisite: docs/plan/product-critical-path.md missing`

Present global governance files:
- `docs/product/cross-epic-integration-map.md` (EXISTS, last updated `2026-12-22`)
- `docs/product/progress.md` (EXISTS, last updated `2026-12-22`)

No roadmap gate file exists in this repository; advisory notes recorded per guard without blocking test planning.

---

## 2. Spec Drift Analysis

### 2.1 Drift & Ambiguity Findings

| ID | Severity | Source Comparison | Finding | Resolution in This Test Plan |
|---|---|---|---|---|
| **D-01** | Non-blocker (minor gap) | `spec.md` §2.3 `REQ-N-004` vs. §2.4 `AC-01..AC-12` | `REQ-N-004` (parameterized SQL, no workspace `shark-tasks.db*`/`.sharkconfig.json` mutation, no auth-token logging) has no dedicated AC ID in §2.4. | Covered explicitly via **TC-014** (`AC-SEC` pseudo-AC) and the Security column of the ISO 25010 matrix. |
| **D-02** | Non-blocker (documented divergence) | `feature.md` / `uat-plan.md` UAT-02 / `E43-cross-epic-map.md` / global map vs. `spec.md` §3.2 & live code | Parent docs cite `viewer_service.go:1131,1170,2192,2291` (`Hierarchy()` and `FeatureTasks()`). Live code has `parseViewerRelationships` at `:1133`, `FeatureTasks()` at `:2192`/`:2207`/`:2295`, and enforces **B017 lazy-load** on `Hierarchy()` (`:1170`) via `internal/services/viewer_service_test.go:3259`. `E07-F39` spec/test-plan also predate the SQL view optimization. | Follows `spec.md` §3.2 formal design-divergence note: **TC-006** (`TestViewerTaskRelationships_AllNineEntityTypes`) drives `TaskRepository.ListWithViewerRelationships`, `TaskRepository.ListByFeatureWithViewerRelationships` → `ViewerService.FeatureTasks()`, and `parseViewerRelationships`, and asserts `viewer_service_test.go:3259` stays green unchanged. Parent-map doc hygiene stays a non-blocking follow-up. |
| **D-03** | Non-blocker (stale label) | `spec.md` §6 vs. live Shark | `spec.md` §6 lists `E43-F01` as `specification`; live Shark status read during test planning is `test_planning`. | Live statuses recorded verbatim in §§7–8 below (`E43-F02..F04`: `draft`; `E44`/`E44-F01..F03`: `draft`; `E07-F39`/`E27-F02`: `completed`). |
| **D-04** | Non-blocker (test precision) | `spec.md` §2.4 `AC-01` & `AC-12` | `AC-01` says "normalized `sqlite_master` tables, indexes, triggers, and views match identically" without specifying exact SQL normalization rules. `AC-12` references `TestInitImmediateDB_SettingsAndSchemaVersion36`, which already asserts `CurrentSchemaVersion` (not literal `36`) at `internal/db/sqlite_dsn_test.go:46`. | **TC-004** specifies exact deterministic normalization rules (strip `IF NOT EXISTS`, collapse whitespace, trim trailing `;`, exclude `sqlite_sequence` and `sqlite_autoindex_*`, sort `(type, name, normalized_sql)`). **TC-015** confirms `sqlite_dsn_test.go:46` passes at `37` without renaming (rename owned by `E43-F03`). |
| **D-05** | Non-blocker (stale comment) | `internal/db/db_test.go:273` vs. `spec.md` §2.2 `REQ-F-001` | Comment in `TestMigration_EntityNotesNoteTypeConstraint` says `(task_notes is renamed to task_notes_backup after migration)`, contradicting v37 removal of `task_notes_backup`. | **TC-004** verifies `task_notes_backup` is absent on both fresh and upgraded DBs and flags the comment cleanup during implementation. |

### 2.2 Traceability Matrix (PRD/Spec → AC → Test Cases)

| Spec Requirement | Epic / UAT / Contract Source | AC | Test Cases | Covered? |
|---|---|---|---|---|
| **REQ-F-001** Clean baseline Schema v37 DDL (`task_history` + 3 v36 indexes, 10-col `entity_history`, 5 compat views, omit legacy tables) | `epic.md` §2.1, `architecture.md` §3.1, `UAT-01`, `X-15` | AC-01 | TC-004, TC-005 | Yes |
| **REQ-F-002** Ordered versioned migrations (`version > current`), `sqlExecutor` (no `MaxOpenConns(0)`), retire `runPreQuestionMigrations`, drop legacy tables, `CurrentSchemaVersion = 37` | `epic.md` §2.1/§2.3, ADR-001, `UAT-01`, `UAT-06`, `I-02` | AC-01, AC-07, AC-08 | TC-004, TC-010, TC-011, TC-015 | Yes |
| **REQ-F-003** Complete polymorphic `AFTER DELETE` triggers (80 triggers; `'change'` vs `'change_card'`) | `epic.md` §2.1, ADR-002, `UAT-02` | AC-02 | TC-005, TC-012 | Yes |
| **REQ-F-004** `change_cards` FK rebuild (`ON DELETE SET NULL`) + dynamic view drop/recreate | `epic.md` §2.1, `architecture.md` §3.2, `UAT-02` | AC-03 | TC-005, TC-006a, TC-012 | Yes |
| **REQ-F-005** `viewer_task_relationships` 9-type parity (`taskDisplayRelationshipEntities` stays at 7) | `epic.md` §2.1, `architecture.md` §3.2, `UAT-02`, `X-17` | AC-04 | TC-006, TC-012, TC-016 | Yes |
| **REQ-F-006** Shared `WITH RECURSIVE` 1-to-1 `UnmatchedTaskHistoryQuery` CTE | `epic.md` §2.2, `architecture.md` §3.3, `UAT-01`, `UAT-03`, `I-01` | AC-05 | TC-001, TC-007, TC-012, TC-013 | Yes |
| **REQ-F-007** Exported `BackfillTaskHistoryToEntityHistory` helper (verbatim + idempotent) | `epic.md` §2.2, ADR-003, `UAT-01`, `UAT-03`, `I-01` | AC-05 | TC-001, TC-007, TC-012 | Yes |
| **REQ-F-008** Dual startup reconciliation seams (`ApplySchemaIfNeeded` + `ApplySchemaAndMigrations`, `"no such table: "` check) | `architecture.md` §3.1/§3.3, `UAT-03`, `I-01`, `I-02` | AC-06 | TC-001, TC-008, TC-009, TC-012 | Yes |
| **REQ-F-009** Warm fast-path `<= 2` schema/health queries | `epic.md` §2.3, `architecture.md` §3.1/§4.1, `UAT-04`, `I-02` | AC-07 | TC-002, TC-010 | Yes |
| **REQ-F-010** Fresh-vs-upgraded `sqlite_master` parity & `PRAGMA integrity_check` / `foreign_key_check` | `epic.md` §2.1, `UAT-01` | AC-01 | TC-004, TC-012 | Yes |
| **REQ-F-011** `configureConnectionPool` placement & v37 constant test alignment | `feature.md`, `architecture.md` §4.1, `I-02`, `I-03` | AC-12 | TC-002, TC-003, TC-015 | Yes |
| **REQ-F-012** Dual-backend live `sqld 0.24.32` CI & Makefile harness (zero `t.Skip`, fail-fast) | `feature.md`, `architecture.md` §5, `UAT-01` | AC-10 | TC-012 | Yes |
| **REQ-F-013** Shipped `X-17` consumer re-verification (`repository_list.go`, `FeatureTasks`, `parseViewerRelationships`, B017 `Hierarchy`) | `feature.md`, `uat-plan.md` UAT-02, `X-17` | AC-04 | TC-006 | Yes |
| **REQ-N-001** File length `<= 500` LOC, `gocyclo <= 10`, `funlen <= 50`, nesting `<= 4` | `architecture.md` §1, `UAT-06` | AC-09 | TC-017 | Yes |
| **REQ-N-002** Warm query budget `<= 2` & CTE `EXPLAIN QUERY PLAN` `< 500 ms` (5,000 rows) | `architecture.md` §5, `UAT-04` | AC-07, AC-11 | TC-010, TC-013 | Yes |
| **REQ-N-003** Individual-statement DDL for libSQL/Turso; no `MaxOpenConns(0)` | `architecture.md` ADR-001/§5 | AC-07, AC-10 | TC-010, TC-012 | Yes |
| **REQ-N-004** Parameterized SQL, no workspace DB/config mutation, no token logging | `CLAUDE.md`, `uat-plan.md` §4 | *(D-01: AC-SEC)* | TC-014 | Yes |
| **REQ-N-005** N-1 binary rollback safety (`task_history` + 3 indexes, `'change_card'`, 10-col `entity_history`) | `epic.md` §2.2, ADR-002/003 | AC-01, AC-02, AC-05 | TC-004, TC-005, TC-007 | Yes |
| **REQ-N-006** Universal quality gate (`fmt`, `lint`, `test`, `test-bench`, `test-sqld`) | `CLAUDE.md`, `UAT-06` | AC-09, AC-10 | TC-012, TC-017 | Yes |

### 2.3 Acceptance Criteria Quality Check

All 12 ACs in `spec.md` §2.4 are unambiguous, testable, traceable, and specify concrete outputs (`0` rows, `<= 2` queries, `37`, `10` columns, `80` triggers, `0.0..2.05s` window, `< 500 ms`, exit `0`). Negative cases and failure/recovery paths are explicitly enumerated in the §4 test cases below (no open-ended "must be robust/immutable" assertions).

---

## 3. ISTQB Technique Application & State-Space Selection

### 3.1 Technique Matrix (per AC)

| AC | Technique(s) Applied | Test Cases Generated | Rationale |
|---|---|---|---|
| **AC-01** | State Transition + Equivalence Partitioning | TC-004, TC-008, TC-009 | Covers `uninitialized` (fresh v37) vs. `v36` (populated upgrade) vs. `v37_healthy` (idempotent re-run) plus `sqlite_master` parity, `task_history` 3 indexes, 10-col `entity_history`, and absence of legacy tables. |
| **AC-02** | Equivalence Partitioning + State-Addition Regression | TC-005, TC-016 | Enumerates all 9 parent entity tables × 9 polymorphic tables (8 for `sprint_assignments`), `'change'` vs `'change_card'` split, SQL FK cascade on `sprints`, and zero-orphan negative assertion for sibling rows. |
| **AC-03** | Decision Table + State Transition | TC-006a | Tests deleting each FK parent (`epic_id`, `feature_id`, `related_task_id`) independently while verifying non-deleted FK columns remain set and `change_card` row survives; includes skip-if-already-`ON DELETE SET NULL` and rollback-on-error cases. |
| **AC-04** | Contract Surface Enumeration + State-Addition Regression | TC-006, TC-016 | Drives every production caller (`ListWithViewerRelationships`, `ListByFeatureWithViewerRelationships` → `FeatureTasks()`, `parseViewerRelationships`, B017 `Hierarchy()` guard) across all 9 `models.ValidEntityTypes` × 2 directions (`outgoing`/`incoming`) plus empty `'[]'`. |
| **AC-05** | Decision Table + Boundary Value Analysis (BVA) | TC-001, TC-007 | Exhausts all 7 rows of the `UnmatchedTaskHistoryQuery` pairing decision table (`spec.md` §4.2.4) and exact timestamp boundaries (`-0.001s`, `0.0s`, `0.123s`, `2.0s`, `2.05s`, `2.051s`), `NULL`/`''` `old_status`, orphan `task_id`, duplicate multiplicity, and tail guard. |
| **AC-06** | State Transition + Decision Table + Failure Injection | TC-001, TC-008, TC-009 | Exercises every state in `spec.md` §2.1 closed lifecycle table across both `ApplySchemaIfNeeded` and `ApplySchemaAndMigrations`, including missing-table (`"no such table: "`) vs. transient/network error distinction and rollback recovery. |
| **AC-07** | Boundary Value Analysis (BVA) + State Transition | TC-002, TC-010 | Tests exact warm-path query budget (`<= 2` queries on `v37_healthy`, `0` DDL) and strict `MaxOpenConns(1)` boundary (no `MaxOpenConns(0)` uncapping deadlock). |
| **AC-08** | State Transition + Equivalence Partitioning | TC-011 | Covers `legacy_v0_to_v28` (`initPreQuestionDatabase` v28 without `runPreQuestionMigrations`) and `legacy_v29_to_v35` (v29–v35 fixtures, ensuring only `version > current` executes). |
| **AC-09** | Static Gate / Boundary Value Analysis | TC-017 | Checks hard numeric thresholds (`<= 500` LOC, `gocyclo <= 10`, `funlen <= 50`, nesting `<= 4`) and zero failures across `fmt`/`lint`/`test`/`test-bench`. |
| **AC-10** | Contract Surface Enumeration + Negative Path | TC-012 | Executes parity, trigger, FK rebuild, view, CTE counterexamples, and `"no such table: "` check live on `sqld 0.24.32` with zero `t.Skip`, plus negative test asserting missing `sqld` exits non-zero. |
| **AC-11** | Boundary Value Analysis (Performance) | TC-013 | Tests multi-thousand-row fixture (`5,000` `task_history` + `5,000` `entity_history`), verifies `EXPLAIN QUERY PLAN` index usage and `< 500 ms` execution. |
| **AC-12** | Equivalence Partitioning | TC-015 | Verifies `CurrentSchemaVersion == 37` in `TestMigration_SchemaVersion`, `TestInitImmediateDB_SettingsAndSchemaVersion36`, and `TestMigration_EntityClaimsAddHarness_*`. |
| **REQ-N-004 (D-01)** | Attack-Class Enumeration | TC-014 | Checks SQL-injection-prone string interpolation (special chars in keys/notes), workspace DB/config isolation, and absence of auth-token leakage in error strings. |

### 3.2 Closed Lifecycle Table Coverage (`spec.md` §2.1 — State-Space Discipline)

Per `skills/quality/workflows/state-space-coverage.md#technique-selection-from-state-shape`, the Schema Version & Reconciliation State is covered via **State Transition + Decision Table** across all 8 states, all cross-entity axes (`I-01`, `I-02`, `I-03`, `X-15`, `X-17`), invalid transitions, failure/recovery, and state-addition regressions:

| Closed-Table State | Valid Transition Test | Invalid Transition Test (rejected / must not happen) | Failure / Recovery Test | Cross-Entity Axis |
|---|---|---|---|---|
| `uninitialized` | **TC-004**, **TC-008** (fresh DB → `v37_healthy`) | Must not run legacy `ALTER TABLE` v0–v36 steps over empty DB (**TC-008**) | Fault during DDL leaves `schema_version` unset; retry succeeds (**TC-009**) | `I-02`, `I-03` |
| `legacy_v0_to_v28` | **TC-011** (v28 `initPreQuestionDatabase` → `v37_healthy`) | Must not jump to `37` skipping v29–v36 or replay `<= current` (**TC-011**) | Injected failure mid-upgrade keeps `max(version) <= 28`; retry resumes (**TC-009**) | `X-15` |
| `legacy_v29_to_v35` | **TC-011** (v34/v35 fixtures → `v37_healthy`) | Must not skip v36 `entity_claims` harness columns or delete `task_history` (**TC-011**) | Failing tx rolls back; `max(version)` unchanged (**TC-009**) | `X-15` |
| `v36` | **TC-004**, **TC-005**, **TC-006a** (v36 → `v37_healthy`) | Must not skip backfill, drop `task_history`/3 indexes, or leave `task_notes_backup`/`task_relationships` (**TC-004**, **TC-007**) | Tx rollback restores pre-v37 `change_cards` & `schema_version = 36`; retry succeeds (**TC-006a**, **TC-009**) | `I-01`, `X-17` |
| `v37_drifted_structural` | **TC-008** (dropped view / legacy rel table / missing FTS or `advance_guard_consumptions` → `v37_healthy`) | Must not return `(applied=false, nil)` when drifted (**TC-008**) | Repair error rolls back and returns wrapped error; next open re-detects drift (**TC-009**) | `I-02` |
| `v37_drifted_history` | **TC-001**, **TC-008** (unmatched `th` rows OR missing `task_history`/`entity_history`/`tasks` → `v37_healthy`) | Must not skip backfill due to `version >= 37` or double-insert dual-written pairs (**TC-001**, **TC-008**) | Rollback leaves both tables unchanged; retry converges idempotently (**TC-009**) | `I-01` |
| `v37_healthy` | **TC-002**, **TC-010** (warm open stays `v37_healthy`, `applied=false`, `<= 2` queries) | Must not execute DDL, replay migrations, or return `applied=true` (**TC-010**) | Transient query error returns error without mutating `schema_version` (**TC-009**) | `I-02`, `I-03` |
| `migration_failed` | **TC-009** (returns wrapped error; next open re-classifies and recovers) | Must not swallow error or advance `schema_version` to `37` (**TC-009**) | Uncommitted tx rolled back; DB file preserved; retry succeeds (**TC-009**) | `I-01`, `I-02` |

**State-addition regression checks (TC-016):**
1. Iterating `models.ValidEntityTypes` asserts `viewerTaskRelationshipEntities` AND the trigger generator cover every registered entity type — adding a 10th `EntityType` fails tests immediately unless mapped.
2. Iterating expected `schemaHealthQuery` keys asserts `needsSchemaRepair` handles every emitted key without silently falling through.
3. Asserting ordered `versionedMigrations` slice has strictly increasing versions ending at `CurrentSchemaVersion` catches a forgotten registration or version bump.

---

## 4. ISO 25010 Coverage Matrix

Every cell is deliberately populated (`✅ TC-XXX` or justified `N/A`). No blank cells.

| AC | Functional | Performance | Compat | Usability | Reliability | Security | Maintainability | Portability |
|---|---|---|---|---|---|---|---|---|
| **AC-01** | ✅ TC-004 | N/A (DDL one-time) | ✅ TC-004 (N-1 `task_history` + 3 indexes) | N/A (internal DDL) | ✅ TC-004 (idempotent + integrity checks) | N/A (no auth/user input) | ✅ TC-017 (modular `baseline_*.go`) | ✅ TC-012 (SQLite + `sqld`) |
| **AC-02** | ✅ TC-005 | N/A (single-row delete) | ✅ TC-005 (`'change_card'` preserved) | N/A (triggers internal) | ✅ TC-005 (zero orphans) | N/A (static DDL literals) | ✅ TC-016 (table-driven generator) | ✅ TC-012 (SQLite + `sqld`) |
| **AC-03** | ✅ TC-006a | N/A (one-time rebuild) | ✅ TC-006a (views/indexes preserved) | N/A (schema internal) | ✅ TC-006a (tx rollback on error) | N/A (no external input) | ✅ TC-017 (`migration_v37.go <= 500`) | ✅ TC-012 (SQLite + `sqld`) |
| **AC-04** | ✅ TC-006 | ✅ TC-006 (no N+1; B017 lazy-load preserved) | ✅ TC-006 (`X-17`: `E07-F39`/`E27-F02` shape) | N/A (JSON API unchanged) | ✅ TC-006 (non-null `[]`) | ✅ TC-014 (key escaping/parameterized) | ✅ TC-016 (single slice vs `ValidEntityTypes`) | ✅ TC-012 (SQLite + `sqld`) |
| **AC-05** | ✅ TC-001, TC-007 | ✅ TC-013 (`< 500 ms` 5k rows) | ✅ TC-007 (10-col `entity_history`, N-1) | N/A (SQL CTE) | ✅ TC-007 (idempotent retry) | N/A (parameterized / internal) | ✅ TC-001 (single shared CTE const) | ✅ TC-012 (SQLite + `sqld`) |
| **AC-06** | ✅ TC-008 | N/A (covered by AC-07) | ✅ TC-008 (`skip_migrations` true/false) | ✅ TC-009 (wrapped contextual errors) | ✅ TC-008, TC-009 (fault/rollback recovery) | N/A (no privilege boundary) | ✅ TC-017 (`health.go`/`history_reconcile.go`) | ✅ TC-012 (SQLite + `sqld`) |
| **AC-07** | ✅ TC-002, TC-010 | ✅ TC-010 (`<= 2` warm queries) | ✅ TC-010 (Turso + SQLite fast path) | N/A (startup internal) | ✅ TC-010 (`MaxOpenConns(1)` no deadlock) | N/A (no auth/user input) | ✅ TC-017 (`executor.go` removes hack) | ✅ TC-012 (local + libSQL) |
| **AC-08** | ✅ TC-011 | N/A (one-time upgrade) | ✅ TC-011 (v28–v35 upgrades) | N/A (internal migration) | ✅ TC-009 (tx rollback on failure) | N/A (no external input) | ✅ TC-011 (`runPreQuestionMigrations` removed) | N/A (SQLite fixture upgrade; `sqld` covered in TC-012) |
| **AC-09** | N/A (static gate) | N/A (static gate) | ✅ TC-017 (`make test-bench` `X-06..X-14`) | N/A (CI output) | N/A (static gate) | N/A (static gate) | ✅ TC-017 (LOC/gocyclo/funlen/nesting) | ✅ TC-017 (`go test` + CI) |
| **AC-10** | ✅ TC-012 | N/A (CI target) | ✅ TC-012 (`sqld 0.24.32` exact version) | ✅ TC-012 (clear fail-fast missing-binary msg) | ✅ TC-012 (no silent `t.Skip`) | ✅ TC-014 (no token echo; SHA-256 CI pin) | ✅ TC-012 (reusable harness helper) | ✅ TC-012 (Linux CI + local binary) |
| **AC-11** | N/A (plan/perf) | ✅ TC-013 (index usage, `< 500 ms`) | N/A (SQLite planner) | N/A (internal query) | N/A (read-only query) | N/A (synthetic fixture) | ✅ TC-013 (automated regression test) | N/A (SQLite planner; `sqld` correctness in TC-012) |
| **AC-12** | ✅ TC-015 | N/A (constant check) | ✅ TC-015 (`F03` rename deferred cleanly) | N/A (unit test) | N/A (unit test) | N/A (unit test) | ✅ TC-015 (pool helper extracted) | N/A (Go unit test) |
| **REQ-N-004 (D-01)** | ✅ TC-014 | N/A | N/A | N/A | ✅ TC-014 (isolated temp DBs) | ✅ TC-014 (SQLi, DB safety, secret hygiene) | ✅ TC-014 (code inspection/static check) | N/A (repo-wide rules) |

### Coverage Gaps
- **None blocking.** Minor note: `EXPLAIN QUERY PLAN` latency threshold (`< 500 ms` in **TC-013**) is measured on local SQLite (not remote HTTP `sqld` round trips, which depend on CI runner CPU/network); `sqld` functional correctness on the exact same CTE is verified in **TC-012**.

---

## 5. Observability Design

`internal/db/` is a low-level persistence package with no Prometheus/OTel meter dependency today. Per `spec.md` §4.3 and `nonfunctional-coverage-and-observability.md`, pure-internal DDL/CTE helpers are marked appropriately while error/boundary paths require structured wrapped errors and clear diagnostic output:

| Behavior | Metric | Log | Trace span | Alert threshold | Test assertion |
|---|---|---|---|---|---|
| `ApplySchemaIfNeeded` warm fast path vs. repair | internal — no metric (library package; query count asserted via SQL driver spy) | internal — returns `(applied bool, err error)` to caller (`dbinit`/CLI) | internal — no OTel dependency in `internal/db/` | N/A | **TC-002**, **TC-010** assert `applied=false`, `<= 2` queries on healthy v37; `applied=true` on drift |
| `needsSchemaRepair` error classification (`"no such table: "` vs. transient) | internal — no metric | Error wrapped with `"failed to read schema health: %w"` preserving root cause on non-table errors | internal — no OTel span | N/A | **TC-009** asserts `errors.Is`/`errors.Unwrap` preserves injected error and message includes `"failed to read schema health"` |
| `ApplySchemaAndMigrations` / `migrateV37` failure | internal — no metric | Error wrapped with failing step/migration name & version (`%w`), e.g. `"migration v37 (...) failed: %w"` | internal — no OTel span | N/A | **TC-009** asserts returned error names the failing migration/step and wraps underlying SQL error |
| `BackfillTaskHistoryToEntityHistory` execution | Return value `(inserted int64, err error)` | internal — caller/log may record inserted count; errors wrapped with `%w` | internal — no OTel span | N/A | **TC-001**, **TC-007** assert exact `inserted` count (`1`, `0`, etc.) and `0` on idempotent retry |
| `change_cards` FK rebuild | internal — no metric | Error wrapped with failing rebuild step (view drop, copy, rename, index/trigger/view recreate) | internal — no OTel span | N/A | **TC-006a** asserts tx rollback and descriptive error on simulated rebuild failure |
| `make test-sqld` harness missing binary | N/A (build/CI script) | stderr prints explicit message naming `SHARK_SQLD_BIN`, `/home/jwwel/.turso/sqld`, and `PATH` lookup failure | N/A | CI fails hard (exit `1`) | **TC-012** negative subtest asserts non-zero exit + clear stderr diagnostic with no `t.Skip` |

**Implementation hook:** Developer MUST wrap errors with step/version context and `%w` in `health.go`, `migrations.go`, `migration_v37.go`, and `history_reconcile.go`, and emit explicit stderr diagnostics when `sqld` is absent in `Makefile` `test-sqld`.

---

## 6. Caller-Path Contracts (Step 5.8)

Every runtime test case drives the **real production caller signature** — no helper-only signatures that production never calls.

| TC | Production entrypoint | Lowest mock seam | Forbidden mocks | Counter-factual |
|---|---|---|---|---|
| **TC-001** (`I-01`) | `db.ApplySchemaIfNeeded(sqlDB)` and `db.ApplySchemaAndMigrations(sqlDB)` (plus exported `db.BackfillTaskHistoryToEntityHistory(sqlDB)` and `db.UnmatchedTaskHistoryQuery`) | Real SQLite (`modernc.org/sqlite` temp file) & real `sqld 0.24.32` | Do NOT mock `UnmatchedTaskHistoryQuery`, `BackfillTaskHistoryToEntityHistory`, or `needsSchemaRepair`; do NOT pre-delete `task_history` rows | Removing reconciliation from either `ApplySchemaIfNeeded` or `ApplySchemaAndMigrations` (or adding metadata cols to the CTE key) leaves missing rows or double-inserts blank-metadata dual writes on the already-v37 fixture. |
| **TC-002** (`I-02`) | `db.InitImmediateDB(dbPath)` + `db.ApplySchemaIfNeeded(sqlDB)` (and `configureConnectionPool` via `InitImmediateDB` / `SQLiteDriver.Connect`) | Instrumented `database/sql/driver` wrapper counting SQL queries over real SQLite | Do NOT mock `getSchemaVersion` or `schemaHealthQuery`; do NOT call `createSchema` directly | Adding a 3rd health query, replaying DDL when `version >= 37`, or returning `applied=true` on a healthy v37 DB fails the `<= 2` query / `applied=false` assertion. |
| **TC-003** (`I-03`) | `db.InitImmediateDB(dbPath)` | Real SQLite temp file | Do NOT substitute hand-written `CREATE TABLE` SQL instead of `InitImmediateDB` | If `InitImmediateDB` fails to create triggers, `entity_history`, or `work_sessions` at v37, cascade-delete and schema assertions fail immediately. |
| **TC-004** (AC-01) | `db.InitImmediateDB(freshPath)` and `db.ApplySchemaAndMigrations(v36DB)` / `db.ApplySchemaIfNeeded(v36DB)` | Real SQLite temp file | Do NOT compare un-normalized raw SQL strings or skip `task_history` index checks | Omitting `idx_task_history_rejection_reason` from baseline DDL, leaving `task_notes_backup`/`task_relationships` after upgrade, or altering `entity_history` column count breaks the exact parity diff. |
| **TC-005** (AC-02) | `db.InitImmediateDB(dbPath)` + SQL `DELETE FROM <parent_table> WHERE id = ?` (with `_foreign_keys=on`) | Real SQLite temp file (and `sqld 0.24.32` in TC-012) | Do NOT invoke repository-layer soft/manual delete helpers instead of SQL parent `DELETE` | Any missing trigger across the 9×8 + 8 matrix, or checking `'change_card'` instead of `'change'` on non-sprint tables (or vice versa), leaves orphan child rows > 0. |
| **TC-006a** (AC-03) | `db.ApplySchemaAndMigrations(v36DB)` + SQL `DELETE FROM epics/features/tasks` (and injected rebuild failure) | Real SQLite temp file | Do NOT rebuild `change_cards` via test helper instead of `migrateV37` | Missing `ON DELETE SET NULL`, dropping `task_display_data` without recreating it, or failing to recreate any of the 5 indexes/`change_cards_updated_at`/triggers causes FK errors or missing schema objects. |
| **TC-006** (`X-17`, AC-04) | `taskrepo.NewTaskRepository(dbconn.NewDB(sqlDB)).ListWithViewerRelationships(ctx)`, `services.NewViewerService(...).FeatureTasks(ctx, ...)`, `parseViewerRelationships(raw)`, and existing `viewer_service_test.go:3259` (`Hierarchy`) | Real SQLite temp file for `ListWithViewerRelationships` & `FeatureTasks`; existing mock repo in `viewer_service_test.go:3259` for B017 | Do NOT query `viewer_task_relationships` directly in isolation (must drive `repository_list.go` → `viewer_service.go`); do NOT mock `taskRepo` in the `FeatureTasks` live test | If `viewer_task_relationships` still checks `'change_card'` or omits `tech_debt`/`question`/`idea`/`sprint`, `FeatureTasks` returns empty/missing `entity_key` values; if `parseViewerRelationships` returns `nil`, JSON emits `null` instead of `[]`. |
| **TC-007** (AC-05) | `db.ApplySchemaIfNeeded(sqlDB)`, `db.BackfillTaskHistoryToEntityHistory(sqlDB)`, and raw execution of exported `db.UnmatchedTaskHistoryQuery` | Real SQLite temp file (and `sqld` in TC-012) | Do NOT rewrite a copy of the CTE inside the test; must import and execute `db.UnmatchedTaskHistoryQuery` verbatim | A buggy CTE using `INNER JOIN tasks`, `NOT IN`, metadata equality, missing `LAST_VALUE` frame, or backward timestamp window fails at least one of the 8 counterexample cases. |
| **TC-008** (AC-06) | `db.ApplySchemaIfNeeded(sqlDB)` and `db.ApplySchemaAndMigrations(sqlDB)` (also exercising `dbinit.Init` via `skip_migrations` modes where applicable or direct `db` seams) | Real SQLite temp file (and `sqld` in TC-012) | Do NOT call `migrateV37` directly when testing already-v37 drift | Returning `applied=false` on missing view/FTS/legacy table/unmatched `task_history` or skipping reconciliation when `currentVersion >= 37` leaves the DB drifted. |
| **TC-009** (AC-06/§2.1) | `db.ApplySchemaIfNeeded(sqlDB)` and `db.ApplySchemaAndMigrations(sqlDB)` | Fault-injecting `database/sql/driver` wrapper for transient/network errors; real SQLite partial/corrupt fixture for `"no such table: "` | Do NOT mock `needsSchemaRepair` return values | Swallowing a transient error or classifying it as `needsRepair=true` hides real outages; failing to roll back leaves partial DDL or bumps `schema_version` to `37`. |
| **TC-010** (AC-07) | `db.ApplySchemaIfNeeded(sqlDB)` with `sqlDB.SetMaxOpenConns(1)` and query-counting driver | Instrumented `database/sql/driver` over real SQLite | Do NOT leave `MaxOpenConns` at default `25` or `0` for the deadlock test | Any migration helper calling `tableExistsInDB(db, ...)` inside an open tx deadlocks under `MaxOpenConns(1)`; any 3rd health query breaks the `<= 2` warm budget. |
| **TC-011** (AC-08) | `initPreQuestionDatabase` → `db.InitImmediateDB` / `db.ApplySchemaAndMigrations` on v28, v34, v35 fixtures | Real SQLite temp files | Do NOT construct fixtures with `runPreQuestionMigrations` (symbol must not exist) | If a migration runs when `version <= current` or skips `version > current` (e.g., v36 `entity_claims` harness columns), fixture assertions fail. |
| **TC-012** (AC-10) | `make test-sqld` launching ephemeral `/home/jwwel/.turso/sqld` (or `$SHARK_SQLD_BIN`) over HTTP with `libsql-client-go` | None — real `sqld 0.24.32` subprocess | Do NOT use `t.Skip` when `sqld` is missing; do NOT substitute `modernc.org/sqlite` | Multi-statement `BEGIN...END` trigger blocks, incompatible CTE syntax, or differing `"no such table: "` messages fail live on `sqld 0.24.32`. |
| **TC-013** (AC-11) | `EXPLAIN QUERY PLAN` + execution of exported `db.UnmatchedTaskHistoryQuery` | Real SQLite temp file with `5,000` `task_history` + `5,000` `entity_history` rows | Do NOT test on tiny `< 100`-row tables where full scan looks fast | Dropping/bypassing `idx_entity_history_lookup`/`idx_entity_history_entity_time` or `idx_task_history_task_id` causes nested full scans / `>= 500 ms` latency. |
| **TC-014** (`REQ-N-004`) | `db.InitImmediateDB` + `taskrepo`/`viewer_task_relationships` with special-char keys + static grep/audit over changed `internal/db/` files | Real SQLite temp file + repo file audit | Do NOT run tests against workspace `shark-tasks.db` | String-interpolated SQL breaks or executes injected syntax; unisolated test mutates workspace DB or `.sharkconfig.json`; error formatting exposes auth tokens. |
| **TC-015** (AC-12) | `TestMigration_SchemaVersion`, `TestInitImmediateDB_SettingsAndSchemaVersion36`, `TestMigration_EntityClaimsAddHarness_*` | Real SQLite temp file | Do NOT rename `TestInitImmediateDB_SettingsAndSchemaVersion36` (owned by `E43-F03`) | Stale `36` assertion fails once `CurrentSchemaVersion` is bumped to `37`. |
| **TC-016** (state-add) | Internal — directly verifies `viewerTaskRelationshipEntities`, trigger matrix generator, `versionedMigrations`, and `schemaHealthQuery` exhaustiveness *(justified: compile-time schema definition invariants have no higher caller)* | n/a | n/a | Adding a new `models.EntityType` or `schemaHealthQuery` key without updating the corresponding mapping fails the test immediately. |
| **TC-017** (AC-09) | `make fmt && make lint && make test && make test-bench && make check-file-length BASELINE=<base>` | None — real repository gates | Do NOT pass `--no-verify` or narrow `lint` to exclude `internal/db/` | Any file `> 500` LOC, `gocyclo > 10`, `funlen > 50`, nesting `> 4`, or benchmark contract regression fails the gate. |

---

## 7. Cross-Feature Contract Tests (`I-##`)

All rows match [E43-interaction-map.md](../E43-interaction-map.md) and [spec.md](spec.md) §5 verbatim. All intra-epic rows use `gate_mode: live`. `I-04` (`E43-F02 → E43-F04`) is not touched by `E43-F01`.

| I-## | Producer (live status) | Consumer (live status) | Gate Mode | Shape Source | Contract Test Pointer | Shared TC |
|---|---|---|---|---|---|---|
| **I-01** | `E43-F01` (`test_planning`) | `E43-F02` (`draft`) | `live` | `architecture.md#33-history-consolidation-and-sprint-analytics-contract` | `tests/contracts/e43_interactions_test.go#TC-001` | **TC-001** (`TestTC001_I01UnmatchedTaskHistoryCTEAndReconciliation`) |
| **I-02** | `E43-F01` (`test_planning`) | `E43-F03` (`draft`) | `live` | `architecture.md#41-unified-config-loader-backend-registry-and-turso-pool` | `tests/contracts/e43_interactions_test.go#TC-002` | **TC-002** (`TestTC002_I02WarmFastPathAndPoolContract`) |
| **I-03** | `E43-F01` (`test_planning`) | `E43-F04` (`draft`) | `live` | `architecture.md#42-repository-error-contract-and-co-located-test-layout` | `tests/contracts/e43_interactions_test.go#TC-003` | **TC-003** (`TestTC003_I03CleanV37BaselineForSubpackages`) |

- Shared single-test rule: producer (`E43-F01`) creates `tests/contracts/e43_interactions_test.go` with `TC-001`, `TC-002`, and `TC-003`; consumers (`E43-F02`, `E43-F03`, `E43-F04`) extend/reference these exact TCs — no twin tests.
- All three assertions verify the exact documented shape source (not just that a call returned `nil`).

---

## 8. Cross-Epic Integration Tests (`X-##`)

All rows match [E43-cross-epic-map.md](../E43-cross-epic-map.md), [docs/product/cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md), and [spec.md](spec.md) §6 verbatim. `X-16` belongs to `E43-F02` and is not touched by `E43-F01`.

| X-## | Producer(s) (live status) | Consumer(s) (live status) | Gate Mode | Contract / Shape Source | Test Coverage Pointer / TC | Deferral / Staged Metadata |
|---|---|---|---|---|---|---|
| **X-15** | `E43-F01` (`test_planning`), `E43-F02` (`draft`), `E43-F03` (`draft`), `E43-F04` (`draft`) | `E44` (`draft`) — activation owners `E44-F01`, `E44-F02`, `E44-F03` (`draft`) | `contract-only` (staged cross-epic handoff) | `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2` | Producer (`E43-F01` share): `uat-plan.md` `UAT-01`, `UAT-02`, `UAT-06` → **TC-004**, **TC-005**, **TC-006a**, **TC-012**, **TC-017**. Consumer: **deferred** to `E44-F01..F03` test planning. | **Closure key:** `X-15-E44-persistence-consumer-contract-coverage`<br>**Activation owners:** `E44-F01`, `E44-F02`, `E44-F03`<br>**Shared-contract evidence:** `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`<br>**Review basis:** Producer artifacts (`E43` `epic.md`, `architecture.md`, `uat-plan.md` `UAT-01–UAT-06`) plus consumer declarations (`Consumes: X-15` in `E44-F01..F03` `feature.md`), logged in [docs/product/progress.md](../../../product/progress.md) (`2026-12-22` Decision log). |
| **X-17** | `E43-F01` (`test_planning`) — producer & live shipped-consumer re-verification owner | `E07-F39` (`completed`, AC-5 `TC-5.1`–`TC-5.5`), `E27-F02` (`completed`, `Hierarchy`, `FeatureTasks`) | `live` | `E43 architecture.md §3.2; E07-F39 spec.md AC-5 & test-plan.md TC-5.1–TC-5.5; E27-F02 spec.md (Hierarchy, FeatureTasks)` | `tests/contracts/e43_interactions_test.go#TestViewerTaskRelationships_AllNineEntityTypes` (**TC-006**) + `internal/services/viewer_service_test.go:3259` unchanged | No deferral — live shipped-consumer re-verification executed by `E43-F01`. See **D-02** / `spec.md` §3.2 for B017 `Hierarchy()` divergence citation. |

---

## 9. Acceptance Test Cases (AC Test Matrix)

### TC-001: `[I-01]` Shared `UnmatchedTaskHistoryQuery` CTE & Dual Reconciliation Seams
- **Location:** `tests/contracts/e43_interactions_test.go#TC-001` (`TestTC001_I01UnmatchedTaskHistoryCTEAndReconciliation`)
- **Feature Requirement:** `REQ-F-006`, `REQ-F-007`, `REQ-F-008` (`AC-05`, `AC-06`); `I-01` (`architecture.md#33-history-consolidation-and-sprint-analytics-contract`)
- **Technique Applied:** Decision Table + State Transition + Contract Surface Enumeration
- **ISO 25010 Characteristic(s):** Functional Suitability, Reliability, Maintainability
- **Caller-Path Contract:** See §6 row `TC-001`.
- **Preconditions:** Fresh v37 DB initialized via `db.InitImmediateDB` (`schema_version = 37`); seed one epic/feature/task plus synthetic `task_history` rows appended *after* v37 (simulating intervening legacy writes): (a) close repeated transition `review→development @ 00:00:00`, `development→review @ 00:00:01` in `entity_history`, plus those two AND missing `review→development @ 00:00:01` in `task_history`; (b) dual-written pair with blank `task_history` metadata (`agent=''`, `notes=''`, `forced=0`, `rejection_reason=NULL`) at `00:00:05` vs. populated `entity_history` at `00:00:06.001+00:00`.
- **Input:**
  - Subtest A: call `db.ApplySchemaIfNeeded(sqlDB)`.
  - Subtest B: fresh clone of the same already-v37 fixture; call `db.ApplySchemaAndMigrations(sqlDB)`.
  - Subtest C: call `db.BackfillTaskHistoryToEntityHistory(sqlDB)` again immediately after repair.
- **Expected Output:**
  - Subtest A returns `(applied: true, err: nil)`; `SELECT COUNT(*) FROM (<db.UnmatchedTaskHistoryQuery>)` == `0`; total `entity_history` task rows for case (a) == `3` (missing `00:00:01` row copied verbatim); case (b) retains exactly `1` logical `entity_history` row (no duplicate insert).
  - Subtest B returns `err: nil`; identical post-repair state (`0` unmatched, `3` rows for (a), `1` row for (b)).
  - Subtest C returns `(inserted: 0, err: nil)`.
- **Edge Cases:** `NULL` `old_status` matches `NULL` or `''` and inserts `NULL`.
- **Negative Cases:** Must NOT skip reconciliation because `max(version) >= 37`; must NOT duplicate the blank-metadata dual-written pair; must NOT report drift when `SELECT COUNT(*) FROM unmatched_th == 0`.
- **Observability Evidence:** `BackfillTaskHistoryToEntityHistory` returns exact `inserted` count (`1` on first repair, `0` on retry).

### TC-002: `[I-02]` Warm Fast-Path Query Budget & `configureConnectionPool` Contract
- **Location:** `tests/contracts/e43_interactions_test.go#TC-002` (`TestTC002_I02WarmFastPathAndPoolContract`)
- **Feature Requirement:** `REQ-F-009`, `REQ-F-011` (`AC-07`, `AC-12`); `I-02` (`architecture.md#41-unified-config-loader-backend-registry-and-turso-pool`)
- **Technique Applied:** Boundary Value Analysis (BVA) + Contract Surface Enumeration
- **ISO 25010 Characteristic(s):** Functional Suitability, Performance Efficiency, Compatibility
- **Caller-Path Contract:** See §6 row `TC-002`.
- **Preconditions:** Healthy Schema v37 DB created via `db.InitImmediateDB(path)`, closed, then reopened through a query-counting `database/sql/driver` wrapper (excluding `Ping` and initial connection PRAGMAs).
- **Input:** Reset query counter to `0`; call `applied, err := db.ApplySchemaIfNeeded(countedDB)`. Also inspect `sqlDB.Stats().MaxOpenConnections` on a fresh `InitImmediateDB` handle.
- **Expected Output:** `err == nil`, `applied == false`, `queryCount <= 2` (specifically `getSchemaVersion` + single `schemaHealthQuery` including `unmigrated_task_history`), `0` DDL statements executed; `MaxOpenConns == 25` (from relocated `configureConnectionPool` in `internal/db/pool.go`); `db.CurrentSchemaVersion == 37`.
- **Edge Cases:** `version == 37` with `0` rows in `task_history` and `entity_history` still passes in `<= 2` queries. `version == 38` (future minor) also stays `<= 2` queries when structurally healthy.
- **Negative Cases:** Must NOT execute `CREATE TABLE`, `ALTER TABLE`, `CREATE TRIGGER`, or a 3rd health query on a healthy v37 DB.

### TC-003: `[I-03]` Clean Schema v37 `InitImmediateDB` Baseline for Subpackages
- **Location:** `tests/contracts/e43_interactions_test.go#TC-003` (`TestTC003_I03CleanV37BaselineForSubpackages`)
- **Feature Requirement:** `REQ-F-001`, `REQ-F-003`, `REQ-F-011` (`AC-01`, `AC-02`); `I-03` (`architecture.md#42-repository-error-contract-and-co-located-test-layout`)
- **Technique Applied:** Contract Surface Enumeration
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-003`.
- **Preconditions:** Empty `t.TempDir()` path.
- **Input:** Call `db.InitImmediateDB(filepath.Join(t.TempDir(), "v37.db"))`; seed a task with linked `entity_documents`, `work_sessions` (via `entity_key`), and `entity_history`, then delete the task.
- **Expected Output:** `schema_version` max == `37`; `entity_documents`, `work_sessions`, and `entity_history` exist and are writable; deleting the task leaves `0` rows in all three child tables; `PRAGMA foreign_keys` == `1`; `PRAGMA journal_mode` == `wal`.
- **Edge Cases:** Seeded `work_sessions` row with `task_id = NULL` and matching `(entity_type='task', entity_key=task.Key)` still cascades on task delete.
- **Negative Cases:** Unrelated task's `entity_documents`, `work_sessions`, and `entity_history` rows MUST survive.

### TC-004: Fresh v37 vs. Upgraded Populated v36 `sqlite_master` Parity & Integrity
- **Location:** `internal/db/v37_parity_test.go` (`TestV37Parity_FreshVsUpgradedV36`)
- **Feature Requirement:** `REQ-F-001`, `REQ-F-002`, `REQ-F-010`, `REQ-N-005` (`AC-01`, `UAT-01`, `X-15`)
- **Technique Applied:** State Transition + Equivalence Partitioning
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-004`.
- **Preconditions:**
  - DB A (fresh): `db.InitImmediateDB(freshPath)`.
  - DB B (v36 fixture): real v36 schema populated with at least 1 row for **every** one of the 9 entity types (`epic`, `feature`, `task`, `bug`, `change_card`, `idea`, `tech_debt`, `question`, `sprint`), plus `entity_relationships`, `entity_claims` (incl. harness cols), `entity_notes`, `entity_tags`, `entity_documents`, `work_sessions`, `sprint_assignments`, `advance_guard_consumptions`, `task_history` (e.g., 3 rows incl. 1 with non-null `rejection_reason`), `task_notes`, `task_notes_backup`, `task_relationships`, `feature_relationships`, and `epic_relationships`.
- **Input:** Upgrade DB B via `db.ApplySchemaAndMigrations(dbB)` (and in a sibling subtest via `db.ApplySchemaIfNeeded(dbB)`). Then re-run `db.ApplySchemaAndMigrations(dbB)` a second time.
- **Expected Output:**
  - `MAX(version)` == `37` on both A and B.
  - Normalized `sqlite_master` sets for `table`, `index`, `trigger`, and `view` match **identically** between A and B. Normalization rule: strip `IF NOT EXISTS`, collapse runs of whitespace to single space, trim leading/trailing whitespace and trailing `;`, drop `sqlite_sequence` and `sqlite_autoindex_*`, sort `(type, name, normalized_sql)`.
  - `task_history` exists on both with all 3 v36 indexes (`idx_task_history_task_id`, `idx_task_history_timestamp`, partial `idx_task_history_rejection_reason` with `WHERE rejection_reason IS NOT NULL`): `0` rows on A, `3` unmodified original rows on B.
  - `entity_history` has exactly `10` columns (`pragma_table_info('entity_history')`) and `3` indexes on both.
  - Five `entity_documents` compat views (`epic_documents`, `feature_documents`, `task_documents`, `bug_documents`, `change_card_documents`) and their `INSTEAD OF` triggers exist on both.
  - Tables `task_notes`, `task_notes_backup`, `task_relationships`, `feature_relationships`, `epic_relationships` and the 5 legacy `task_relationships` indexes are **absent** (`0` rows in `sqlite_master`) on both.
  - `PRAGMA integrity_check` returns `ok`; `PRAGMA foreign_key_check` returns `0` rows on both.
  - Second `ApplySchemaAndMigrations(dbB)` produces identical `sqlite_master` and identical row counts.
- **Edge Cases:** Pre-existing `change_cards` rows with non-null `context_data`, `slug`, `size`, and timestamps remain byte-identical after upgrade.
- **Negative Cases:** Must NOT delete or alter existing `task_history` rows; must NOT leave `task_notes_backup` intact; must NOT create `idx_task_history_rejection_reason` without its `WHERE rejection_reason IS NOT NULL` clause.

### TC-005: Complete Polymorphic `AFTER DELETE` Cascade Triggers (All 9 Entity Types)
- **Location:** `internal/db/v37_parity_test.go` (`TestV37_PolymorphicCascadeDeletes_AllNineTypes`)
- **Feature Requirement:** `REQ-F-003`, `REQ-N-005` (`AC-02`, `UAT-02`, `X-15`)
- **Technique Applied:** Equivalence Partitioning (full 9×8 + 8 matrix)
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-005`.
- **Preconditions:** Fresh v37 DB (`InitImmediateDB`) with `_foreign_keys=on`; seed **two** instances (`A` target, `B` control) of each of the 9 parent entity tables (`epics`, `features`, `tasks`, `bugs`, `change_cards`, `ideas`, `tech_debts`, `questions`, `sprints`). Seed child rows for both `A` and `B` in:
  - `entity_notes`, `entity_tags`, `entity_documents`, `entity_history`, `advance_guard_consumptions` (`entity_type`, `entity_id`)
  - `entity_relationships` (both outgoing `from_*` and incoming `to_*`)
  - `entity_claims`, `work_sessions` (`entity_type`, `entity_key`)
  - `sprint_assignments` (8 non-sprint types using `'change_card'` for `change_cards`; plus 1 `sprint` assignment to test SQL FK cascade)
  For `change_cards`, use `'change'` in the 8 polymorphic tables and `'change_card'` in `sprint_assignments`.
- **Input:** Delete instance `A` of each parent table one by one (in bottom-up order so FK children don't interfere, or with standalone parent instances). Count triggers in `sqlite_master`.
- **Expected Output:**
  - Total polymorphic `AFTER DELETE` trigger count matches `(9 * 8) + 8 = 80` (`sprint_assignments_cascade_delete_change_card` keeps its exact name).
  - After deleting `A`, `0` child rows remain referencing `A`'s `id` or `key` across all 9 tables (including both `from_` and `to_` in `entity_relationships`).
  - Deleting `sprint A` cascades its `sprint_assignments` via SQL FK and deletes its rows in the other 8 polymorphic tables via triggers.
  - Same behavior verified on an upgraded v36 DB as on a fresh v37 DB.
- **Edge Cases:** `tasks` delete cascades a `work_sessions` row where `task_id IS NULL` (key-only match) as well as one where `task_id = A.id`.
- **Negative Cases:** Control instance `B`'s child rows MUST remain intact (`100%` survival). Deleting `change_card A` with `entity_type = 'change'` MUST NOT leave rows behind, and a stray row with `entity_type = 'change'` and the same numeric `id` on a different entity table (e.g., `task` `id = A.id`) MUST NOT be deleted.

### TC-006a: `change_cards` FK Rebuild (`ON DELETE SET NULL`) & Dependent View Safety
- **Location:** `internal/db/v37_parity_test.go` (`TestV37_ChangeCardsFKRebuild_OnDeleteSetNull`)
- **Feature Requirement:** `REQ-F-004` (`AC-03`, `UAT-02`, `X-15`)
- **Technique Applied:** Decision Table + State Transition (skip/rebuild/rollback)
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-006a`.
- **Preconditions:** Populated v36 DB with 3 separate `change_cards` referencing `(epic1, feature1, task1)` (plus full `context_data`, `slug`, `size`, timestamps), and an extra synthetic custom view `custom_cc_view AS SELECT id, key FROM change_cards` to verify dynamic `sqlite_master` discovery.
- **Input:**
  - Upgrade v36 → v37 via `db.ApplySchemaAndMigrations(sqlDB)`.
  - Delete `task1`, verify; delete `feature1`, verify; delete `epic1`, verify.
  - Re-run `migrateV37` on the already-rebuilt DB (skip-check path).
  - Separately test injected error during rebuild copy/view-recreate inside a tx.
- **Expected Output:**
  - All 3 deletes succeed with `PRAGMA foreign_keys = 1`.
  - After deleting `task1`, only `related_task_id` is `NULL`; `epic_id` and `feature_id` stay non-null; `change_card` row survives intact. Same isolation for `feature1` (`feature_id = NULL` only) and `epic1` (`epic_id = NULL` only).
  - All 5 indexes (`idx_change_cards_key`, `status`, `epic_id`, `feature_id`, `slug`), `change_cards_updated_at` trigger (`change_cards_table_test.go:221`), all 9 `change_cards` cascade triggers, `epic_display_data`, `feature_display_data`, `task_display_data`, `viewer_task_relationships`, and `custom_cc_view` exist and are queryable with `0` errors.
  - Re-running `migrateV37` skips table copy/rename cleanly and preserves rows.
  - On injected mid-rebuild error, tx rolls back completely leaving pre-v37 `change_cards`, views, rows, and `schema_version = 36` intact.
- **Edge Cases:** `change_card` with all 3 FKs already `NULL` survives upgrade unchanged. Duplicate `key` insert still fails `UNIQUE` constraint.
- **Negative Cases:** Deleting referenced `epic`/`feature`/`task` MUST NOT fail with FK constraint error and MUST NOT delete the `change_card` row.

### TC-006: `[X-17]` `viewer_task_relationships` All 9 Entity Types & Shipped Consumer Re-Verification
- **Location:** `tests/contracts/e43_interactions_test.go#TestViewerTaskRelationships_AllNineEntityTypes` (+ unchanged `internal/services/viewer_service_test.go:3259`)
- **Feature Requirement:** `REQ-F-005`, `REQ-F-013` (`AC-04`, `UAT-02`, `X-17`)
- **Technique Applied:** Contract Surface Enumeration + Equivalence Partitioning (9 types × 2 directions)
- **ISO 25010 Characteristic(s):** Functional Suitability, Performance Efficiency, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-006`.
- **Preconditions:** Fresh v37 DB (`InitImmediateDB`) seeded with 1 epic, 1 feature, 1 hub task `T-HUB`, 1 empty task `T-EMPTY` (zero relationships), and 1 target entity for each of the 9 `models.ValidEntityTypes`: `task`, `feature`, `epic`, `bug`, `change` (`change_cards`), `tech_debt`, `question`, `idea`, `sprint` (`sprints`). Seed both outgoing (`from = T-HUB`) and incoming (`to = T-HUB`) `entity_relationships` rows covering all 9 types, including shipped `depends_on`, `blocked_by`, and `related_to` relationships (`E07-F39` AC-5 `TC-5.1`–`TC-5.4`).
- **Input:**
  1. Call `taskrepo.NewTaskRepository(dbconn.NewDB(sqlDB)).ListWithViewerRelationships(ctx)`.
  2. Call `viewerSvc.FeatureTasks(ctx, feature.Key)` (wired to real `TaskRepository.ListByFeatureWithViewerRelationships` and real `parseViewerRelationships`).
  3. Run `go test ./internal/services -run TestHierarchy` (verifying `viewer_service_test.go:3259` B017 lazy-load assertion stays green).
  4. Marshal `FeatureTasks` response JSON and inspect `T-EMPTY`'s `relationships` field (`TC-5.5`).
  5. Run `internal/db` `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` unchanged.
- **Expected Output:**
  - Both `ListWithViewerRelationships` and `FeatureTasks()` return all 18 relationships (9 outgoing + 9 incoming) for `T-HUB` with exact non-empty `entity_key` matching each target row's `key` (including `'change'` → `change_cards.key` and `'sprint'` → `sprints.key`).
  - JSON object shape for every item has exact keys: `direction`, `relationship_type`, `entity_type`, `entity_key` (no extra or missing keys).
  - `T-EMPTY` serializes `"relationships": []` (non-null empty JSON array, NOT `null` and NOT omitted, `TC-5.5`).
  - `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` passes unchanged (7 linkable types).
  - `viewer_service_test.go:3259` passes unchanged (`Hierarchy()` never calls `ListWithViewerRelationships`).
- **Edge Cases:** Mixed `depends_on`/`blocked_by`/`related_to` on the same task; `parseViewerRelationships("")` and `parseViewerRelationships("[]")` both return non-nil `[]ViewerRelatedEntity{}`.
- **Negative Cases:** Must NOT emit empty `entity_key` for `'change'`, `'tech_debt'`, `'question'`, `'idea'`, or `'sprint'`; must NOT resolve `'change_card'` in `viewer_task_relationships` (only `'change'`); must NOT modify `ViewerService.Hierarchy()` to call `ListWithViewerRelationships`.

### TC-007: `UnmatchedTaskHistoryQuery` Complete Counterexample Matrix (8 Cases)
- **Location:** `internal/db/history_reconcile_test.go` (`TestUnmatchedTaskHistoryQuery_CounterexampleMatrix`)
- **Feature Requirement:** `REQ-F-006`, `REQ-F-007`, `REQ-N-005` (`AC-05`, `UAT-01`, `UAT-03`, `I-01`)
- **Technique Applied:** Decision Table + Boundary Value Analysis (BVA)
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-007`.
- **Preconditions:** Fresh v37 DB per subtest. For every subtest, assert agreement across all three consumers of `db.UnmatchedTaskHistoryQuery`: (1) `schemaHealthQuery` `unmigrated_task_history` detector, (2) `db.BackfillTaskHistoryToEntityHistory(sqlDB)`, and (3) `SELECT COUNT(*) FROM (<db.UnmatchedTaskHistoryQuery>)`.
- **Input (table-driven, all 8 cases from `spec.md` §2.4 AC-05 + BVA):**
  1. **Close repeated transition (exact timestamps):** `eh`: `review→development @ 00:00:00`, `development→review @ 00:00:01`; `th`: both + missing `review→development @ 00:00:01`. Expected: detect=`1`, insert=`1` (verbatim `00:00:01`, total `eh=3`), parity=`0`.
  2. **Close repeated transition (`dbconn.FormatTime`):** `eh`: `00:00:00.100+00:00`, `00:00:01.100+00:00`; `th`: exact-second trio as above. Expected: detect=`1`, insert=`1` (total `eh=3`), parity=`0`.
  3. **Legitimate dual-write + blank `UpdateStatusIfCurrentTx` metadata + BVA window:**
     - `0.0s` (`00:00:00` vs `00:00:00`): matched (`0`, `0`).
     - `+0.123456789s` (`00:00:00` vs `00:00:00.123456789+00:00`): matched (`0`, `0`).
     - Cross-second `+1.001s` (`00:00:05` vs `00:00:06.001+00:00`): matched (`0`, `0`).
     - `2.0s` boundary (`12:15:00` vs `12:15:02+00:00`): matched (`0`, `0`).
     - `2.05s` epsilon boundary (`12:15:00` vs `12:15:02.050+00:00`): matched (`0`, `0`).
     - `2.06s` outside window (`12:15:00` vs `12:15:02.060+00:00`): unmatched (`1`, `1`).
     - `-0.100s` backward direction (`12:15:01.000+00:00` vs `12:15:00.900+00:00`, not exact): unmatched (`1`, `1`).
     All dual-write cases have blank `th` metadata and populated `eh` metadata (`changed_by`, `notes`, `forced=1`, `rejection_reason`).
  4. **Same-second rapid cycle + N-1 rollback:** `eh`: `review→development @ 00:00:01.100+00:00`, `development→review @ 00:00:01.200+00:00`; `tasks.status = 'development'`; `th`: unmatched `review→development @ 00:00:01`. Expected: detect=`1`, insert=`1` verbatim (total `eh=3`), parity=`0`.
  5. **Orphan `task_id`:** `th.task_id = 99999` (absent from `tasks`). Expected: detect=`1`, insert=`1`, parity=`0`.
  6. **`NULL` `old_status`:** `th.old_status = NULL` vs `eh.from_status = ''` (matched, `0` inserted) and unmatched `th.old_status = NULL` (inserted with `eh.from_status IS NULL`, NOT `''`).
  7. **Duplicate multiplicity:** 2 identical `th` rows vs 1 matching `eh` row. Expected: detect=`1`, insert=`1` (total `eh=2`), parity=`0`.
  8. **Audit metadata preservation & idempotency:** `th` with `agent='qa'`, `notes='rework'`, `forced=NULL`, `rejection_reason='missing test'`, `timestamp='2026-12-22 01:02:03'`. Expected: inserted `eh` has `changed_by='qa'`, `notes='rework'`, `forced=0`, `rejection_reason='missing test'`, `changed_at='2026-12-22 01:02:03'`; second call inserts `0`.
- **Negative Cases:** Must NOT collapse 2 identical `th` rows onto 1 `eh` row; must NOT drop orphan `task_id` rows; must NOT require metadata equality; must NOT match backward timestamp deltas (`eh < th`); must NOT convert `NULL` `old_status` to `''` on insert.

### TC-008: Dual Startup Reconciliation Seams & Structural/Partial-Table Drift Detection
- **Location:** `internal/db/history_reconcile_test.go` (`TestSchemaHealthAndReconciliation_AllDriftModes`)
- **Feature Requirement:** `REQ-F-008` (`AC-06`, `UAT-03`, `I-01`, `I-02`)
- **Technique Applied:** State Transition + Decision Table
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability
- **Caller-Path Contract:** See §6 row `TC-008`.
- **Preconditions & Input (subtests covering every drifted state):**
  1. `v37_drifted_structural`: drop `task_display_data` (views `< 3`); drop `entity_search_fts`; drop `advance_guard_consumptions`; create stray `task_relationships` table; drop `task_history.rejection_reason` column (with `task_history` present). Call `ApplySchemaIfNeeded(sqlDB)`.
  2. `v37_drifted_history` (missing rows): already-v37 DB with new unmatched `task_history` row. Call `ApplySchemaIfNeeded(sqlDB)` (subtest 2a) and `ApplySchemaAndMigrations(sqlDB)` (subtest 2b).
  3. `v37_drifted_history` (partial tables): `schema_version = 37` with each of `task_history`, `entity_history`, or `tasks` absent (3 subtests). Call `ApplySchemaIfNeeded(sqlDB)`.
  4. `uninitialized`: empty DB file. Call `ApplySchemaIfNeeded(sqlDB)` and verify legacy v0–v36 `ALTER TABLE` steps are NOT replayed over empty DB.
- **Expected Output:** Every subtest returns `applied == true, err == nil` (for `ApplySchemaIfNeeded`) or `err == nil` (for `ApplySchemaAndMigrations`), restores the missing object / drops `task_relationships` / backfills unmatched history, leaves `MAX(version) == 37`, and a subsequent `ApplySchemaIfNeeded` returns `(false, nil)`.
- **Negative Cases:** Must NOT return `(false, nil)` for any single structural or history drift condition; must NOT fail with `"no such table: "` when only one of `task_history`/`entity_history`/`tasks` is missing.

### TC-009: `migration_failed` Error Propagation, Rollback & Recovery
- **Location:** `internal/db/history_reconcile_test.go` (`TestMigration_ErrorPropagationRollbackAndRecovery`)
- **Feature Requirement:** `REQ-F-008`, `spec.md` §2.1 `migration_failed` (`AC-06`)
- **Technique Applied:** State Transition + Failure Injection
- **ISO 25010 Characteristic(s):** Usability, Reliability
- **Caller-Path Contract:** See §6 row `TC-009`.
- **Preconditions:**
  1. Healthy v37 DB wrapped with fault-injecting `database/sql/driver` returning a transient error (e.g. `context.DeadlineExceeded` / `"simulated network timeout"`) on `schemaHealthQuery`.
  2. `v36` DB with a failing trigger/constraint injected to abort `migrateV37`.
  3. `v37_drifted_history` DB with fault injected during `INSERT INTO entity_history` inside `BackfillTaskHistoryToEntityHistory`.
- **Input:** Call `ApplySchemaIfNeeded` (case 1) and `ApplySchemaAndMigrations` (cases 2, 3), then clear the fault and retry.
- **Expected Output:**
  - Case 1: returns `(false, err)` where `errors.Is(err, context.DeadlineExceeded)` (wrapped with `"failed to read schema health"`), does **not** treat transient error as drift, does **not** run DDL, and does **not** alter `schema_version`.
  - Case 2: tx rolls back; `schema_version` remains `36`; pre-v37 `change_cards` and legacy tables untouched; clearing fault and retrying upgrades cleanly to `37`.
  - Case 3: tx rolls back; `entity_history` row count unchanged; retry succeeds and converges to `0` unmatched.
- **Negative Cases:** Must NOT swallow errors returning `nil`/`(false, nil)`; must NOT advance `schema_version` to `37` on failure; must NOT delete the DB file.
- **Observability Evidence:** Error strings include failing step name and `%w`-wrapped root error.

### TC-010: Warm Query Budget & `MaxOpenConns(1)` Non-Deadlock Boundary
- **Location:** `internal/db/v37_parity_test.go` (`TestApplySchemaAndMigrations_MaxOpenConnsOneNoDeadlock`)
- **Feature Requirement:** `REQ-F-002`, `REQ-F-009`, `REQ-N-002`, `REQ-N-003` (`AC-07`, `UAT-04`)
- **Technique Applied:** Boundary Value Analysis (BVA)
- **ISO 25010 Characteristic(s):** Functional Suitability, Performance Efficiency, Reliability
- **Caller-Path Contract:** See §6 row `TC-010`.
- **Preconditions:** Populated v36 DB opened with `sqlDB.SetMaxOpenConns(1)` and a 5-second context timeout (to catch deadlocks promptly instead of hanging). Also a healthy v37 DB wrapped in a query counter.
- **Input:** Run `db.ApplySchemaAndMigrations(sqlDB)` under `MaxOpenConns(1)`. Confirm `sqlDB.Stats().MaxOpenConnections` stays `1` throughout (no uncapping to `0`). Run `db.ApplySchemaIfNeeded(healthyDB)` and record SQL query count.
- **Expected Output:** Migration completes in `< 5 s` with `err == nil` and `MaxOpenConns == 1` (never `0`); warm `ApplySchemaIfNeeded` executes `<= 2` queries and returns `(false, nil)`.
- **Edge Cases:** Re-run `ApplySchemaAndMigrations` on the same `MaxOpenConns(1)` DB (`version == 37` with missing history row) — completes without deadlock.
- **Negative Cases:** Code MUST NOT call `db.SetMaxOpenConns(0)` anywhere in `internal/db/` migration code (verified via static check in TC-017).

### TC-011: Legacy `v28`–`v35` Ordered Upgrades & `runPreQuestionMigrations` Retirement
- **Location:** `internal/db/db_test.go` (updated `initPreQuestionDatabase`) + existing v16–v35 test suite
- **Feature Requirement:** `REQ-F-002` (`AC-08`, `UAT-06`)
- **Technique Applied:** State Transition + Equivalence Partitioning
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Maintainability
- **Caller-Path Contract:** See §6 row `TC-011`.
- **Preconditions:** `initPreQuestionDatabase` constructs a `v28` fixture via the ordered versioned migration runner stopped at version `28` (no `runPreQuestionMigrations`). Existing `v24`, `v34`, `v35` fixtures in `db_test.go` and `sprint_tables_migration_test.go`.
- **Input:** Run `go test -v ./internal/db -run "TestMigration_|TestApplySchemaIfNeeded_Upgrades|TestInitPreQuestion|TestQuestion"`; grep repo for `runPreQuestionMigrations`.
- **Expected Output:**
  - Zero non-doc references to `runPreQuestionMigrations` in `*.go` files.
  - All existing v16–v35 upgrade tests pass and advance `schema_version` to `37` (including `TestMigration_EntityClaimsAddHarness_PreservesExistingRows` leaving pre-existing rows intact with `NULL` harness columns, and `question_blocks` CHECK tests).
  - Running migrations on a `v34` DB executes only `version > 34` (verified by asserting pre-existing `v28` sentinel data/table isn't destructively replayed).
- **Negative Cases:** Must NOT replay migrations with `version <= current`; must NOT fail on already-present columns/indexes.

### TC-012: Live Dual-Backend `sqld 0.24.32` Parity, Triggers, Rebuild & CTE Tests
- **Location:** `internal/db/dual_backend_sqld_test.go` + `Makefile` (`test-sqld`) + `.github/workflows/ci.yml`
- **Feature Requirement:** `REQ-F-012`, `REQ-N-003`, `REQ-N-006` (`AC-10`, `UAT-01`)
- **Technique Applied:** Contract Surface Enumeration + Negative Path
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability, Reliability, Security, Maintainability, Portability
- **Caller-Path Contract:** See §6 row `TC-012`.
- **Preconditions:** Local `/home/jwwel/.turso/sqld` (`0.24.32`) or `SHARK_SQLD_BIN`, and pinned `v0.24.32` download with SHA-256 verification in `.github/workflows/ci.yml`. Harness launches `sqld --http-listen-addr 127.0.0.1:<port> --db-path <t.TempDir()>/test.db`, polls health endpoint, connects via `sql.Open("libsql", "http://127.0.0.1:<port>")`, and kills + removes temp dir in `t.Cleanup`.
- **Input:**
  1. Run `make test-sqld` exercising: fresh-vs-v36 `sqlite_master` parity (TC-004), 9-type cascade deletes (TC-005), `change_cards` FK rebuild (TC-006a), `viewer_task_relationships` 9-type check (TC-006), all 8 `UnmatchedTaskHistoryQuery` counterexamples (TC-007), dual reconciliation seams + `"no such table: "` substring check on partial-table fixture (TC-008).
  2. Negative test: invoke `SHARK_SQLD_BIN=/nonexistent/sqld make test-sqld`.
- **Expected Output:**
  - `make test-sqld` exits `0` with **zero `t.Skip`** lines in test output.
  - Missing-binary invocation exits non-zero (`1`) with an explicit stderr error naming the lookup locations (`SHARK_SQLD_BIN`, `/home/jwwel/.turso/sqld`, `PATH`).
  - CI workflow pins `v0.24.32` with SHA-256 verification and runs `make test-sqld`.
- **Edge Cases:** Ephemeral temp DB directory and `sqld` process cleaned up even on test failure (`t.Cleanup`).
- **Negative Cases:** Must NOT skip silently when `sqld` is absent; must NOT pack multiple `CREATE TRIGGER ... BEGIN ... END` statements into one `Exec` call; must NOT print auth tokens.

### TC-013: `UnmatchedTaskHistoryQuery` Query Plan & Performance Regression
- **Location:** `internal/db/history_reconcile_test.go` (`TestUnmatchedTaskHistoryQuery_QueryPlanAndLatency`)
- **Feature Requirement:** `REQ-N-002` (`AC-11`)
- **Technique Applied:** Boundary Value Analysis (Performance)
- **ISO 25010 Characteristic(s):** Performance Efficiency, Maintainability
- **Caller-Path Contract:** See §6 row `TC-013`.
- **Preconditions:** Fresh v37 SQLite temp DB seeded with `500` tasks, `5,000` `task_history` rows, and `5,000` `entity_history` rows (mix of matched dual-writes, exact matches, and `50` unmatched rows).
- **Input:** Run `EXPLAIN QUERY PLAN` on `db.UnmatchedTaskHistoryQuery` and time executing `SELECT COUNT(*) FROM (<db.UnmatchedTaskHistoryQuery>)` (and `BackfillTaskHistoryToEntityHistory`).
- **Expected Output:**
  - `EXPLAIN QUERY PLAN` references `idx_entity_history_lookup` or `idx_entity_history_entity_time` (and `idx_task_history_task_id` where applicable) with no quadratic correlated full-table scan over `entity_history`.
  - Query returns exact count `50` and completes in `< 500 ms` locally on SQLite.
- **Negative Cases:** Must NOT silently pass if an index is dropped or planner regresses to `SCAN entity_history` inside a nested loop.

### TC-014: Security, Parameterized SQL, Workspace DB Safety & Secret Hygiene (`REQ-N-004` / D-01)
- **Location:** `internal/db/history_reconcile_test.go` + code/diff check
- **Feature Requirement:** `REQ-N-004` *(D-01: no dedicated AC ID in `spec.md` §2.4)*
- **Technique Applied:** Attack-Class Enumeration
- **ISO 25010 Characteristic(s):** Security, Reliability, Maintainability
- **Caller-Path Contract:** See §6 row `TC-014`.
- **Preconditions:** Fresh v37 DB and repository working tree.
- **Input:**
  1. Seed task/note/history rows containing SQL metacharacters (`' OR 1=1 --`, `"; DROP TABLE tasks; --`, `%_\\`) and run `BackfillTaskHistoryToEntityHistory`, `ListWithViewerRelationships`, and cascade deletes.
  2. Audit new/modified `internal/db/` files for string-formatted data queries (`fmt.Sprintf` with user keys/values) vs. static compile-time DDL slices and `?` placeholders.
  3. Confirm no test opens/deletes workspace `shark-tasks.db*` or mutates `.sharkconfig.json` (`git status` clean of DB/config edits).
  4. Verify `sqld` test harness and error paths never format or log auth tokens.
- **Expected Output:** All metacharacter values round-trip verbatim without SQL syntax errors or unintended row drops/deletes; zero unparameterized data queries; workspace `shark-tasks.db*` and `.sharkconfig.json` untouched; zero tokens printed.
- **Negative Cases:** Must NOT use `fmt.Sprintf` to embed runtime entity keys, titles, notes, or rejection reasons in SQL.

### TC-015: Version Constant Tests & Pool Helper Alignment
- **Location:** `internal/db/db_test.go:679`, `internal/db/db_test.go:759`, `internal/db/sqlite_dsn_test.go:46`
- **Feature Requirement:** `REQ-F-002`, `REQ-F-011` (`AC-12`)
- **Technique Applied:** Equivalence Partitioning
- **ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Maintainability
- **Caller-Path Contract:** See §6 row `TC-015`.
- **Input:** Run `go test -v ./internal/db -run "TestMigration_SchemaVersion|TestInitImmediateDB_SettingsAndSchemaVersion36|TestMigration_EntityClaimsAddHarness|TestConfigureConnectionPool"`.
- **Expected Output:**
  - `TestMigration_SchemaVersion` asserts `CurrentSchemaVersion == 37`.
  - `TestInitImmediateDB_SettingsAndSchemaVersion36` passes with `schemaVer == 37` and `MaxOpenConnections == 25` (function name NOT renamed in F01 — owned by `E43-F03`).
  - `TestMigration_EntityClaimsAddHarness_PreservesExistingRows` message text updated from `36` to `37` (or `CurrentSchemaVersion`) and passes.
  - `TestConfigureConnectionPool` passes with pool helper relocated in `internal/db/pool.go`.
- **Negative Cases:** Must NOT alter `SQLiteImmediateDSN` parsing logic or rename `TestInitImmediateDB_SettingsAndSchemaVersion36` in F01.

### TC-016: State-Addition Regression Guards
- **Location:** `internal/db/v37_parity_test.go` (`TestSchemaV37_ExhaustivenessGuards`)
- **Feature Requirement:** `REQ-F-002`, `REQ-F-003`, `REQ-F-005` (`AC-02`, `AC-04`, `AC-08`)
- **Technique Applied:** State-Addition Regression (`state-space-coverage.md`)
- **ISO 25010 Characteristic(s):** Maintainability, Reliability
- **Caller-Path Contract:** `internal — directly checks compile-time schema definition registries (models.ValidEntityTypes, versionedMigrations, schemaHealthQuery) that have no higher production caller`.
- **Input:**
  1. Assert `viewerTaskRelationshipEntities` covers **every** key in `models.ValidEntityTypes` (all 9) and zero unknown keys.
  2. Assert trigger definition slice covers **every** key in `models.ValidEntityTypes` (9 for 8 tables, 8 non-sprint for `sprint_assignments`).
  3. Assert `versionedMigrations` versions are strictly ascending with final version `== CurrentSchemaVersion` (`37`) and zero duplicate versions.
  4. Assert every `schemaHealthQuery` emission key (`task_history_exists`, `rejection_reason_exists`, `view_exists`, `fts_exists`, `legacy_rel_exists`, `advance_guard_exists`, `unmigrated_task_history`) is handled in `needsSchemaRepair`'s `switch`.
- **Expected Output:** All 4 guards pass; adding an unmapped entity type, unordered migration, or unhandled health key fails immediately.
- **Negative Cases:** Must NOT silently skip unknown entity types or health keys.

### TC-017: Universal Quality, File-Length, Complexity & Benchmark Gate
- **Location:** Repository root CI / local shell
- **Feature Requirement:** `REQ-N-001`, `REQ-N-006` (`AC-09`, `UAT-06`)
- **Technique Applied:** Boundary Value Analysis (static limits)
- **ISO 25010 Characteristic(s):** Maintainability, Compatibility, Portability
- **Caller-Path Contract:** See §6 row `TC-017`.
- **Input:** Execute:
  - `make fmt && make lint && make test`
  - `make test-bench`
  - `make check-file-length BASELINE=<base-commit>`
  - grep `internal/db/` production files for `SetMaxOpenConns(0)` and `runPreQuestionMigrations`.
- **Expected Output:** All commands exit `0`; every changed/new production file in `internal/db/` is `<= 500` LOC, `gocyclo <= 10`, `funlen <= 50`, nesting `<= 4`; zero matches for `SetMaxOpenConns(0)` or `runPreQuestionMigrations`; zero skipped tests in `E43-F01`'s new/modified suites.
- **Negative Cases:** Must NOT bypass `.golangci-limits.yml --whole-files` or suppress lint rules with broad `//nolint`.

---

## 10. Integration Scenarios (Cross-Component Boundaries)

| Scenario | Interacting Components | Boundary Checks | UAT / Contract Link |
|---|---|---|---|
| **IS-01: Full v36→v37 Upgrade & Dual-Backend Parity** | `db.ApplySchemaAndMigrations` + `migrations.go` + `migration_v37.go` + `baseline_*.go` + `history_reconcile.go` + `modernc.org/sqlite` + `sqld 0.24.32` | Identical normalized `sqlite_master`, `task_history` + 3 indexes, 10-col `entity_history`, legacy tables dropped, `integrity_check=ok`, `foreign_key_check=0`, zero `t.Skip` | `UAT-01`, `X-15` (**TC-004**, **TC-012**) |
| **IS-02: Delete Safety & Shipped Viewer Chain** | SQL parent `DELETE` + 80 triggers + `change_cards` FK rebuild + `viewer_task_relationships` + `TaskRepository.ListWithViewerRelationships` / `ListByFeatureWithViewerRelationships` + `ViewerService.FeatureTasks()` + `parseViewerRelationships` | 0 orphans across 9 tables, `ON DELETE SET NULL` isolates nullified FK, all 9 `models.ValidEntityTypes` resolve in both directions, `"relationships": []`, B017 `Hierarchy()` untouched | `UAT-02`, `X-17` (**TC-005**, **TC-006a**, **TC-006**) |
| **IS-03: F01 → F02 Reconciliation Seam** | `ApplySchemaIfNeeded` + `ApplySchemaAndMigrations` + `health.go` + `history_reconcile.go` (`UnmatchedTaskHistoryQuery`, `BackfillTaskHistoryToEntityHistory`) + `dbinit.Init` (`skip_migrations` true/false) | Already-v37 missing history repaired via both entry points; detector, backfill, and parity agree on all 8 counterexamples; `F02` extends the same `TC-001` for active writer cutover & sprint analytics | `UAT-03`, `I-01` (**TC-001**, **TC-007**, **TC-008**) |
| **IS-04: F01 → F03 Warm Startup & Pool Seam** | `db.InitImmediateDB` + `pool.go` (`configureConnectionPool`) + `health.go` (`schemaHealthQuery`) + `CurrentSchemaVersion = 37` | `<= 2` warm queries on healthy v37, `MaxOpenConns(1)` non-deadlock, `F03` later proves `dbinit.Init` warm reopen executes `ApplySchemaIfNeeded` | `UAT-04`, `I-02` (**TC-002**, **TC-010**, **TC-015**) |
| **IS-05: F01 → F04 v37 Baseline Seam** | `db.InitImmediateDB` + polymorphic triggers (`work_sessions`, `entity_documents`) + `entity_history` | Clean v37 test DB ready for co-located `worksession`, `document`, `searchindex`, `progress`, and `repoerr` tests | `UAT-05`, `I-03` (**TC-003**) |

---

## 11. Test Infrastructure

Per [.claude/rules/testing/architecture.md](../../../../.claude/rules/testing/architecture.md), database-layer (`internal/db/`) and contract tests (`tests/contracts/`) use **isolated temporary databases** (`t.TempDir()` / `:memory:` / ephemeral `sqld` temp dir) and never touch workspace `shark-tasks.db*` or `.sharkconfig.json`. Service unit tests (`internal/services/viewer_service_test.go`) remain mocked.

### 11.1 Existing Test Patterns & Helpers to Reuse

- `internal/db/db_test.go` — `TestTaskDisplayRelationshipEntitiesMatchesLinkableInventory` (`:38-58`), `TestConfigureConnectionPool` (`:60+`), `idx_task_history_rejection_reason` checks (`:203,251`), `TestMigration_SchemaVersion` (`:679`), `TestMigration_EntityClaimsAddHarness_*` (`:759`), `initPreQuestionDatabase` (`:1344-1353`, updated to stop at v28 without `runPreQuestionMigrations`), `seedPredecessorTask` (`:1355+`).
- `internal/db/migration_polymorphic_test.go` — 10-column `entity_history` invariant (`:267`), compat view checks.
- `internal/db/change_cards_table_test.go` — `change_cards_updated_at` trigger check (`:221`), UNIQUE key check.
- `internal/db/sqlite_dsn_test.go` — `TestInitImmediateDB_SettingsAndSchemaVersion36` (`:46`, unchanged name; asserts `CurrentSchemaVersion`).
- `internal/services/viewer_service_test.go` — B017 lazy-load contract (`:3259`, unchanged).
- `tests/contracts/e39_interactions_test.go` — established contract-test layout and `TestTC001_I01...` naming pattern.
- `internal/test/testdb.go` — reference for isolated DB patterns (note: do NOT modify `testdb.go` in F01; `*sqlite.Error` conversion is `E43-F03`).

### 11.2 New Test Helpers & Files Needed

| File | Purpose |
|---|---|
| `internal/db/v37_parity_test.go` | `normalizeSchemaSQL` / `readNormalizedMaster(t, sqlDB)`, `seedPopulatedV36Fixture(t, path)` (all 9 entity types + legacy tables + `task_history`), **TC-004**, **TC-005**, **TC-006a**, **TC-010**, **TC-016**. |
| `internal/db/history_reconcile_test.go` | Table-driven 8-case `UnmatchedTaskHistoryQuery` counterexample suite (**TC-007**), drift/partial-table suite (**TC-008**), fault-injection driver wrapper (**TC-009**), 5,000-row `EXPLAIN QUERY PLAN` test (**TC-013**), SQLi/safety checks (**TC-014**). |
| `internal/db/dual_backend_sqld_test.go` | `startEphemeralSQLD(t)` helper (resolves `SHARK_SQLD_BIN` → `/home/jwwel/.turso/sqld` → `PATH`, fails with `t.Fatalf` if missing — zero `t.Skip`, ephemeral port + `t.TempDir()`, health poll, `t.Cleanup` kill + remove) running **TC-012**. |
| `tests/contracts/e43_interactions_test.go` | Shared contract file hosting **TC-001** (`I-01`), **TC-002** (`I-02`), **TC-003** (`I-03`), and **TC-006** (`X-17` `TestViewerTaskRelationships_AllNineEntityTypes`). |
| `Makefile` + `.github/workflows/ci.yml` | `make test-sqld` target (fail-fast exit `1` when binary absent) and CI download step for pinned `sqld` `v0.24.32` with SHA-256 verification. |

*Note on test file cleanup:* New tests should use `t.TempDir()` exclusively (avoiding cwd-relative `test_change_cards_*.db` files).

---

## 12. Codex Test-Plan Red-Team

- **Status:** Not executed in this dispatch (single-worker mode; no `codex_command` was provided by the workflow step). All open-endedness, ISTQB technique-fit, ISO 25010, observability, negative-case, and caller-path contract checks were performed manually against `spec.md`, `architecture.md`, `uat-plan.md`, and live source files.

---

## 13. Exit Gate Verification

- [x] Every AC in `spec.md` (`AC-01`–`AC-12`) plus `REQ-N-004` (`D-01`) has concrete test case(s).
- [x] Closed lifecycle table (`spec.md` §2.1) uses State Transition + Decision Table across all 8 states, cross-entity axes, invalid transitions, recovery, and state-addition regressions (**TC-016**).
- [x] Every runtime AC has ISTQB technique(s), ISO 25010 row (zero empty cells), and observability design.
- [x] Every runtime test case has a Caller-Path Contract (exact production entrypoint, lowest allowed mock seam, forbidden mocks, counter-factual); **TC-016** records explicit internal-only justification.
- [x] Edge cases and negative cases identified for every AC.
- [x] Integration scenarios cover cross-component boundaries (`IS-01`–`IS-05`).
- [x] Test patterns reference existing infrastructure (§11.1) and scoped new helpers (§11.2).
- [x] Every `I-##` declared by `spec.md` (`I-01`, `I-02`, `I-03`) has a shared contract test case matching its declared pointer (`tests/contracts/e43_interactions_test.go#TC-001`, `#TC-002`, `#TC-003`) with live Shark counterpart statuses.
- [x] Every `X-##` declared by `spec.md` (`X-15`, `X-17`) has matching coverage pointers (`X-17`: `TestViewerTaskRelationships_AllNineEntityTypes`) or explicit staged deferral metadata (`X-15`: `X-15-E44-persistence-consumer-contract-coverage`, `review_basis`, `progress.md` decision log).
