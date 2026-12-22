---
feature_key: E43-F02
epic_key: E43
title: entity_history Consolidation & Multi-Entity Sprint Analytics — Test Plan
status: APPROVED
last_updated: 2026-12-22
---

# Test Plan: E43-F02 — `entity_history` Consolidation & Multi-Entity Sprint Analytics

**Created:** 2026-12-22
**Feature PRD / Description:** [feature.md](feature.md)
**Feature Spec:** [spec.md](spec.md)
**Research Report:** [research-report.md](research-report.md)
**Epic UAT Plan:** [uat-plan.md](../uat-plan.md) (UAT-03)
**Status:** APPROVED

> **Product critical-path guard (advisory):**
> - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
> - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
> - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
> - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Spec Drift Analysis

### Drift Findings
No blocking drift between [epic.md](../epic.md) (§2 Goal #2, §6 Criterion #3), [uat-plan.md](../uat-plan.md) (UAT-03), [feature.md](feature.md), and [spec.md](spec.md). Two deliberate refinements recorded in `spec.md` are verified below:
1. **Dual-write and zero-write prevention (`REQ-F-002`):** `spec.md` adds `SkipHistory bool` on `models.StatusUpdateParams` and `EntityService.HasHistoryRepo() bool` to close the verified `TaskService → EntityService → taskEntityRepoAdapter → insertStatusHistory` + `recordTransitionHistory` double-write hazard without breaking callers where `EntityService.historyRepo == nil`.
2. **`TD-292` R11 triage (`REQ-F-008`):** `L4` (explicitly assigned to F02 in `uat-20261222T220855Z-E43-F01.md`) and `L3` (paired with `creator.go` cutover) are in scope; `L2` (`migration_v37_claims.go` 19-char fallback) is deferred to `TD-292` / `E43-F03`.
3. **Pre-existing >500-LOC files (`NFR-003`):** `internal/taskcreation/creator.go` (553 LOC) must be split under 500 LOC when edited; `internal/services/sprint_analytics_service.go` (692 LOC) needs no logic changes and should only be split if comment-edited.

### Traceability Matrix

| Epic / Spec Requirement | Spec AC | Covered By | Notes |
|---|---|---|---|
| `epic.md` §2 #2 / `REQ-F-001` (zero runtime `task_history` writes) | AC-01 | `TC-F02-001`..`TC-F02-006` | Covers `task`, `epic`, `feature`, dep block/unblock/reopen, `taskcreation.Creator`, `TaskHistoryRepository.Create` |
| `REQ-F-002` (closed write-ownership table, no double/zero write) | AC-01 | `TC-F02-001`, `TC-F02-002`, `TC-F02-003` | Covers `SkipHistory` × `HasHistoryRepo()`, `a.opts == nil`, `NewTaskRepositoryAdapter`, direct `TaskRepository` |
| `epic.md` §2 #2 / `REQ-F-003` (zero runtime `task_history` reads) | AC-01 | `TC-F02-007`, `TC-F02-008`, `TestTC004_I04EntityHistoryAndTemplateEnrichContract` | Covers all 6 `TaskHistoryRepository` reads and `TemplateEnrichmentRepository.GetTaskEnrichment` |
| `REQ-F-004` (`databaseHasData` checks `entity_history`) | AC-02 | `TC-F02-009` | Leaves `db.InitDB` (`internal/init/database.go:39`) to `E43-F03` |
| `I-01` / `uat-plan.md` UAT-03 / `REQ-F-005` (already-v37 reconciliation across 3 startup paths + counterfactual) | AC-03 | `TestTC001_I01_F02AlreadyV37Reconciliation`, `TC-F02-010`, `TC-F02-011` | Local SQLite + live `sqld 0.24.32` (`skip_migrations: false` and `true`), no `E43-F03` dependency |
| `X-16` / `REQ-F-006` (`GetCompletionEvents` multi-entity + mixed timestamps) | AC-04 | `TC-F02-012`, `TC-F02-013` | `change_card` ↔ `'change'`, emits `'change_card'`, mixed timestamp formats |
| `X-16` / `REQ-F-007` (`GetCycleTimeByPhase` + `E19-F04` Case 3a/3b) | AC-04 | `TC-F02-014`, `TC-F02-015`, `TC-F02-016` | Overlapping `id = 1`, phase-only DTO, Case 3a/3b, CLI exact text, `viewer/server/wire.go` |
| `NFR-001` (performance `< 2s` & `EXPLAIN QUERY PLAN`) | AC-04 | `TC-F02-017` | Composite index check on `idx_entity_history_lookup` / `idx_entity_history_entity_time` |
| `REQ-F-008` (`TD-292` `L4` & `L3`; `L2` deferred) | AC-05 | `TC-F02-018`, `TC-F02-019` | Both SQLite and live `sqld 0.24.32` |
| `REQ-F-009` (`task_history` retained, `migrate_statuses.go` untouched) & `NFR-002..005` | AC-06 | `TC-F02-020` | Plus `make fmt && make lint && make lint-sqld && make test && make test-sqld && make test-bench && make check-file-length` |
| `I-04` (`entityhistory` / `templateenrich` contract for `E43-F04`) | AC-01 | `TestTC004_I04EntityHistoryAndTemplateEnrichContract` | Preserves zero-struct exemption on `sql.ErrNoRows` |
| `X-15` (staged `contract-only` → `E44-F01..F03`) | AC-06 | Deferred (`docs/product/progress.md:67`) | Closure key `X-15-E44-persistence-consumer-contract-coverage`; producer covered by UAT-03 |

## Acceptance Criteria Review

### Ambiguity Findings
- None blocking. `spec.md` declares closed tables for both `entity_history` write ownership (`REQ-F-002`) and sprint `entity_type` mapping (`REQ-F-006`/`REQ-F-007`), specifies exact CLI no-data text (`No session data available (install E13 for cycle-time tracking)`), and names concrete counterfactuals for both reconciliation seams and `GetCompletionEvents`/`GetCycleTimeByPhase`.

### Missing Coverage
- None. Note: `TD-292` `L2` (`migration_v37_claims.go` 19-char fallback) is explicitly out of scope per `spec.md` `REQ-F-008` and tracked under `TD-292` / `E43-F03`.

## ISTQB Technique Application (per AC)

| AC | Technique(s) Applied | Test Cases Generated | Rationale |
|---|---|---|---|
| AC-01 | Decision Table + State Transition + Equivalence Partitioning | `TC-F02-001`..`TC-F02-008`, `TestTC004_I04EntityHistoryAndTemplateEnrichContract` | Closed write-ownership table (`SkipHistory` × `HasHistoryRepo()` × caller path) plus all writer/reader partitions |
| AC-02 | Equivalence Partitioning + Boundary Value Analysis | `TC-F02-009` | Empty DB vs `entity_history`-only (1 row) vs `task_history`-only (1 row) vs nonexistent table |
| AC-03 | Boundary Value Analysis + Equivalence Partitioning + Mutation/Counterfactual | `TestTC001_I01_F02AlreadyV37Reconciliation`, `TC-F02-010`, `TC-F02-011` | 3 startup paths × edge cases (`NULL` `old_status`, 2s repeat window, orphan `task_id`, duplicate multiplicity, blank metadata dual-write) + seam-removal counterfactuals |
| AC-04 | Decision Table + Equivalence Partitioning + BVA + Contract Surface Enumeration + Counterfactual | `TC-F02-012`..`TC-F02-017` | 4-type mapping matrix, overlapping `id = 1`, mixed timestamp boundaries, Case 3a/3b, CLI/JSON/HTTP DTO shape |
| AC-05 | State Transition + Boundary Value Analysis | `TC-F02-018`, `TC-F02-019` | Same-second ordering with unpaired creation row + chain tie-break; remote clock-ahead across second boundary |
| AC-06 | Contract Surface Enumeration + Attack-Class Enumeration | `TC-F02-020` | Verify `task_history` DDL/3 indexes/rows retained, `migrate_statuses.go` untouched, parameterized SQL, 500-LOC gate |

## ISO 25010 Coverage Matrix

| AC | Functional | Performance | Compat | Usability | Reliability | Security | Maintainability | Portability |
|---|---|---|---|---|---|---|---|---|
| AC-01 | ✅ `TC-F02-001`..`008` | N/A (single-row write/read) | ✅ `TC-F02-007` (legacy `TaskHistoryRepository` signatures) | N/A (internal API) | ✅ `TC-F02-001`..`003` (tx rollback, no 0/2 rows) | ✅ `TC-F02-020` (parameterized SQL) | ✅ `creator.go` <= 500 LOC, lint clean | ✅ SQLite + `sqld` (`dbconn.FormatTime`) |
| AC-02 | ✅ `TC-F02-009` | N/A (4 `COUNT(*)` checks) | ✅ `TC-F02-009` (legacy `task_history`-only DB) | N/A (internal helper) | ✅ `TC-F02-009` (missing table safe) | N/A (hardcoded table names) | ✅ lint clean | ✅ local SQLite init |
| AC-03 | ✅ `TC-001`, `TC-F02-010`, `011` | N/A (covered by F01 AC-11) | ✅ `TC-F02-010` (N-1 rollback writes) | N/A (automatic on open) | ✅ `TC-F02-010`, `011` (idempotent, counterfactuals) | N/A (no user input) | ✅ reuses F01 CTE verbatim | ✅ SQLite + live `sqld 0.24.32` |
| AC-04 | ✅ `TC-F02-012`..`016` | ✅ `TC-F02-017` (`< 2s`, `EXPLAIN QUERY PLAN`) | ✅ `TC-F02-014`..`016` (`E19-F04` DTO/ASCII/JSON) | ✅ `TC-F02-015` (exact CLI text) | ✅ `TC-F02-015` (Case 3a/3b no panic/error) | ✅ `TC-F02-020` (parameterized SQL) | ✅ `analytics.go` <= 500 LOC | ✅ SQLite + live `sqld 0.24.32` |
| AC-05 | ✅ `TC-F02-018`, `019` | N/A (per-task reorder) | ✅ `TC-F02-018` (N-1 rollback compat) | N/A (internal reorder) | ✅ `TC-F02-018`, `019` (deterministic order) | N/A (no external input) | ✅ lint clean | ✅ SQLite + live `sqld 0.24.32` |
| AC-06 | ✅ `TC-F02-020` | ✅ `make test-bench` | ✅ `TC-F02-020` (`task_history` N-1 + `migrate_statuses.go`) | N/A (gate check) | ✅ `TC-F02-020` (isolated temp DBs) | ✅ `TC-F02-020` (no interpolation, no token leak) | ✅ `make check-file-length` + `make lint` | ✅ `make test-sqld` + `make lint-sqld` |

### Coverage Gaps
- None. `X-15` downstream consumer coverage is formally deferred to `E44-F01`–`E44-F03` test planning (`X-15-E44-persistence-consumer-contract-coverage` in `docs/product/progress.md:67`).

## Observability Design

| Behavior | Metric | Log | Trace span | Alert threshold | Test assertion |
|---|---|---|---|---|---|
| `TaskRepository.UpdateStatus` / `UpdateStatusForced` | N/A | N/A (error wrapped with context) | `TaskRepository.UpdateStatus` / `TaskRepository.UpdateStatusForced` (`internal/repository/task/repository_status.go:20,108`) | N/A | Existing span wrapper preserved; `TC-F02-001`..`003` verify error propagation on tx failure |
| `TaskService.TransitionStatus` dual-write guard | N/A | N/A | `TaskService.TransitionStatus` (`internal/services/task_service_transition.go:120`) | N/A | `TC-F02-001` verifies 1 `entity_history` row & 0 `task_history` rows |
| Already-v37 reconciliation catch-up | N/A | N/A (silent on 0 drift; error wrapped if backfill fails) | internal — invoked by `db.ApplySchemaIfNeeded` / `ApplySchemaAndMigrations` | N/A | `TC-F02-010`, `TC-F02-011` assert `0` unmatched rows post-open and failure when seam is removed |
| Sprint analytics queries (`GetCompletionEvents`, `GetCycleTimeByPhase`) | N/A | N/A (error wrapped via `fmt.Errorf`) | internal — called under CLI/Viewer handlers | `< 2s` (NFR-001) | `TC-F02-017` asserts `< 2s` and composite index plan |
| `migrate_statuses` audit immutability | N/A | Existing `cli.Success("... task_history left untouched.")` | N/A | N/A | `TC-F02-020` verifies file diff empty |

## Cross-feature contract tests (`I-##`)

| I-## | Producer | Consumer(s) | Gate Mode | Shape source | Contract test pointer | TC |
|---|---|---|---|---|---|---|
| `I-01` | `E43-F01` | `E43-F02` | `live` | [architecture.md#33-history-consolidation-and-sprint-analytics-contract](../architecture.md#33-history-consolidation-and-sprint-analytics-contract) | `tests/contracts/e43_f02_reconcile_test.go#TestTC001_I01_F02AlreadyV37Reconciliation` | `TestTC001_I01_F02AlreadyV37Reconciliation` |
| `I-04` | `E43-F02` | `E43-F04` | `live` | [architecture.md#42-repository-error-contract-and-co-located-test-layout](../architecture.md#42-repository-error-contract-and-co-located-test-layout) | `tests/contracts/e43_f02_reconcile_test.go#TestTC004_I04EntityHistoryAndTemplateEnrichContract` | `TestTC004_I04EntityHistoryAndTemplateEnrichContract` |

Both tests assert the exact shared shape sources above; no twin tests are created. `E43-F01` UAT R11 is `APPROVED` (`bc4b1212`); both `I-01` and `I-04` run live before E43 `integration_review`.

## Cross-epic integration tests (`X-##`)

| X-## | Producer | Consumer(s) | Gate Mode | Contract / Shape Source | Status / Readiness | Test coverage pointer / Deferral |
|---|---|---|---|---|---|---|
| `X-15` | `E43` (`E43-F01`..`E43-F04`) | `E44` (`E44-F01`, `E44-F02`, `E44-F03`) | `contract-only` (staged) | `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2` | Counterparts read live from Shark: `E44` `draft`, `E44-F01` `draft`, `E44-F02` `draft`, `E44-F03` `draft`. Activation owners: `E44-F01`, `E44-F02`, `E44-F03`. Closure key: `X-15-E44-persistence-consumer-contract-coverage`. Review basis: Producer artifacts (`E43` `epic.md`, `architecture.md`, `uat-plan.md` UAT-01–UAT-06) plus consumer declarations (`Consumes: X-15` in `E44-F01..F03` `feature.md`). | Producer: E43 `uat-plan.md` UAT-03 (this test plan). Consumer: explicitly deferred to `E44-F01`–`E44-F03` test planning under `X-15-E44-persistence-consumer-contract-coverage`, logged in `docs/product/progress.md:67`. |
| `X-16` | `E43-F02` | `E19-F04` (`completed`) | `live` | `E43 architecture.md §3.3; E19-F04 spec.md REQ-F-008 (AC-B-4) & REQ-F-009 (AC-S-3, AC-S-4)` | Shipped consumer re-verification owned by `E43-F02`. | `internal/services/sprint_analytics_service_test.go` (`TestGetBurndown_ActualRemaining_FromCompletionEvents`, `TestGetBurndown_NonTaskCompletionReducesActualRemaining`) + `tests/contracts/e43_f02_analytics_test.go` (`TC-F02-012`..`TC-F02-016` exercising `sprint_reports.go`, `SprintAnalyticsService`, `service_accessors.go`, `viewer/server/wire.go`, Case 3a/3b). |

## Caller-Path Contracts (per test case)

| TC | Production entrypoint | Lowest mock seam | Forbidden mocks | Counter-factual |
|---|---|---|---|---|
| `TC-F02-001` | `TaskService.TransitionStatus` / `TransitionStatusWithTx` (with `entitySvc.SetHistoryRepo`) | Real SQLite DB (no mocked `TaskRepository`) | Do not mock `insertStatusHistory` or `EntityService` | Buggy impl that omits `SkipHistory = true` writes 2 `entity_history` rows |
| `TC-F02-002` | `TaskService.TransitionStatus` (with `entitySvc.historyRepo == nil`), `a.opts == nil` adapter fallback, and `NewTaskRepositoryAdapter` inside/outside `EntityService` | Real SQLite DB | Do not bypass `EntityService` | Buggy impl that unconditionally sets `SkipHistory = true` writes 0 `entity_history` rows; buggy `NewTaskRepositoryAdapter` writes 2 |
| `TC-F02-003` | `TaskRepository.UpdateStatus`, `UpdateStatusForced`, `UpdateStatusForcedWithUnblock`, `UpdateStatusTx`, `UpdateStatusIfCurrent`, `UpdateStatusIfCurrentTx`, `StatusUpdateRaw*` | Real SQLite DB | Do not pass `SkipHistory: true` when testing direct defaults | Buggy impl leaving `INSERT INTO task_history` writes to `task_history` instead of `entity_history` |
| `TC-F02-004` | `EpicRepository.CascadeStatusToFeaturesAndTasks*`, `FeatureRepository.CascadeStatusToTasks*` | Real SQLite DB | Do not mock `tx.ExecContext` | Buggy cascade still inserts into `task_history` or drops `entity_type = 'task'` |
| `TC-F02-005` | `TaskRepository.reopenTaskInTx`, `writeDependencyHold`, `unblockTaskInTx` (via `StatusUpdateRaw` / reopen) | Real SQLite DB | Do not call private SQL string directly | Buggy dep block/unblock/reopen leaves `task_history` inserts or loses `forced`/`notes` |
| `TC-F02-006` | `taskcreation.Creator.Create` | Real SQLite DB + temp project root | Do not mock `Creator`'s tx insert | Buggy creator inserts into `task_history` or binds non-canonical timestamp |
| `TC-F02-007` | `TaskHistoryRepository.{Create,ListByTask,ListRecent,ListWithFilters,GetHistoryByTaskKey,GetByID,GetRejectionHistoryForTask}` | Real SQLite DB | Do not seed `task_history` for read tests | Buggy reader still queries `task_history` and returns empty when rows exist only in `entity_history` |
| `TC-F02-008` | `TemplateEnrichmentRepository.GetTaskEnrichment(ctx, taskID)` | Real SQLite DB | Do not seed `task_history` | Buggy enrichment reads `task_history` and returns `previous_status = ""` |
| `TC-F02-009` | `init.Initializer.databaseHasData(dbPath)` | Real temp SQLite file | Do not mock SQL driver | Buggy `databaseHasData` omits `"entity_history"` and returns `false` on `entity_history`-only DB |
| `TestTC001_I01_F02AlreadyV37Reconciliation` | `db.InitImmediateDB` / `dbinit.Init` (local SQLite `ApplySchemaIfNeeded`) | Real temp SQLite file | Do not call `BackfillTaskHistoryToEntityHistory` directly | Buggy startup without `ApplySchemaIfNeeded` reconciliation leaves unmatched rows after `schema_version = 37` |
| `TC-F02-010` | `dbinit.Init` with `skip_migrations: false` (`ApplySchemaAndMigrations`) on live `sqld 0.24.32` | Ephemeral `sqld 0.24.32` (`startEphemeralSQLD`) | Do not skip with `t.Skip`; do not call helper directly | Removing reconciliation from `ApplySchemaAndMigrations` fails catch-up on already-v37 `sqld` DB |
| `TC-F02-011` | `dbinit.Init` with `skip_migrations: true` (`ApplySchemaIfNeeded`) on live `sqld 0.24.32` | Ephemeral `sqld 0.24.32` (`startEphemeralSQLD`) | Do not skip with `t.Skip`; do not call helper directly | Removing `unmigrated_task_history` detector arm leaves unmatched rows on fast-path Turso open |
| `TC-F02-012` | `SprintAnalyticsService.GetBurndown` via `cli/service_accessors.go` & `viewer/server/wire.go` → `SprintAnalyticsRepository.GetCompletionEvents` | Real SQLite DB + workflow service | Do not mock `SprintAnalyticsRepository` | Dropping any non-task type or emitting `'change'` instead of `'change_card'` fails assertion |
| `TC-F02-013` | `SprintAnalyticsRepository.GetCompletionEvents(ctx, sprintID, start, end)` with mixed timestamp formats | Real SQLite DB | Do not normalize timestamps only in test seed | Raw `time.Time` string comparison drops `CURRENT_TIMESTAMP` or `+0000 UTC` boundary rows |
| `TC-F02-014` | `SprintAnalyticsService.GetSummary(ctx, key, true)` via `cli/service_accessors.go` & `viewer/server/wire.go` → `GetCycleTimeByPhase` | Real SQLite DB + overlapping `id = 1` across all 4 types | Do not mock `SprintAnalyticsRepository` | Omitting `entity_type` from self-join OR `MIN` subquery cross-pairs different entities sharing `id = 1` |
| `TC-F02-015` | `internal/cli/commands/sprint_reports.go` (`printCycleTime` + `--json`) driving real `SprintAnalyticsService.GetSummary(detailed=true)` | Real SQLite DB | Do not mock service DTO | Case 3a returning `null` or Case 3b returning `[]`/omitted/wrong CLI text fails |
| `TC-F02-016` | JSON marshal of `BurndownResult` & `SprintSummaryResult` from real mixed-entity DB | Real SQLite DB | Do not hand-construct DTO | Adding `entity_type` to `PhaseTime` or `omitempty` to `CycleTimeByPhase` fails contract check |
| `TC-F02-017` | `EXPLAIN QUERY PLAN` + timed execution of `GetCompletionEvents` and `GetCycleTimeByPhase` | Real SQLite DB (50 sprints / 1000 tasks scale) | Do not test on empty table | Full unindexed scan over `entity_history` or duration `>= 2s` fails |
| `TC-F02-018` | `db.BackfillTaskHistoryToEntityHistory` (via `ApplySchemaIfNeeded`) on SQLite & live `sqld 0.24.32` | Real SQLite DB + ephemeral `sqld` | Do not call `assignCausalAnchors` directly | Marking unpaired F02 creation row `isCreation = false` orders transition before creation (`TD-292` `L4`) |
| `TC-F02-019` | `db.BackfillTaskHistoryToEntityHistory` on client clock-ahead creation + DB-clock transition | Real SQLite DB | Do not rewrite creation timestamp in test | Ordering strictly by whole-second timestamp places creation after transition (`TD-292` `L3`) |
| `TC-F02-020` | Repo inspection + `sqlite_master` check + `make fmt && make lint && make lint-sqld && make test && make test-sqld && make test-bench && make check-file-length` | Real DB + real CLI tooling | Do not exclude `creator.go` or `migrate_statuses.go` | Dropping `task_history` index, editing `migrate_statuses.go`, or exceeding 500 LOC fails |
| `TestTC004_I04EntityHistoryAndTemplateEnrichContract` | `TemplateEnrichmentRepository.GetTaskEnrichment` & `EntityHistoryRepository.{Create,ListByEntity}` | Real SQLite DB | Do not mock repo | Returning error on missing task ID breaks `I-04` zero-struct exemption |

## Acceptance Test Cases

### `TC-F02-001`: `TaskService` transition with wired `EntityService.historyRepo` writes 1 canonical `entity_history` row & real `history_id` note link (`REQ-F-001`, `REQ-F-002`)
- **Technique / ISO 25010:** Decision Table, State Transition / Functional Suitability, Reliability
- **Setup:** Real Schema v37 DB; `EntityService` wired with `EntityHistoryRepository`; `TaskService` transitions `T-E43-F02-001` across (a) forward unforced with reason, (b) unforced backward with `Reason` and `Agent`, and (c) forced transition with `Reason` (both non-tx and tx paths, both with and without configured `noteCreator`/`noteRepo`). Also run `internal/runner/integration_test/task_audit_b110_test.go` (`b110TaskHistory`, `b110TaskNote`, `TestB110_TaskAggregateAuditFailureRollsBack` with trigger attached to `BEFORE INSERT ON entity_notes`), `internal/viewer/server/b117_task_transition_index_test.go` (`TestB117C05ConfiguredRejectionNotePreservesDocument`), `internal/viewer/server/progress_coherency_test.go` (`TestProgressCoherency_TaskTransitionAuxiliaryWritesShareTransaction`), and `tests/contracts/b117_task_next_status_test.go:168-174` (`b117AssertForcedAudit`).
- **Expected:** `entity_history` count for `('task', id)` increases by **exactly 1** per transition; `task_history` count stays **0**. Audit columns match canonical `EntityService` contract: (a) forward unforced → `notes = reason, rejection_reason IS NULL, forced = 0`; (b) unforced backward → `rejection_reason = reason, notes IS NULL, forced = 0` and rejection note (when sink configured) links to the **real non-zero `entity_history.id`** (`historyID > 0`, `b110Observe(t, "task.note-link", historyID, rejections[0].HistoryID)`); (c) forced → `forced = 1, notes = reason, rejection_reason IS NULL` (matching `b117_task_next_status_test.go:161`), and **with** a configured note sink (Viewer/HTTP) writes **exactly 1** rejection note with its `document_path` and real `history_id > 0` on both tx (`RecordPostHistoryNote`) and non-tx (`EntityService.createTransitionNote`), whereas **without** one (transactional CLI, `b117AssertForcedAudit`) writes **0** rejection notes.
- **Negative case:** Removing `SkipHistory = true` causes count = 2; passing `historyID = 0` fails `task.note-link`; adding `!a.opts.force` drops the Viewer/HTTP forced rejection note (0 instead of 1); running `RecordPostHistoryNote` when `a.tx == nil` creates duplicate notes (2 instead of 1); storing `rejection_reason` on `EntityService`-written forced transitions fails canonical audit contract.

### `TC-F02-002`: `TaskService` / adapter fallback when `EntityService.historyRepo == nil` and `NewTaskRepositoryAdapter` (`REQ-F-001`, `REQ-F-002`)
- **Technique / ISO 25010:** Decision Table / Functional Suitability, Reliability
- **Setup:** Three subcases: (a) `TaskService` with `entitySvc.historyRepo == nil`; (b) `taskEntityRepoAdapter` with `a.opts == nil` (both `historyRepo == nil` and non-nil); (c) `NewTaskRepositoryAdapter` registered inside `EntityService` (non-nil `historyRepo`) vs called directly outside `EntityService`.
- **Expected:** Every single subcase produces **exactly 1** `entity_history` row and **0** `task_history` rows. When `EntityService.historyRepo == nil` (subcase a), `TaskRepository` writes the row (`SkipHistory == false`) and persists caller-supplied `notes`, `rejectionReason`, and `force` verbatim per `REQ-F-001`.
- **Negative case:** Zero `entity_history` rows (silent lost history) or two rows (double-write) both fail.

### `TC-F02-003`: Direct `TaskRepository` status-update methods write `entity_history` only (`REQ-F-001`, `REQ-F-002`)
- **Technique / ISO 25010:** Equivalence Partitioning / Functional Suitability, Portability
- **Setup:** Call `UpdateStatus`, `UpdateStatusForced`, `UpdateStatusForcedWithUnblock`, `UpdateStatusTx`, `UpdateStatusIfCurrent`, `UpdateStatusIfCurrentTx`, and `StatusUpdateRaw` (with default `SkipHistory: false` and explicit `SkipHistory: true`) on isolated task rows.
- **Expected:** Default calls (`SkipHistory == false`) insert **1** `entity_history` row with `entity_type = 'task'`, canonical `dbconn.FormatTime` timestamp, and caller-supplied `notes`, `rejectionReason`, and `force` persisted **verbatim** per `REQ-F-001` (and **0** `task_history` rows). Explicit `SkipHistory: true` inserts **0** rows in both tables. Stale `Guarded: true` update inserts **0** rows in both tables.

### `TC-F02-004`: Epic and Feature cascade status updates write `entity_history` (`REQ-F-001`)
- **Technique / ISO 25010:** Equivalence Partitioning / Functional Suitability, Reliability
- **Setup:** Epic with 2 features and 3 child tasks (2 not yet `completed`, 1 already `completed`). Call `EpicRepository.CascadeStatusToFeaturesAndTasks` and `FeatureRepository.CascadeStatusToTasks`.
- **Expected:** Only tasks with `status <> targetTaskStatus` receive `entity_history` rows (`entity_type = 'task'`, `changed_by = 'shark-cli'`, `forced = 1`, canonical `changed_at`); `task_history` remains at **0** rows.

### `TC-F02-005`: Reopen, dependency hold, and auto-unblock write `entity_history` (`REQ-F-001`)
- **Technique / ISO 25010:** State Transition / Functional Suitability
- **Setup:** Task A blocks dependent Task B (`depends_on`). Complete Task A (auto-unblocks B), then reopen Task A (blocks B).
- **Expected:** Every transition (unblock, reopen, dependency hold) writes to `entity_history` with `entity_type = 'task'`, expected `notes`/`from_status`/`to_status`, `forced = 0`; `task_history` stays at **0** rows.

### `TC-F02-006`: `taskcreation.Creator` writes initial creation row to `entity_history` (`REQ-F-001`)
- **Technique / ISO 25010:** Equivalence Partitioning / Functional Suitability, Maintainability
- **Setup:** Create a task via `taskcreation.Creator.Create` in a temp project root.
- **Expected:** `entity_history` contains 1 row with `entity_type = 'task'`, `from_status IS NULL`, `to_status = initialStatus`, `notes = 'Task created'`, canonical `dbconn.FormatTime` timestamp; `task_history` has **0** rows.

### `TC-F02-007`: `TaskHistoryRepository` reads/writes exclusively via `entity_history` (`REQ-F-003`)
- **Technique / ISO 25010:** Equivalence Partitioning, BVA / Functional Suitability, Compatibility
- **Setup:** Seed rows directly in `entity_history` (with `entity_type = 'task'`, plus noise rows with `entity_type = 'bug'`), leaving `task_history` completely empty. Exercise `Create`, `ListByTask`, `ListRecent`, `ListWithFilters` (all filter combinations incl. `Since` with mixed timestamp formats), `GetHistoryByTaskKey`, `GetByID`, and `GetRejectionHistoryForTask`.
- **Expected:** All methods return the matching `task` rows (never `bug` rows); `Create` inserts into `entity_history` (`task_history` stays empty).

### `TC-F02-008`: `TemplateEnrichmentRepository.GetTaskEnrichment` reads `entity_history` (`REQ-F-003`, `I-04`)
- **Technique / ISO 25010:** Equivalence Partitioning / Functional Suitability
- **Setup:** Task with 2 `entity_history` rows (`draft → development`, `development → review`) and **0** `task_history` rows; plus a nonexistent task ID `999999`.
- **Expected:** Existing task returns `PreviousStatus == "development"`; nonexistent task returns zero-valued `&config.TemplateEnrichmentData{}` and `nil` error.

### `TC-F02-009`: `databaseHasData` detects `entity_history`-only and `task_history`-only DBs (`REQ-F-004`)
- **Technique / ISO 25010:** Equivalence Partitioning, BVA / Functional Suitability, Compatibility, Reliability
- **Setup:** 4 temp SQLite DBs: (a) initialized empty DB, (b) only 1 `entity_history` row, (c) only 1 `task_history` row, (d) partial DB missing `entity_history` table.
- **Expected:** (a) `false`, (b) `true`, (c) `true`, (d) `false` (no error).

### `TestTC001_I01_F02AlreadyV37Reconciliation`: Already-v37 local SQLite reconciliation (`I-01`, `REQ-F-005`)
- **Technique / ISO 25010:** BVA, Equivalence Partitioning, Counterfactual / Functional Suitability, Reliability, Portability
- **Setup:** Initialize fresh v37 SQLite DB (`schema_version = 37`), then insert intervening legacy `task_history` writes covering: `NULL` `old_status`, close repeated transitions within 2s (`review→development @ 00:00:00`, `development→review @ 00:00:01`, missing `review→development @ 00:00:01`), orphan `task_id` absent from `tasks`, exact duplicate multiplicity (2 identical `task_history` rows vs 1 `entity_history`), and dual-write `CURRENT_TIMESTAMP` vs `dbconn.FormatTime` with blank `UpdateStatusIfCurrentTx` metadata. Reopen via `db.InitImmediateDB` / `dbinit.Init` (`ApplySchemaIfNeeded`).
- **Expected:** `UnmatchedTaskHistoryQuery` returns `0` rows after reopen; dual-write pair remains `1` logical `entity_history` row; close repeated transition and orphan row are inserted verbatim; second reopen inserts `0` duplicates. Counterfactual test removing reconciliation from `ApplySchemaIfNeeded` fails.

### `TC-F02-010`: Already-v37 reconciliation on default Turso (`skip_migrations: false`, live `sqld 0.24.32`) (`I-01`, `REQ-F-005`)
- **Technique / ISO 25010:** BVA, Counterfactual / Functional Suitability, Reliability, Portability
- **Setup:** Start ephemeral `sqld 0.24.32` (`startEphemeralSQLD`), initialize v37, inject same intervening legacy `task_history` fixture as `TestTC001_I01_F02AlreadyV37Reconciliation`. Reopen via `dbinit.Init` with `skip_migrations: false` (`ApplySchemaAndMigrations`).
- **Expected:** `0` unmatched rows, `1` logical row per dual-write pair, `0` duplicates on retry. Counterfactual removing `ApplySchemaAndMigrations` reconciliation call fails. Zero `t.Skip` bypasses.

### `TC-F02-011`: Already-v37 reconciliation on fast Turso (`skip_migrations: true`, live `sqld 0.24.32`) (`I-01`, `REQ-F-005`)
- **Technique / ISO 25010:** BVA, Counterfactual / Functional Suitability, Reliability, Portability
- **Setup:** Same as `TC-F02-010`, reopening via `dbinit.Init` with `skip_migrations: true` (`ApplySchemaIfNeeded`).
- **Expected:** `0` unmatched rows, `1` logical row per dual-write pair, `0` duplicates on retry. Counterfactual removing `unmigrated_task_history` detector arm fails.

### `TC-F02-012`: `GetCompletionEvents` covers all 4 sprint entity types & preserves `'change_card'` (`X-16`, `REQ-F-006`)
- **Ownership split (`F3`):** Repository/service unit assertions live in `T-E43-F02-004` (`internal/repository/sprint/analytics_test.go`, `internal/services/sprint_analytics_service_test.go`); full production caller-path assertions through `cli/service_accessors.go`, `cli/commands/sprint_reports.go`, and `viewer/server/wire.go` live in `T-E43-F02-005` (`tests/contracts/e43_f02_analytics_test.go`).
- **Technique / ISO 25010:** Decision Table, Counterfactual / Functional Suitability
- **Setup:** Sprint containing `task` (`id=1`), `bug` (`id=1`), `change_card` (`id=1`), and `tech_debt` (`id=1`) with differing completion dates and sizes, plus an `epic` noise row. `entity_history` stores `'change'` for the change card. Call `SprintAnalyticsService.GetBurndown` through `cli/service_accessors.go` and `viewer/server/wire.go`.
- **Expected:** Completion events include all 4 sprint-eligible types (excluding `epic`), emit `EntityType == "change_card"` for the change card (never `"change"`), and accurately decrement daily `actual_remaining`. Counterfactual fails if `'change'` is emitted or any non-task type is dropped.

### `TC-F02-013`: `GetCompletionEvents` mixed timestamp format boundaries (`X-16`, `REQ-F-006`)
- **Technique / ISO 25010:** BVA / Functional Suitability, Portability
- **Setup:** Seed completion events using `dbconn.FormatTime` (`...Z`/`...+00:00`), `CURRENT_TIMESTAMP` (`YYYY-MM-DD HH:MM:SS`), and legacy `+0000 UTC` exactly at `startDate`, `endDate`, `startDate - 1s`, and `endDate + 1s`.
- **Expected:** Exact boundary rows included; outside rows excluded; ascending order matches chronological instant regardless of text format.

### `TC-F02-014`: `GetCycleTimeByPhase` overlapping `id = 1` isolation & phase-only grouping (`X-16`, `REQ-F-007`)
- **Ownership split (`F3`):** Repository/service unit assertions live in `T-E43-F02-004`; production caller-path assertions through `cli/service_accessors.go` and `viewer/server/wire.go` live in `T-E43-F02-005` (`tests/contracts/e43_f02_analytics_test.go`).
- **Technique / ISO 25010:** Equivalence Partitioning, Counterfactual / Functional Suitability
- **Setup:** Same mixed-entity sprint with overlapping numeric `id = 1` across `task`, `bug`, `change_card` (`'change'` in `entity_history`), and `tech_debt`, each transitioning through `development` → `review` → `completed` with distinct durations (plus a `NULL` `from_status` creation row). Invoke via `GetSummary(ctx, key, true)` through both `service_accessors.go` and `viewer/server/wire.go`.
- **Expected:** `development` and `review` average days equal the exact mathematical mean across the 4 independently paired entity timelines; creation row (`from_status IS NULL`) is excluded. Counterfactual omitting `entity_type` from either the self-join or the `MIN` subquery fails because cross-entity pairing alters the averages.

### `TC-F02-015`: `E19-F04` Case 3a (history + empty `work_sessions`) & Case 3b (no paired transitions) (`X-16`, `REQ-F-007`)
- **Technique / ISO 25010:** State Transition, Equivalence Partitioning / Functional Suitability, Usability, Reliability
- **Setup:** (3a) Mixed-entity sprint with paired `entity_history` transitions and `0` rows in `work_sessions`. (3b) Sprint with `0` `entity_history` rows (and subcase with single non-paired creation row only).
- **Expected:** (3a) `GetCycleTimeByPhase` returns non-empty slice; `SprintSummaryResult.CycleTimeByPhase` is non-nil and populated; ASCII table prints `Cycle Time by Phase`. (3b) `GetCycleTimeByPhase` returns `[]PhaseTimeRow{}` (no error); `CycleTimeByPhase` is `nil`; JSON emits `"cycle_time_by_phase": null` (present, not omitted, not `[]`); CLI prints exact string `No session data available (install E13 for cycle-time tracking)`.

### `TC-F02-016`: `E19-F04` JSON & DTO contract shape preservation (`X-16`, `REQ-F-007`)
- **Ownership split (`F3`):** Repository/service DTO shape assertions live in `T-E43-F02-004`; production CLI/Viewer JSON assertions live in `T-E43-F02-005` (`tests/contracts/e43_f02_analytics_test.go`).
- **Technique / ISO 25010:** Contract Surface Enumeration / Compatibility
- **Setup:** Marshal `BurndownResult` and `SprintSummaryResult` (both `detailed=false` and `detailed=true`) from the real mixed-entity DB.
- **Expected:** `cycle_time_by_phase` JSON elements contain **only** keys `"phase"` and `"average_days"` (no `"entity_type"` key). When `detailed=false`, `cycle_time_by_phase` is `null` (not omitted). All existing burndown/summary JSON keys remain unchanged.

### `TC-F02-017`: Sprint analytics performance & `EXPLAIN QUERY PLAN` (`NFR-001`)
- **Technique / ISO 25010:** BVA / Performance Efficiency
- **Setup:** Extend `internal/repository/sprint/analytics_test.go` scale fixture (50 sprints / 1000 tasks + non-task entities) and run `EXPLAIN QUERY PLAN` for both `GetCompletionEvents` and `GetCycleTimeByPhase`.
- **Expected:** Both execute in `< 2s`; query plans show `SEARCH` on `idx_entity_history_lookup` or `idx_entity_history_entity_time` (no unindexed full-table `SCAN entity_history`).

### `TC-F02-018`: `TD-292` `L4` same-second ordering after F02 rollback (`REQ-F-008`)
- **Technique / ISO 25010:** State Transition, BVA / Functional Suitability, Reliability, Portability
- **Setup:** On both SQLite and live `sqld 0.24.32`, seed an unpaired F02 creation row (`from_status IS NULL`, `to_status = 'draft'`) and same-second `task_history`-only transitions (`draft -> development -> review`) simulating an N-1 rollback window. Run reconciliation via `ApplySchemaIfNeeded`.
- **Expected:** Unpaired creation row stays ranked first (`isCreation = true`), and equal-`sortMS` transitions honor `from_status -> to_status` chain links when unambiguous.

### `TC-F02-019`: `TD-292` `L3` client clock-ahead creation row ordering (`REQ-F-008`)
- **Technique / ISO 25010:** BVA / Functional Suitability, Reliability
- **Setup:** Seed a task whose lowest-id `task_history` creation row (`old_status IS NULL`) has timestamp `21:09:23.050` while its subsequent transition has DB-clock timestamp `21:09:22`. Run reconciliation.
- **Expected:** Creation row ranks before the transition; latest status and history order remain correct.

### `TC-F02-020`: N-1 rollback retention, `migrate_statuses.go` immutability, live-Turso isolation, & quality gates (`REQ-F-009`, `NFR-002`..`005`)
- **Technique / ISO 25010:** Contract Surface Enumeration, Attack-Class Enumeration / Reliability, Security, Maintainability
- **Setup / Checks:** Verify `task_history` table and all 3 v36 indexes (`idx_task_history_task_id`, `idx_task_history_timestamp`, `idx_task_history_rejection_reason`) exist unmodified with `CurrentSchemaVersion == 37`; verify `git diff -- internal/cli/commands/migrate_statuses.go` is empty; verify `TestRunTdGet_Success` (`internal/cli/commands/tech_debt_test.go:216`) isolates via `t.TempDir()` + `t.Setenv` clearing all 10 DB env vars; verify no dynamic string interpolation in changed SQL; verify zero non-test `INSERT`/`SELECT`/`FROM` against `task_history` outside `internal/db/` reconciliation and `internal/init/database.go:70`; run all gates inside a single stripped shell: `sh -c 'unset SHARK_DB_BACKEND SHARK_DB_URL SHARK_DB_AUTH_TOKEN SHARK_AUTH_TOKEN_FILE TURSO_DATABASE_URL TURSO_AUTH_TOKEN WW_SHARK_DB_BACKEND WW_SHARK_DB_URL WW_SHARK_DB_AUTH_TOKEN WW_SHARK_DB_AUTH_TOKEN_FILE; export SHELL=/bin/bash TMPDIR=/var/tmp; make fmt && make lint && make lint-sqld && make test && make test-sqld && make test-bench && make check-file-length BASELINE=<base>'`.
- **Expected:** All checks pass cleanly with zero skipped `sqld` tests, zero live-Turso connection attempts, every changed/new production `.go` file `<= 500` LOC (including split `internal/taskcreation/creator.go`), and no growth in pre-existing >500-LOC test files per `make check-file-length` (keeping `tests/contracts/e43_interactions_test.go` untouched at 455 LOC).

### `TestTC004_I04EntityHistoryAndTemplateEnrichContract`: `I-04` contract stability (`I-04`, `REQ-F-003`)
- **Technique / ISO 25010:** Contract Surface Enumeration / Functional Suitability, Maintainability
- **Setup:** In `tests/contracts/e43_f02_reconcile_test.go`, call `EntityHistoryRepository.{Create,ListByEntity}` and `TemplateEnrichmentRepository.GetTaskEnrichment` against both a seeded task and a missing task ID.
- **Expected:** Confirms final query signatures and zero-valued struct return on `sql.ErrNoRows` for `E43-F04`'s `repoerr` audit.

## Integration Scenarios

1. **Local SQLite full cutover (`UAT-03`, `I-01`):** Seed v37 DB with intervening legacy `task_history` writes → reopen via `dbinit.Init` → verify `0` unmatched rows → execute transitions across `task`, `epic`, `feature`, `bug`, `change_card`, `tech_debt` → confirm `0` new `task_history` rows → run `databaseHasData` → query `templateenrich` and `SprintAnalyticsService`.
2. **Live Turso `sqld 0.24.32` dual-mode reconciliation (`UAT-03`, `I-01`):** Execute `TC-F02-010` (`skip_migrations: false`) and `TC-F02-011` (`skip_migrations: true`) against ephemeral `sqld 0.24.32`, proving no dependency on `E43-F03`.
3. **Shipped `E19-F04` mixed-entity analytics (`UAT-03`, `X-16`):** Drive `sprint_reports.go` CLI, `service_accessors.go`, and `viewer/server/wire.go` end-to-end against real mixed-entity SQLite DB (`id = 1` overlap, Case 3a/3b, ASCII & JSON).
4. **Handoff to `E43-F04` (`I-04`):** `TestTC004_I04EntityHistoryAndTemplateEnrichContract` proves `entityhistory` & `templateenrich` readiness for `E43-F04`'s `repoerr` work.

## Test Infrastructure

### Existing Infrastructure to Reuse
- `tests/contracts/e43_f02_reconcile_test.go` (required new file for `TestTC001_I01_F02AlreadyV37Reconciliation` and `TestTC004_I04EntityHistoryAndTemplateEnrichContract`) and `tests/contracts/e43_f02_analytics_test.go` (required new file for `X-16` `E19-F04` mixed-entity e2e) — keeps `tests/contracts/e43_interactions_test.go` untouched at 455 LOC (`<= 500` LOC).
- `internal/db/dual_backend_sqld_test.go` (`startEphemeralSQLD`, `openFreshV37SQLD`, `TestSQLD_TC012_DualReconciliationSeamsAndMissingTables`) — reuse for live `sqld 0.24.32` tests (`make test-sqld`, zero `t.Skip`).
- `internal/repository/sprint/analytics_test.go` (`TestGetCompletionEvents`, `TestGetCycleTimeByPhase_WithHistory`, `TestGetCycleTimeByPhase_NoHistory`, `TestExplainQueryPlan_*`, `TestPerformance_Analytics`).
- `internal/services/sprint_analytics_service_test.go` (`TestGetBurndown_ActualRemaining_FromCompletionEvents`, `TestGetBurndown_NonTaskCompletionReducesActualRemaining`).
- `internal/init/database_test.go` (`TestCreateDatabase*`).
- `internal/services/task_service_test.go` (`mockEntityHistoryRecorder` at `:2493,2959,3291,3357,3411,3473,3524`).
- `internal/repository/task/{history_test.go,dependency_cross_feature_test.go,dependency_selection_test.go,dependency_split_characterization_test.go,repository_split_characterization_test.go,repository_test.go}` — update assertions targeting `task_history` to assert `entity_history` (and `0` rows in `task_history`).

### New Helpers Needed
- Minimal mixed-entity sprint fixture helper inside `tests/contracts/` (seeds `task`, `bug`, `change_card`, `tech_debt` all with `id = 1`, differing completion dates/sizes, and mixed timestamp formats).
- Minimal `seedInterveningLegacyTaskHistory` helper reused across SQLite (`I-01`) and `sqld 0.24.32` (`TC-F02-010`, `TC-F02-011`) startup-path reconciliation tests.

## Codex Test-Plan Red-Team

Not executed in this single-worker dispatch (no `codex_command` was provided). All ACs were manually audited against open-endedness, ISTQB technique fit, ISO 25010 completeness, observability, negative cases, and caller-path contracts prior to approval.

## Recommendations

- [x] Ready for task generation & development (zero blocking spec drift; every AC has ISTQB technique, ISO 25010 row, observability check, caller-path contract, and concrete edge/negative cases; `I-01`, `I-04`, `X-15`, and `X-16` covered).
