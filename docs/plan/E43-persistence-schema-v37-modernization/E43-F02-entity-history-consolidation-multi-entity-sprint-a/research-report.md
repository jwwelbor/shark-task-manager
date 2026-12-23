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

# E43-F02 Research Report: `entity_history` Consolidation & Multi-Entity Sprint Analytics

## Scope

Consolidate all active runtime `task_history` writers and readers onto `entity_history` while preserving the `task_history` table unmodified for N-1 binary rollback (`CurrentSchemaVersion` stays `37`; zero new tables or migrations), verify already-v37 cutover reconciliation under `E43-F01`'s shared `WITH RECURSIVE` 1-to-1 `UnmatchedTaskHistoryQuery` CTE across all normal startup paths (local SQLite and Turso `skip_migrations: false` and `true`, with no `E43-F03` dependency), extend `SprintAnalyticsRepository` (`GetCompletionEvents`, `GetCycleTimeByPhase`) across `task`, `bug`, `change_card`, and `tech_debt` with shipped `E19-F04` re-verification (`X-16`), update `databaseHasData` in `internal/init/database.go`, and triage `TD-292` `L4` (plus `L2`/`L3` context) from `E43-F01` UAT Round 11.

Primary scope: [feature.md](feature.md). Shared vocabulary (reused from [E43 research-report.md](../research-report.md) and [architecture.md](../architecture.md)):
- **Canonical `entity_type`:** `models.EntityType*` constants (`internal/models/entity_note.go:12-26`); change cards are stored as `'change'` in `entity_history` and other polymorphic tables.
- **Sprint `entity_type`:** `'change_card'`, used exclusively in `sprint_assignments` and emitted in `TaskCompletionEvent.EntityType` (`internal/repository/sprint/analytics_types.go:36-41`).
- **Dual-write window:** The transition path where `TaskService` routes through `EntityService`, calling both `TaskRepository.StatusUpdateRawDetailedWithTx` (`insertStatusHistory`) and `EntityService.recordTransitionHistory`.
- **N-1 rollback safety:** Retaining the `task_history` table unmodified with all three v36 indexes so an N-1 binary rollback still finds and writes to it; `internal/cli/commands/migrate_statuses.go` continues leaving audit history untouched.
- **Cutover reconciliation:** Running `E43-F01`'s shared `UnmatchedTaskHistoryQuery` CTE and `BackfillTaskHistoryToEntityHistory` helper on an already-v37 database (`schema_version = 37`) that received intervening legacy `task_history` writes.
- **Phase-only grouping:** `GetCycleTimeByPhase` pairs consecutive transitions per `(entity_type, entity_id)` while aggregating output strictly by `phase` (`PhaseTimeRow{Phase, AverageDays}`, no `entity_type` field).

**Explicit non-goals for E43-F02:** Dropping `task_history` (deferred to N+1), migrating `db.InitDB` in `internal/init/database.go:39` (owned by `E43-F03`), modifying `internal/cli/commands/migrate_statuses.go`, or changing `repoerr` mappings / worksession median logic (owned by `E43-F04`).

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E43-persistence-schema-v37-modernization/E43-F02-entity-history-consolidation-multi-entity-sprint-a/feature.md; internal/models/entity_note.go; docs/plan/E43-persistence-schema-v37-modernization/research-report.md
- [x] `affected_implementation_or_contract` — Evidence: internal/repository/task/repository_status.go; internal/repository/task/repository_status_raw.go; internal/repository/task/history.go; internal/repository/task/dependency_block.go; internal/repository/task/dependency_unblock.go; internal/repository/epic/repository_status.go; internal/repository/feature/repository_status.go; internal/repository/templateenrich/repository.go; internal/taskcreation/creator.go; internal/init/database.go; internal/repository/sprint/analytics.go; internal/services/sprint_analytics_service.go
- [x] `related_work` — Evidence: docs/plan/E43-persistence-schema-v37-modernization/epic.md; docs/plan/E43-persistence-schema-v37-modernization/architecture.md; docs/plan/E43-persistence-schema-v37-modernization/E43-interaction-map.md; docs/plan/E43-persistence-schema-v37-modernization/E43-cross-epic-map.md; docs/plan/E43-persistence-schema-v37-modernization/uat-plan.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/feature.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F03-unified-db-init-backend-registry-immediate-dsn-har/feature.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F04-worksession-median-fix-co-located-tests-repoerr-st/feature.md; docs/review/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/uat-20261222T220855Z-E43-F01.md; docs/plan/E19-sprint-management-planning-system/E19-F04-sprint-analytics-velocity-burndown-summary/test-plan.md
- [x] `pattern_contract` — Evidence: internal/repository/entityhistory/repository.go; internal/repository/dbconn/db.go; internal/models/status_update.go; internal/services/sprint_analytics_dto.go; internal/cli/commands/sprint_reports.go; docs/brownfield-docs/migration/validation-criteria.md
- [x] `dependency_impact` — Evidence: internal/services/task_service_transition.go; internal/services/task_service_entity_adapter.go; internal/services/entity_transition.go; internal/services/task_repo_adapter.go; internal/services/task_history_service.go; internal/services/task_service.go; internal/services/task_service_test.go; internal/cli/services_global.go; internal/cli/service_accessors.go; internal/viewer/server/wire.go; internal/viewer/server/wire_helpers.go; internal/status/status.go
- [x] `cross_boundary_risks` — Evidence: internal/db/history_reconcile.go; internal/db/history_reconcile_order.go; internal/db/history_reconcile_causal.go; internal/db/migration_v37_claims.go; internal/dbinit/init.go; internal/repository/sprint/analytics.go; internal/cli/commands/migrate_statuses.go
- [x] `alternatives` — Evidence: internal/models/status_update.go; internal/services/task_service_entity_adapter.go; internal/services/entity_transition.go; internal/repository/task/history.go; internal/db/history_reconcile_causal.go; docs/brownfield-docs/migration/validation-criteria.md

## Capability map

| Capability | Decision | Evidence and relationship |
|---|---|---|
| `E43-F01` Schema v37 baseline & `UnmatchedTaskHistoryQuery` / `BackfillTaskHistoryToEntityHistory` (`I-01`) | REUSE | `internal/db/history_reconcile.go` (`:300`), `internal/db/history_reconcile_order.go` (`:39`), `internal/db/schema_repair.go:120`, and `internal/db/health.go:60` already implement and wire the shared `WITH RECURSIVE` 1-to-1 CTE and backfill into both `ApplySchemaIfNeeded` and `ApplySchemaAndMigrations`. Reuse directly; verify cutover reconciliation across local SQLite and live `sqld 0.24.32` without adding migrations or depending on `E43-F03`. |
| `EntityHistoryRepository` (`internal/repository/entityhistory/repository.go`) | REUSE | Already provides `Create` (`:70`), `CreateTx` (`:220`), `ListByEntity` (`:112`), `ListByEntityTx` (`:118`), and canonical `dbconn.FormatTime` binding (`:94`), with indexes `idx_entity_history_lookup`, `idx_entity_history_time`, and `idx_entity_history_entity_time` (`internal/db/baseline_tables.go:355-357`). |
| `TaskRepository` / `EpicRepository` / `FeatureRepository` / `templateenrich` / `taskcreation` history paths | EXTEND | Migrate remaining active `task_history` writers/readers to `entity_history` while adding dual-write suppression on `StatusUpdateParams` so `TaskService → EntityService` emits exactly one `entity_history` row. |
| `SprintAnalyticsRepository` & shipped `E19-F04` (`X-16`) | EXTEND | Widen `GetCompletionEvents` and `GetCycleTimeByPhase` from `task`-only `task_history` to all four sprint-eligible entity types on `entity_history` (`change_card` → `'change'`, emitted as `'change_card'`), preserving `PhaseTimeRow`/`AnalyticsPhaseTimeRow`/`PhaseTime{Phase, AverageDays}`, Case 3a/3b, and ASCII/JSON output shapes. |
| `internal/init/database.go` `databaseHasData` | EXTEND | Add `entity_history` alongside `task_history` at `internal/init/database.go:70`; leave `db.InitDB` (`:39`) to `E43-F03`. |
| `E43-F01` UAT R11 `TD-292` `L4` (same-second rollback order in `history_reconcile_causal.go`) | EXTEND | `uat-20261222T220855Z-E43-F01.md` explicitly assigns `L4` ("decide in F02"). Tighten `assignCausalAnchors` / `compareEHOrderRows` in `internal/db/history_reconcile_causal.go` to keep creation rows first and consider status-chain tie-breaking if in-scope; track `L2`/`L3` explicitly (see Decisions). |
| `internal/cli/commands/migrate_statuses.go` audit immutability | REUSE | Intentionally leaves `task_history` untouched (`:112,250,298`); keep untouched in `E43-F02`. |
| `E43-F04` `repoerr` & `templateenrich`/`entityhistory` contract (`I-04`) | REUSE | Keep `templateenrich` returning zero-valued `*config.TemplateEnrichmentData{}` on `sql.ErrNoRows` (`internal/repository/templateenrich/repository.go:81,142,202`) and preserve clean `entityhistory` signatures so `E43-F04` can apply `repoerr` without churn. |
| `E43 → E44` staged persistence contract (`X-15`) | REUSE | Remains `contract-only` (E44 `draft` / E44-F01..F03 `draft`, closure key `X-15-E44-persistence-consumer-contract-coverage`). |

## Findings

### 1. Dual-write prevention between `EntityService` and `TaskRepository` (verified — critical risk)

Directly verified call chain:
1. `TaskService.transitionStatus` (`internal/services/task_service_transition.go:119-165`) and `transitionStatusWithTx` (`:62-104`) delegate to `EntityService.TransitionStatus` / `TransitionStatusWithTx` / `TransitionReviewReworkWithTx` using `taskEntityRepoAdapter`.
2. `taskEntityRepoAdapter.UpdateStatus` (`internal/services/task_service_entity_adapter.go:104-127`) and `UpdateStatusIfCurrent` (`:129-151`) build `models.StatusUpdateParams` (`statusParams`, `:169-191`) and call `writeStatus` → `StatusUpdateRawDetailed` / `StatusUpdateRawDetailedWithTx` (`internal/repository/task/repository_status_raw.go:68-86`).
3. `StatusUpdateRawDetailedWithTx` calls `insertStatusHistory` (`internal/repository/task/repository_status.go:246-261`), which **currently writes to `task_history`**.
4. Immediately afterward, `EntityService.persistTransition` (`internal/services/entity_transition.go:336-350`) calls `recordTransitionHistory` (`:355-372`), which **already writes a row to `entity_history`** via `s.historyRepo` (`Create` or `CreateTx`).
5. `internal/services/task_service_test.go` wires `mockEntityHistoryRecorder` at lines `:2493,2959,3291,3357,3411,3473,3524`.

**Additional bypass/fallback paths to handle:**
- `taskEntityRepoAdapter.UpdateStatus` fallback when `a.opts == nil` (`internal/services/task_service_entity_adapter.go:105-111`) calls `a.repo.UpdateStatus(ctx, id, ..., nil, nil)` directly.
- `taskEntityRepoAdapter.UpdateStatusIfCurrent` fallback when `a.opts == nil` (`:139-145`) calls `a.repo.UpdateStatusIfCurrent(...)` directly.
- `NewTaskRepositoryAdapter` (`internal/services/task_repo_adapter.go:33-42`) wraps `TaskAdapterRepository` and delegates `UpdateStatus` directly to `a.repo.UpdateStatus(ctx, id, ..., nil, nil)`. Callers include `internal/viewer/server/wire_helpers.go:92`, `internal/cli/services_global.go:93`, `internal/gatepersist/persist_sqlite_tx_test.go:101`, `internal/services/question_blocker_test.go:189`, `internal/services/rework_resume_service_test.go:193`, `internal/services/sprint_service_test.go:7616`, `internal/services/claim_note_case_test.go:30`, `internal/services/plan_hierarchy_edges_test.go:77`, and `internal/services/entity_adapter_test.go`.

**Implication:** Simply changing `insertStatusHistory`'s SQL table from `task_history` to `entity_history` would **double-insert** two `entity_history` rows on every `TaskService` transition (one from `insertStatusHistory` and one from `EntityService.recordTransitionHistory`, including with differing metadata when `UpdateStatusIfCurrentTx` or `a.opts == nil` runs). Adding `SkipHistory bool` to `models.StatusUpdateParams` (`internal/models/status_update.go:85`) — set by `taskEntityRepoAdapter.statusParams` when `EntityService` owns history recording (and checking whether `EntityService.historyRepo` is non-nil / auditing `NewTaskRepositoryAdapter` callers and `a.opts == nil` fallbacks) — ensures:
- `TaskService` / `EntityService` transitions write **1** `entity_history` row and **0** `task_history` rows.
- Direct `TaskRepository` callers (`SkipHistory: false`, `UpdateStatus`, `UpdateStatusForced`, `UpdateStatusIfCurrent`) write **1** `entity_history` row (using canonical `dbconn.FormatTime(time.Now())` for `changed_at`) and **0** `task_history` rows.
- Note on `createRejectionNote`: when `SkipHistory` is true, `historyID` passed to `r.createRejectionNote` (`repository_status_raw.go:82`) becomes `0` — matching `EntityService.createTransitionNote` (`internal/services/entity_transition.go:379,388`), which already passes `0`!

### 2. Complete runtime `task_history` cutover inventory (verified)

**Active SQL writers to migrate to `entity_history` (0 new runtime writes to `task_history`):**
- `internal/repository/task/repository_status.go:246-261` (`insertStatusHistory`) — note: bind `changed_at` with `dbconn.FormatTime(time.Now())`, `entity_type = 'task'`, `from_status`, `to_status`, `changed_by`, `notes`, `rejection_reason`, `forced`.
- `internal/repository/task/repository_status_raw.go:76` (calls `insertStatusHistory`; update doc comment at `:19` and skip when `params.SkipHistory`).
- `internal/repository/task/dependency_block.go:128` (`reopenTaskInTx`) and `:186` (`writeDependencyHold`).
- `internal/repository/task/dependency_unblock.go:238` (`unblockTaskInTx`).
- `internal/repository/task/history.go:46` (`TaskHistoryRepository.Create`).
- `internal/repository/epic/repository_status.go:189` (`CascadeStatusToFeaturesAndTasksWithTx`).
- `internal/repository/feature/repository_status.go:149` (`cascadeStatusToTasksWithTx`).
- `internal/taskcreation/creator.go:324` (`INSERT INTO task_history ...` — also switch timestamp binding to `dbconn.FormatTime(history.Timestamp)` when writing `entity_history`).

**Active SQL readers to migrate to `entity_history` (0 new runtime reads from `task_history`):**
- `internal/repository/task/history.go`: `ListByTask` (`:76`), `ListRecent` (`:118`), `ListWithFilters` (`:165`), `GetHistoryByTaskKey` (`:265`), `GetByID` (`:308`), `GetRejectionHistoryForTask` (`:335`).
- `internal/repository/templateenrich/repository.go:29` (`GetTaskEnrichment` subquery: change to `SELECT from_status FROM entity_history WHERE entity_type = 'task' AND entity_id = t.id ORDER BY changed_at DESC, id DESC LIMIT 1`; keep returning zero-valued `*config.TemplateEnrichmentData{}` on `sql.ErrNoRows` for `I-04`).
- `internal/repository/sprint/analytics.go:294` (`GetCompletionEvents`) and `:364-369` (`GetCycleTimeByPhase`).
- `internal/init/database.go:70` (`databaseHasData`): change `tables := []string{"epics", "features", "tasks", "task_history"}` to include `"entity_history"` alongside `"task_history"`. Leave `db.InitDB` at `:39` for `E43-F03`.

**Caller audit of `TaskHistoryRepository` / `TaskHistoryService`:**
- Production wiring sites using `NewTaskHistoryRepository`: `internal/cli/services_global.go:257`, `internal/viewer/server/wire_helpers.go:74`, `internal/status/status.go:66` (field unused in shown slice; verify full `status.go` during implementation), plus `internal/taskcreation/creator.go:33,61`, `internal/cli/service_accessors.go:81`, `internal/viewer/server/wire.go:316`, `internal/services/task_history_service.go:27-137`, `internal/services/task_service.go:132-319`, and `internal/repository/aliases.go:247,268`.
- Migrating `TaskHistoryRepository`'s SQL queries in `internal/repository/task/history.go` directly onto `entity_history WHERE entity_type = 'task'` (preserving its method signatures and `models.TaskHistory` projection) closes **all** deprecated `TaskHistoryRepository` / `TaskHistoryService` runtime reads/writes in one surgical change with zero churn to `E44` service interfaces, while `task_history` remains intact in SQLite/Turso for N-1 rollback. (Test suites in `internal/taskcreation/*_test.go`, `internal/repository/task_repository_test.go`, `internal/repository/task/repository_task_metadata_update_test.go` that assert against `TaskHistoryRepository` will automatically verify `entity_history` backing, plus explicit assertions verifying `0` rows written to `task_history`.)

**Comment-only / intentionally untouched references:**
- `internal/cli/commands/migrate_statuses.go:112,250,298` — **leave untouched** (audit immutability).
- Comments/help text to update where touched (or keep minimal): `internal/repository/task/repository_status_raw.go:19`, `internal/repository/sprint/analytics_types.go:45,48`, `internal/services/sprint_analytics_service.go:124,180`, `internal/services/task_repo_adapter.go:24`, `internal/services/entity_adapter.go:58`, `internal/services/entity_history_service.go:20`, `internal/services/entity_transition.go:126`, `internal/cli/commands/task_note.go:19`, `internal/config/template/helpers_related.go:285`.

### 3. Already-v37 cutover reconciliation (`I-01`, no `E43-F03` dependency)

Directly verified `E43-F01` seams already in the worktree:
- `UnmatchedTaskHistoryQuery` (`internal/db/history_reconcile.go:300`) uses `taskHistoryPairMatchExpr` (`:17-31`): exact `e.changed_at IS t.timestamp` OR forward-only integer-ms `(e.eh_ms - t.th_ms) BETWEEN 0 AND 2050` with the `NOT (t.th_is_last = 1 AND e.eh_id != e.eh_last_id AND EXISTS (...))` tail guard.
- `BackfillTaskHistoryToEntityHistory` (`internal/db/history_reconcile_order.go:39`) is wired into `migration_v37.go` and `schema_repair.go:142,166` (both `ApplySchemaIfNeeded` via `health.go:60` and `ApplySchemaAndMigrations` unconditionally).
- **Three normal startup paths to prove in E43-F02 (without `E43-F03`):**
  1. Local SQLite: `db.InitImmediateDB` / `dbinit.Init` (`internal/dbinit/init.go:172`) → `ApplySchemaIfNeeded`.
  2. Default Turso (`skip_migrations: false`, live `sqld 0.24.32`): `dbinit.Init` → `applyTursoSchema` (`internal/dbinit/init.go:233-243`) → `ApplySchemaAndMigrations`.
  3. Fast Turso (`skip_migrations: true`, live `sqld 0.24.32`): `dbinit.Init` → `applyTursoSchema` → `ApplySchemaIfNeeded`.
- **Counterfactual obligation:** Tests must fail if the reconciliation call is removed from either `ApplySchemaIfNeeded` or `ApplySchemaAndMigrations` on an already-v37 DB with intervening legacy `task_history` writes (including `NULL` `old_status`, close repeated transitions within 2s, orphan `task_id`, and dual-write `CURRENT_TIMESTAMP` vs `dbconn.FormatTime` with blank `UpdateStatusIfCurrentTx` metadata yielding 1 logical row), asserting `0` missing rows and `0` duplicates on retry.

### 4. `TD-292` findings from E43-F01 UAT Round 11 (verified)

Source: `docs/review/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/uat-20261222T220855Z-E43-F01.md`.
- **`L4` (explicitly "decide in F02"):** Same-second order after an F02 rollback into a `task_history`-only writer produced out-of-order rows for `169/2,000` tasks (SQLite) and `9/100` (sqld), with latest status always correct (`0` wrong). Root cause verified in `internal/db/history_reconcile_causal.go:127-172`:
  - `assignCausalAnchors` (`:127-156`) sets `rows[i].isCreation = false` for **all** unpaired `entity_history` rows (`:153`), even when an unpaired `entity_history` row has `normFrom == ""` (a creation row written by F02 without a `task_history` partner)!
  - `compareEHOrderRows` (`:158-172`) sorts `isCreation` first (`:165-167`), so an unpaired F02 creation row can sort **after** a `task_history`-only transition in the same millisecond/second.
  - Even better: check `rows[i].normFrom == ""` (or preserve creation-row precedence for the task's lowest-id `normFrom == ""` row) and consider using the `from_status -> to_status` transition chain as a tie-breaker within equal `sortMS` buckets.
- **`L2` (`internal/db/migration_v37_claims.go:224-227`):** `readClaimRowsForCanonicalizationTx` uses `epochSecondsExpr` (`internal/db/history_reconcile.go:7-9`), which only replaces `' +0000 UTC'` with `'Z'` and lost the 19-char fallback for older formats like `+0000 UTC m=+0.0123` or `-0600 CST` (whereas `heartbeatAgeSecondsExpr` in `internal/repository/claim/claim_repository.go:74` keeps it). Zero claim writers currently emit those formats (`CURRENT_TIMESTAMP` only). **Not blocking E43-F02** — fix opportunistically in `epochSecondsExpr` or defer to a small follow-up ticket (`TD-292` / `E43-F03`), keeping E43-F02 scope focused.
- **`L3` (`internal/db/history_reconcile_order.go:306-307` + `internal/taskcreation/creator.go:171`):** Creation uses client clock (`time.Now().UTC()` at `creator.go:171`); transitions use DB clock. If a remote client clock runs ahead across a second boundary, creation can sort after a transition. In `E43-F02`, because `creator.go` switches to writing `entity_history`, consider either binding `CURRENT_TIMESTAMP` / DB clock on creation or keeping `creator.go`'s `now` aligned with `EntityHistoryRepository` and documenting/fixing `readTaskHistoryCausalRanks` to rank a task's lowest-id `normFrom == ""` row first (deferring the `readTaskHistoryCausalRanks` tweak only if `E43-F02` leaves `history_reconcile_order.go` untouched — or bundle cleanly with `L4`!).

### 5. Multi-entity sprint analytics & mixed-timestamp hazard (verified — `X-16`)

Current `internal/repository/sprint/analytics.go`:
- `GetCompletionEvents` (`:281-306`) queries `task_history` filtered to `sa.entity_type = 'task'` and binds raw `startDate, endDate` (`time.Time`) directly into `th.timestamp >= ? AND th.timestamp <= ?` (`:296-301`).
- **Newly verified hazard:** `entity_history.changed_at` holds **mixed timestamp formats** (`dbconn.FormatTime` `"2006-01-02 15:04:05.999999999-07:00"` with trailing timezone and fractional seconds, `CURRENT_TIMESTAMP` `"YYYY-MM-DD HH:MM:SS"` backfilled verbatim from legacy `task_history`, and legacy `+0000 UTC` strings). Comparing raw Go `time.Time` bind values directly via SQLite text `>=`/`<=` against mixed formats can silently drop completion events or misorder timestamps (e.g., `"2026-05-01 00:00:00"` vs `"2026-05-01 00:00:00 +0000 UTC"` or `T` vs space separators). Normalize comparisons via UTC epoch/datetime (`unixepoch`/`julianday` or `datetime(...)`) and verify with `EXPLAIN QUERY PLAN` against `idx_entity_history_lookup` / `idx_entity_history_entity_time`.
- **Required multi-entity join semantics:**
  - `sa.entity_type IN ('task', 'bug', 'change_card', 'tech_debt')`
  - Join predicate translates `sprint_assignments.entity_type = 'change_card'` → `eh.entity_type = 'change'` via `CASE WHEN sa.entity_type = 'change_card' THEN 'change' ELSE sa.entity_type END`
  - `SELECT` emits `sa.entity_type` (preserving `'change_card'`, NOT `'change'`).
- `GetCycleTimeByPhase` (`:344-416`):
  - Must pair consecutive `entity_history` rows by `(eh.entity_type, eh.entity_id)` in **both** the self-join (`eh2.entity_type = eh1.entity_type AND eh2.entity_id = eh1.entity_id`) **and** the `MIN(eh3.changed_at)` subquery (`eh3.entity_type = eh1.entity_type AND eh3.entity_id = eh1.entity_id AND ...`). Failure to scope the `MIN` subquery by `entity_type` causes cross-entity pairing whenever two entity types share numeric ID `1`!
  - Uses `julianday(...)` (or `unixepoch(..., 'subsec') / 86400.0` for mixed `+0000 UTC` safety) for elapsed days.
  - Groups by `phase` only (`GROUP BY phase ORDER BY phase`), preserving `sprint.PhaseTimeRow{Phase, AverageDays}` (`internal/repository/sprint/analytics_types.go:47-50`), `services.AnalyticsPhaseTimeRow{Phase, AverageDays}` (`internal/services/sprint_analytics_dto.go:58-61`), and `services.PhaseTime{Phase, AverageDays}` (`:110-113`) — no `entity_type` field on phase rows.
  - Note: in `GetCycleTimeByPhase`, also guard `AND eh1.from_status IS NOT NULL` (consistent with legacy `th1.old_status IS NOT NULL`).
- **Shipped `E19-F04` caller chain & Case 3a/3b:**
  - `internal/cli/commands/sprint_reports.go:31-72` → `SprintAnalyticsService.GetBurndown` (`internal/services/sprint_analytics_service.go:131,181`) / `GetSummary(detailed=true)` (`:300,455`) → `internal/cli/service_accessors.go:185-214` (and `internal/viewer/server/wire.go:198-233`) → `SprintAnalyticsRepository`.
  - **Case 3a:** Paired `entity_history` transitions present + empty `work_sessions` → `GetCycleTimeByPhase` returns non-empty `[]PhaseTimeRow` → `SprintSummaryResult.CycleTimeByPhase` is non-nil and populated.
  - **Case 3b:** No paired `entity_history` transitions → `GetCycleTimeByPhase` returns `[]PhaseTimeRow{}` → `SprintSummaryResult.CycleTimeByPhase` stays `nil` (`"cycle_time_by_phase": null`, no `omitempty`, `sprint_analytics_dto.go:103`) → CLI prints exact text `No session data available (install E13 for cycle-time tracking)` (`internal/cli/commands/sprint_reports.go:193`).
- **`X-16` note on `E19-F04`:** `docs/plan/E19-sprint-management-planning-system/E19-F04-sprint-analytics-velocity-burndown-summary/test-plan.md:34` documents the prior task-only limitation (`AC-B-4`); `E43-F02` supersedes that limitation with all-four-type `entity_history` semantics while preserving DTO/ASCII/JSON shapes.

### 6. Cross-epic and intra-epic contract status (`I-01`, `I-04`, `X-15`, `X-16`)

- **`I-01` (consumed from `E43-F01`):** `E43-F01` UAT R11 is `APPROVED` (`bc4b1212`); `UnmatchedTaskHistoryQuery` and `BackfillTaskHistoryToEntityHistory` are live in `internal/db/`.
- **`I-04` (produced for `E43-F04`):** `templateenrich` keeps zero-valued struct return on `sql.ErrNoRows`; `entityhistory` keeps existing signatures.
- **`X-15` (staged `contract-only` → `E44`):** Live statuses verified via `shark get E44 --field status` and `shark list E44 --json`: `E44` is `draft`, `E44-F01..F03` are `draft` (and `E44-F04` is `draft`, no direct `X-15` consumption). Closure key: `X-15-E44-persistence-consumer-contract-coverage`. Review basis: producer artifacts (`E43` `epic.md`, `architecture.md`, `uat-plan.md` UAT-01–UAT-06) plus consumer declarations (`Consumes: X-15` in `E44-F01..F03` `feature.md`).
- **`X-16` (produced & validated against shipped `E19-F04`):** Real mixed-entity DB integration test through `sprint_reports.go` / `SprintAnalyticsService` / `service_accessors.go` / `viewer/server/wire.go` with overlapping `id = 1`, `change_card` preservation counterfactual, Case 3a/3b, and `EXPLAIN QUERY PLAN`.

## Decisions

1. **Complexity tier: `complex` (`rigor: complex`).**
   - **Deciding signal & source:** `E43-F02` alters existing persistence write/read paths across 8+ production files, requires preventing a verified dual-write hazard (`TaskService → EntityService → taskEntityRepoAdapter → insertStatusHistory` + `recordTransitionHistory`, `internal/services/task_service_entity_adapter.go:104-191`, `internal/services/entity_transition.go:336-372`), carries rollback/reconciliation invariants across both local SQLite and live `sqld 0.24.32` startup seams (`I-01`, `internal/dbinit/init.go:233-243`), must handle mixed-timestamp SQL comparisons in `SprintAnalyticsRepository` (`internal/repository/sprint/analytics.go:296-301`), and re-verifies a shipped cross-epic consumer contract (`X-16` / `E19-F04`). Both `cross_boundary_risks` and `alternatives` are essential.
2. **Dual-write prevention alternative — `SkipHistory bool` on `models.StatusUpdateParams` (chosen) vs. removing `EntityService.recordTransitionHistory` for tasks.**
   - Adding `SkipHistory bool` to `models.StatusUpdateParams` (`internal/models/status_update.go:85`) — set by `taskEntityRepoAdapter.statusParams` when `EntityService` handles history recording — preserves `EntityService`'s uniform transactional history contract (`recordTransitionHistory` + `mockEntityHistoryRecorder` tests in `task_service_test.go`), keeps direct `TaskRepository` callers writing 1 `entity_history` row, and avoids special-casing tasks inside `EntityService`. Audit `NewTaskRepositoryAdapter` callers and the `a.opts == nil` fallback paths in `task_service_entity_adapter.go:105-111,139-145` so no path silently writes 0 or 2 rows.
3. **`TaskHistoryRepository` cutover alternative — retarget SQL onto `entity_history` (chosen) vs. deleting `TaskHistoryRepository`.**
   - Retargeting the SQL in `internal/repository/task/history.go` onto `entity_history WHERE entity_type = 'task'` eliminates every active runtime `task_history` read/write immediately without rippling signature changes into `TaskHistoryService`, `StatusService`, `cli/services_global.go`, or `viewer/server/wire_helpers.go` (service decomposition belongs to `E44`).
4. **Mixed-timestamp handling in `sprint/analytics.go`:**
   - Bind normalized UTC timestamps / use SQLite `unixepoch`/`julianday` (or `datetime(...)` stripping `' +0000 UTC'` matching `epochSecondsExpr`/`epochMillisExpr`) in `GetCompletionEvents` and `GetCycleTimeByPhase` so `dbconn.FormatTime`, `CURRENT_TIMESTAMP`, and legacy `+0000 UTC` rows compare and subtract accurately; verify index usage (`idx_entity_history_lookup` / `idx_entity_history_entity_time`) with `EXPLAIN QUERY PLAN` (adding an `entity_type`/`entity_id` filter before timestamp functions so SQLite seeks the composite index).
5. **`TD-292` triage:**
   - **`L4` (in-scope decision):** Fix the creation-row anchor bug in `internal/db/history_reconcile_causal.go:147-155` so unpaired creation rows (`normFrom == ""`, lowest `id`) keep creation precedence (`isCreation = true`), and evaluate a status-chain tie-breaker within equal `sortMS` buckets during `E43-F02` design/implementation.
   - **`L3` (co-located opportunity):** Because `creator.go:324` switches to `entity_history` and `creator.go:171` uses client `time.Now().UTC()`, decide in `E43-F02` design whether to rank a task's lowest-id `normFrom == ""` row first in `readTaskHistoryCausalRanks` (preventing remote clock-skew inversion) and document the rule.
   - **`L2` (deferred):** Keep `migration_v37_claims.go` out of `E43-F02` (zero shipped writers emit `+0000 UTC m=+...` or `-0600 CST`); leave tracked under `TD-292` / `E43-F03`.

## Sources

- `docs/plan/E43-persistence-schema-v37-modernization/E43-F02-entity-history-consolidation-multi-entity-sprint-a/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/epic.md`
- `docs/plan/E43-persistence-schema-v37-modernization/research-report.md`
- `docs/plan/E43-persistence-schema-v37-modernization/architecture.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-interaction-map.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-cross-epic-map.md`
- `docs/plan/E43-persistence-schema-v37-modernization/uat-plan.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F03-unified-db-init-backend-registry-immediate-dsn-har/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F04-worksession-median-fix-co-located-tests-repoerr-st/feature.md`
- `docs/review/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/uat-20261222T220855Z-E43-F01.md`
- `docs/plan/E19-sprint-management-planning-system/E19-F04-sprint-analytics-velocity-burndown-summary/test-plan.md`
- `docs/brownfield-docs/migration/validation-criteria.md`
- `internal/repository/task/{repository_status.go,repository_status_raw.go,history.go,dependency_block.go,dependency_unblock.go}`
- `internal/repository/epic/repository_status.go`, `internal/repository/feature/repository_status.go`
- `internal/repository/templateenrich/repository.go`, `internal/repository/entityhistory/repository.go`
- `internal/repository/sprint/{analytics.go,analytics_types.go,analytics_test.go}`, `internal/repository/dbconn/db.go`
- `internal/taskcreation/creator.go`, `internal/init/database.go`, `internal/dbinit/init.go`
- `internal/db/{history_reconcile.go,history_reconcile_order.go,history_reconcile_causal.go,migration_v37_claims.go,baseline_tables.go,schema_repair.go,health.go}`
- `internal/models/{entity_note.go,status_update.go}`
- `internal/services/{task_service_transition.go,task_service_entity_adapter.go,entity_transition.go,task_repo_adapter.go,task_history_service.go,task_service.go,task_service_test.go,sprint_analytics_service.go,sprint_analytics_dto.go}`
- `internal/cli/{services_global.go,service_accessors.go,commands/sprint_reports.go,commands/migrate_statuses.go}`
- `internal/viewer/server/{wire.go,wire_helpers.go}`, `internal/status/status.go`
- `shark data get research/recipes.yaml` (universal research recipe v2)
- Live Shark queries: `shark get E44 --field status`, `shark list E44 --json`
