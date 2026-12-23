---
research_schema: 2
rigor: complex
categories:
  - data
  - backend
  - workflow_operations
related_work: true
---

# E43-F01 Research Report: Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations

## Scope

Research bounded to feature `E43-F01` ("Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations"): decomposing `internal/db/` (`db.go`, `migrate.go`, `migrate_slug_backfill.go`) into a clean fresh-install Schema v37 baseline DDL plus ordered versioned migrations (`version > current`), adding missing polymorphic `AFTER DELETE` triggers across all 9 entity types, rebuilding `change_cards` foreign keys with `ON DELETE SET NULL`, fixing `viewer_task_relationships` for all 9 `models.ValidEntityTypes`, exporting the shared `WITH RECURSIVE` 1-to-1 `UnmatchedTaskHistoryQuery` CTE and `BackfillTaskHistoryToEntityHistory` helper wired into both `ApplySchemaIfNeeded` and `ApplySchemaAndMigrations`, extracting `configureConnectionPool`, bumping `CurrentSchemaVersion` to `37`, and provisioning live `sqld 0.24.32` verification in CI/Makefile alongside `modernc.org/sqlite`. Primary feature file: [feature.md](feature.md). Upstream context (cited, not copied): [../research-report.md](../research-report.md), [../epic.md](../epic.md), [../architecture.md](../architecture.md), [../uat-plan.md](../uat-plan.md), [../E43-interaction-map.md](../E43-interaction-map.md), and [../E43-cross-epic-map.md](../E43-cross-epic-map.md).

**Shared vocabulary:** **Schema v37** (`CurrentSchemaVersion = 37`), **baseline DDL** (fresh-install schema omitting obsolete `task_notes`, `task_notes_backup`, and `task_relationships` while retaining `task_history` and its 3 v36 indexes with `0` rows), **versioned migration** (ordered migration running only when `version > current` with an explicit tx/executor), **polymorphic table** (table referencing entities via `(entity_type, entity_id)` or `(entity_type, entity_key)` without SQL FKs), **canonical `entity_type`** (`models.ValidEntityTypes` in `internal/models/entity_note.go:12-39`, where change cards use `'change'`), **sprint `entity_type`** (`'change_card'`, used only inside `sprint_assignments`), **N-1 rollback** (retaining `task_history` table unmodified in v37), **warm fast path** (`ApplySchemaIfNeeded` executing `<= 2` schema/health queries when healthy at v37), and **dual-backend parity** (live verification on both `modernc.org/sqlite` and `sqld 0.24.32`).

**Out of scope for E43-F01 (owned by siblings):** active `task_history` reader/writer cutover and multi-entity sprint analytics (`E43-F02`), unified `.sharkconfig.json` loader / `"local"` registry / `embedded_replica` rejection / `TursoDriver` pool tuning / `db.InitDB` caller retirement / `TD-289` DSN follow-ups (`E43-F03`), and `worksession` median fix / co-located subpackage tests / `repoerr` uniformity (`E43-F04`).

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/feature.md; internal/models/entity_note.go
- [x] `affected_implementation_or_contract` — Evidence: internal/db/db.go; internal/db/migrate.go; internal/db/migrate_slug_backfill.go; internal/db/sqlite_driver.go; internal/db/sqlite_dsn_test.go; internal/db/db_test.go; internal/db/migration_polymorphic_test.go; internal/dbinit/init.go; internal/repository/task/repository_list.go; internal/services/viewer_service.go; .github/workflows/ci.yml; Makefile
- [x] `related_work` — Evidence: docs/plan/E43-persistence-schema-v37-modernization/research-report.md; docs/plan/E43-persistence-schema-v37-modernization/epic.md; docs/plan/E43-persistence-schema-v37-modernization/architecture.md; docs/plan/E43-persistence-schema-v37-modernization/E43-interaction-map.md; docs/plan/E43-persistence-schema-v37-modernization/E43-cross-epic-map.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F02-entity-history-consolidation-multi-entity-sprint-a/feature.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F03-unified-db-init-backend-registry-immediate-dsn-har/feature.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F04-worksession-median-fix-co-located-tests-repoerr-st/feature.md; docs/plan/E07-enhancements/E07-F39-remove-legacy-relationship-tables-and-dual-path-qu/spec.md; docs/plan/E07-enhancements/E07-F39-remove-legacy-relationship-tables-and-dual-path-qu/test-plan.md; docs/plan/E27-shark-status-viewer-local-web-dashboard/E27-F02-viewer-api-endpoints-read-only-dashboard-data-laye/spec.md
- [x] `pattern_contract` — Evidence: internal/db/db.go; internal/db/db_test.go; internal/db/migration_polymorphic_test.go; internal/repository/task/repository_status.go; docs/brownfield-docs/migration/validation-criteria.md
- [x] `dependency_impact` — Evidence: internal/db/db.go; internal/db/db_test.go; internal/db/sqlite_dsn_test.go; internal/db/sqlite_driver.go; internal/db/turso_driver.go; internal/dbinit/init.go; internal/repository/task/repository_list.go; internal/services/viewer_service.go; internal/services/viewer_service_test.go
- [x] `cross_boundary_risks` — Evidence: internal/db/db.go; internal/db/turso_driver.go; internal/dbinit/init.go; internal/repository/task/repository_status.go; internal/services/viewer_service_test.go; .github/workflows/ci.yml
- [x] `alternatives` — Evidence: internal/db/db.go; docs/plan/E43-persistence-schema-v37-modernization/architecture.md; docs/brownfield-docs/migration/validation-criteria.md

## Capability map

| Capability | Decision | Relationship to parent / sibling / related work |
|---|---|---|
| Clean Schema v37 baseline DDL & versioned migration runner (`internal/db/`) | EXTEND | Extends the existing `createSchema` / `ApplySchemaAndMigrations` / `ApplySchemaIfNeeded` pipeline (`internal/db/db.go:108-595`) per parent [../architecture.md §3.1](../architecture.md#31-baseline-ddl-and-versioned-migration-contract). Retires `runPreQuestionMigrations` (`db.go:735`), removes obsolete `task_notes`/`task_relationships` creation on fresh DBs, keeps `task_history` + all 3 v36 indexes, and produces `I-02`/`I-03` for `E43-F03`/`E43-F04`. |
| Polymorphic cascade-delete triggers & `change_cards` FK rebuild | EXTEND | Extends the `questions` 8-trigger template (`internal/db/db.go:1230-1280`) and existing partial `entity_notes`/`entity_tags`/`sprint_assignments` triggers (`db.go:1487-1536, 4414-4435, 5321-5366`) to all 9 entity types (8 non-sprint types for `sprint_assignments`), plus rebuilds `change_cards` FKs (`db.go:3149-3151`) with `ON DELETE SET NULL`. Extends existing capability; creates no new runtime concept. |
| `viewer_task_relationships` view (`X-17` for `E07-F39` / `E27-F02`) | CONTRADICTS | Existing view (`internal/db/db.go:1701-1740`) checks `'change_card'` instead of `'change'` and omits `tech_debt`, `question`, `idea`, and `sprint`, contradicting `models.EntityTypeChange = "change"` (`internal/models/entity_note.go:16`) and the existing `taskDisplayRelationshipEntities` pattern (`internal/db/db.go:2916-2927`). Repair restores full 9-type key resolution while preserving shipped `E07-F39` AC-5 / `E27-F02` contracts (`X-17`). |
| Shared `UnmatchedTaskHistoryQuery` CTE & `BackfillTaskHistoryToEntityHistory` (`I-01`) | NEW | Replaces the coarse `existingCount > 0` guard in `migrateHistoryDataToPolymorphic` (`internal/db/db.go:3733-3765`) with a new exported `WITH RECURSIVE` 1-to-1 causal pairing CTE and helper wired into both `ApplySchemaIfNeeded` (`schemaHealthQuery`) and `ApplySchemaAndMigrations` (post-migration hook even when `currentVersion >= 37`). Consumed by `E43-F02` (`I-01`); not released standalone ahead of `E43-F02`. |
| `configureConnectionPool` helper reuse | REUSE | Already exists unexported in `internal/db/db.go:71-76` and called by `SQLiteDriver.Connect` (`internal/db/sqlite_driver.go:33`) and `InitDB` (`db.go:26`). `E43-F01` extracts/places it cleanly during `db.go` decomposition so `E43-F03` (`I-02`) can reuse the pool-helper pattern on `TursoDriver.Connect` (`internal/db/turso_driver.go:23-36`). |
| `sqld 0.24.32` dual-backend CI test harness | NEW | `/home/jwwel/.turso/sqld` (`0.24.32`) exists locally, but zero `sqld`/`libsql`/`turso` references exist in `.github/workflows/ci.yml` or `Makefile`. Adding a CI harness target enables live dual-backend verification of DDL, triggers, FK rebuild, views, and CTE parity without `t.Skip`. |
| Sibling `E43-F02` / `E43-F03` / `E43-F04` boundaries | REUSE | Upstream parent report [../research-report.md](../research-report.md) and [../E43-interaction-map.md](../E43-interaction-map.md) cleanly isolate `E43-F01` as producer of `I-01`, `I-02`, `I-03`, and `X-15`, leaving runtime history cutover (`F02`), config/DSN/pool unification (`F03`), and worksession/co-located tests/`repoerr` (`F04`) outside F01 scope. |
| Downstream `E44` boundary (`X-15`) | REUSE | Per [../E43-cross-epic-map.md](../E43-cross-epic-map.md), `E43-F01` produces the decomposed `internal/db/` and Schema v37 integrity foundation consumed by `E44-F01..F03`. |

## Findings

### 1. Live `internal/db/` inventory & decomposition targets (verified)

Parent [../research-report.md](../research-report.md) documents the core file bloat; current exact line counts in `internal/db/` confirm the decomposition targets:
- Monolithic production files exceeding 500 LOC: `internal/db/db.go` (5,379 LOC), `internal/db/migrate.go` (1,493 LOC, starting with `MigrateAddExecutionOrder` / `MigrateRemoveAgentTypeConstraint`), `internal/db/migrate_slug_backfill.go` (628 LOC, `BackfillSlugsFromFilePaths`).
- Files already under 500 LOC (candidates to keep or reuse): `auth.go` (57), `database.go` (69), `config.go` (80), `registry.go` (114), `sqlite_dsn.go` (122), `turso_driver.go` (128), `sqlite_driver.go` (205).
- Oversized test files worth noting during decomposition: `db_test.go` (1,794), `sprint_tables_migration_test.go` (1,411), `migration_polymorphic_test.go` (727), `migrate_test.go` (530).
- **Direct test caller of `runPreQuestionMigrations` (new finding):** Grep across `internal/` shows `runPreQuestionMigrations` (`internal/db/db.go:735`) is called in only two places: `db.go:651` and **`internal/db/db_test.go:1351`** inside `initPreQuestionDatabase` (which builds a v28 fixture directly). Retiring `runPreQuestionMigrations` requires updating `initPreQuestionDatabase` to invoke the ordered versioned migrations through v28 instead.
- **`MaxOpenConns(0)` deadlock root cause:** `ApplySchemaAndMigrations` (`db.go:418-428`) temporarily uncaps `MaxOpenConns(0)` solely because `migrateDataToEntityRelationshipsWithCounts` (`db.go:4029-4166`) opens `tx, err := db.Begin()` and then calls `tableExistsInDB(db, ...)` (lines `4045, 4062, 4085, 4112, 4153, 4166`) against `*sql.DB`. Passing the active `*sql.Tx` (or query executor interface) eliminates this deadlock workaround.

### 2. Fresh v37 vs upgraded v36 `task_history` parity & 10-column `entity_history` constraint

- `createSchema` (`db.go:258-274`) creates `task_history` plus `idx_task_history_task_id` and `idx_task_history_timestamp`, while `idx_task_history_rejection_reason` (partial index `ON task_history(rejection_reason) WHERE rejection_reason IS NOT NULL`) is only added later in `migrateTaskHistoryRejectionReason` (`db.go:2346`). Fresh baseline v37 DDL must include all three indexes so `sqlite_master` matches upgraded v36 identically (and satisfies `db_test.go:203,251`).
- `migration_polymorphic_test.go:267` asserts `entity_history` has **exactly 10 columns** (`pragma_table_info('entity_history')`), confirming `architecture.md §3.3`'s no-new-columns decision (no correlation-ID column added in v37).
- `createSchema` still creates obsolete `task_notes` (`db.go:278`), `task_relationships` (`db.go:309`), and their 5 legacy indexes (`db.go:330-334`); omitting them from fresh v37 baseline DDL ensures neither fresh nor upgraded v37 retains them.
- `CurrentSchemaVersion = 36` (`db.go:492`); bumping to `37` requires updating the version assertion in `TestInitImmediateDB_SettingsAndSchemaVersion36` (`internal/db/sqlite_dsn_test.go:36-49`, which already asserts `assert.Equal(t, CurrentSchemaVersion, schemaVer)` — only the test function name references `36`; F03 handles DSN hardening and rename per `feature.md`).

### 3. Existing views, `change_cards` rebuild scope, and `viewer_task_relationships`

All `CREATE VIEW` definitions in `internal/db/db.go`:
- `viewer_task_relationships` (`db.go:1701-1740`) — references `change_cards` with the wrong `'change_card'` literal at lines `1721` and `1730` and omits `tech_debt`, `question`, `idea`, and `sprint`.
- `epic_display_data` (`db.go:2783`), `feature_display_data` (`db.go:2848`), `task_display_data` (`db.go:2980`).
- **Local pattern discovered (`db.go:2916-2927`):** `taskDisplayRelationshipEntities` (used by `task_display_data`) **already uses** `{"change", "change_cards"}`, `{"tech_debt", "tech_debts"}`, and `{"question", "questions"}` (missing only `idea` and `sprint`). Thus **`task_display_data` also references `change_cards`** and MUST be dropped and recreated inside the `change_cards` FK rebuild transaction alongside `viewer_task_relationships` (plus checking `sqlite_master` dynamically for any other view referencing `change_cards`, e.g., `epic_display_data` / `feature_display_data`).
- Polymorphic compat views (`db.go:3889, 3900`): `epic_documents`, `feature_documents`, `task_documents`, `bug_documents`, and `change_card_documents` project `entity_documents`, not `change_cards`.
- `change_cards` DDL (`db.go:3140-3185`) defines 5 indexes (`idx_change_cards_key`, `status`, `epic_id`, `feature_id`, `slug`), 1 `AFTER UPDATE` trigger (`change_cards_updated_at`), and bare FKs (`epic_id`, `feature_id`, `related_task_id` at lines `3149-3151`) missing `ON DELETE SET NULL`.

### 4. Shipped `X-17` consumer finding: `Hierarchy()` no longer calls `ListWithViewerRelationships` (CRITICAL)

Direct inspection of `internal/services/viewer_service.go` and `internal/services/viewer_service_test.go` uncovered a **spec-vs-code drift** in the `X-17` caller citation:
- `feature.md` and `E43-cross-epic-map.md` cite `viewer_service.go:1131,1170,2192,2291` for `Hierarchy()` and `FeatureTasks()`.
- **Actual live code:**
  - `parseViewerRelationships` is at `internal/services/viewer_service.go:1133` (decodes JSON into `[]ViewerRelatedEntity` returning non-nil `[]ViewerRelatedEntity{}` on empty/`"[]"`).
  - `ViewerService.Hierarchy()` (`viewer_service.go:1170`) **explicitly does NOT call `ListWithViewerRelationships`** due to the **B017 lazy-load contract**! `internal/services/viewer_service_test.go:3259` enforces this with:
    `t.Errorf("Hierarchy must not call ListWithViewerRelationships (B017 lazy-load contract)")`.
  - `ViewerService.FeatureTasks()` (`viewer_service.go:2192`, calling `s.taskRepo.ListByFeatureWithViewerRelationships(ctx, f.ID)` at line `2207` and `parseViewerRelationships` at line `2295`) **is** the active `ViewerService` caller of `viewer_task_relationships`.
  - `TaskRepository.ListWithViewerRelationships` (`internal/repository/task/repository_list.go:270`) and `ListByFeatureWithViewerRelationships` (`repository_list.go:322`) both `LEFT JOIN viewer_task_relationships` (`repository_list.go:280, 332`).
- **Implication for E43-F01 spec/tests:** Regression tests for `X-17` must exercise `TaskRepository.ListWithViewerRelationships` directly AND `ViewerService.FeatureTasks()` end-to-end (plus verify `parseViewerRelationships` JSON shape and `"relationships": []` per `E07-F39` AC-5 `TC-5.5`), without re-introducing a bulk `ListWithViewerRelationships` call into `Hierarchy()`. Also note `E07-F39` spec (`spec.md:48,70`) and test plan (`test-plan.md:77-92`) predate the SQL view optimization (`TC-5.1..5.4` originally mocked `entityRelSvc.GetRelationships`), so live DB tests against the SQL view + `repository_list.go` + `FeatureTasks()` are the true current contract.

### 5. Polymorphic trigger coverage & `entity_type` conventions

Confirmed exact existing trigger names and gaps in `internal/db/db.go` (complementing parent [../research-report.md](../research-report.md) Finding 1):
- Complete 8-trigger template on `questions` (`db.go:1230-1280`): `entity_notes`, `entity_history`, `entity_documents`, `entity_relationships`, `entity_tags`, `entity_claims` (`entity_key`), `work_sessions` (`entity_key`), `advance_guard_consumptions`.
- `entity_notes_cascade_delete_*` (`db.go:1231, 1500-1536, 5081-5117, 5206-5246`): covers 8 types (missing `sprint`).
- `entity_tags_cascade_delete_*` (`db.go:1257, 5335-5366`): covers 8 types (missing `sprint`).
- `sprint_assignments_cascade_delete_*` (`db.go:4414-4435`): covers 4 types (`task`, `bug`, `change_card`, `tech_debt`), missing `epic`, `feature`, `idea`, `question` (`sprints` cascades via SQL FK).
- `entity_documents`, `entity_history`, `entity_relationships`, `entity_claims`, `work_sessions`, `advance_guard_consumptions`: only `question` exists today; all other 8 entity types are missing.
- **`entity_type` naming invariant:** `'change_card'` is used exclusively in `sprint_assignments`; `'change'` (`models.EntityTypeChange`) is used in every other polymorphic table and view.

### 6. Dual-write metadata asymmetry & `ApplySchemaIfNeeded` / `ApplySchemaAndMigrations` seams

- `TaskRepository.UpdateStatusIfCurrentTx` (`internal/repository/task/repository_status.go:79-89`) calls `StatusUpdateRawWithTx` without populating `agent`, `notes`, `rejection_reason`, or `forced`, while `EntityService` populates them on `entity_history`. This directly verifies why `architecture.md §3.3`'s `UnmatchedTaskHistoryQuery` CTE must omit metadata columns from the causal pairing key.
- `ApplySchemaIfNeeded` (`db.go:498-524`) runs `getSchemaVersion` + `schemaHealthQuery` (`db.go:540-553`). Adding the single `unmigrated_task_history` CTE arm keeps healthy warm opens at exactly 2 queries. Note that `needsSchemaRepair` (`db.go:558-602`) returns errors as-is rather than treating them as drift, so SQLite/libSQL `"no such table: task_history|entity_history|tasks"` handling (per `architecture.md §3.3`) must distinguish missing tables on partial fixtures from transient/network failures.
- `ApplySchemaAndMigrations` (`db.go:414-449`) is called directly by `applyTursoSchema` (`internal/dbinit/init.go:233-243`) when `skip_migrations` is `false` (default). Wiring the post-versioned-migrations `BackfillTaskHistoryToEntityHistory` hook unconditionally even when `currentVersion >= 37` closes the default Turso startup reconciliation gap.

### 7. Local `sqld 0.24.32` vs CI/Makefile gap

- Verified locally: `/home/jwwel/.turso/sqld --version` outputs `sqld sqld 0.24.32 (40c272de 2025-02-14)`.
- Verified repo gap: `grep -n -i "sqld\|libsql\|turso" .github/workflows/ci.yml Makefile` returns **zero matches**. `E43-F01` must add CI/Makefile provisioning for `sqld 0.24.32` so dual-backend tests execute live without `t.Skip`.

## Decisions

1. **Follow `architecture.md §3.1–§3.3` baseline DDL + ordered versioned migrations (reject in-place refactor of `runPreQuestionMigrations`):** Refactoring `runPreQuestionMigrations` in place would retain 36 dead migrations and fail the clean fresh-install v37 baseline and `<= 500` LOC / `C <= 10` requirements. Update `internal/db/db_test.go:1351` (`initPreQuestionDatabase`) to build its v28 fixture via the new ordered migration runner.
2. **Keep `task_history` + all 3 v36 indexes and 10-column `entity_history` in v37 (reject dropping `task_history` or adding a correlation-ID column):** Preserves exact fresh-vs-upgraded `sqlite_master` parity, N-1 rollback safety (`docs/brownfield-docs/migration/validation-criteria.md` §5), and `migration_polymorphic_test.go:267`.
3. **Preserve both `entity_type` conventions (`'change_card'` in `sprint_assignments`, `'change'` elsewhere):** Matches parent [../architecture.md ADR-002](../architecture.md#2-key-technical-decisions-adrs) and the existing `taskDisplayRelationshipEntities` pattern (`internal/db/db.go:2924`).
4. **Drop and recreate `task_display_data` and `viewer_task_relationships` (plus verify `sqlite_master` dynamically) during `change_cards` rebuild:** Because `task_display_data` references `change_cards` via `taskDisplayRelationshipEntities` (`db.go:2924`), omitting it would fail SQLite `ALTER TABLE RENAME` view revalidation. Also consider reusing `taskDisplayRelationshipEntities` extended with `idea` and `sprint` (or keeping `viewerTaskRelationshipsViewSQL` synchronized with a single canonical entity-table map) so the two views cannot drift again.
5. **Scope `X-17` regression verification to `TaskRepository.ListWithViewerRelationships` + `ViewerService.FeatureTasks()` (do NOT re-add bulk loading to `Hierarchy()`):** Respects the shipped B017 lazy-load contract enforced by `internal/services/viewer_service_test.go:3259`. Flag the stale `viewer_service.go:1170` citation in `E43-F01` specification/test planning.
6. **Provision `sqld 0.24.32` explicitly in `.github/workflows/ci.yml` and `Makefile`:** Reject `t.Skip`-guarded libSQL tests as an alternative, because silent skips mask SQLite-vs-libSQL DDL/CTE/trigger divergences (e.g., `WITH RECURSIVE`, `LAST_VALUE` frame, `"no such table: "` error substring, and individual-statement trigger execution).
7. **Alternative rejected — `existingCount > 0` or metadata-equality backfill guard:** `migrateHistoryDataToPolymorphic` (`db.go:3744-3750`) loses rows on partially dual-written v36 DBs, and adding metadata columns to the pairing key double-inserts blank-metadata dual writes from `UpdateStatusIfCurrentTx` (`repository_status.go:79-89`). Use the single shared `WITH RECURSIVE` 1-to-1 `UnmatchedTaskHistoryQuery` CTE specified in `architecture.md §3.3`.
8. **Hand off `E43-F01` with complexity `COMPLEX` (`RECOMMENDED OUTCOME: pass`):** Note that `E43-F01` must ship together with `E43-F02` (not standalone).

## Sources

- `docs/plan/E43-persistence-schema-v37-modernization/E43-F01-schema-v37-baseline-polymorphic-triggers-versioned/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/research-report.md`
- `docs/plan/E43-persistence-schema-v37-modernization/epic.md`
- `docs/plan/E43-persistence-schema-v37-modernization/architecture.md`
- `docs/plan/E43-persistence-schema-v37-modernization/uat-plan.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-interaction-map.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-cross-epic-map.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F02-entity-history-consolidation-multi-entity-sprint-a/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F03-unified-db-init-backend-registry-immediate-dsn-har/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F04-worksession-median-fix-co-located-tests-repoerr-st/feature.md`
- `docs/plan/E07-enhancements/E07-F39-remove-legacy-relationship-tables-and-dual-path-qu/spec.md`
- `docs/plan/E07-enhancements/E07-F39-remove-legacy-relationship-tables-and-dual-path-qu/test-plan.md`
- `docs/plan/E27-shark-status-viewer-local-web-dashboard/E27-F02-viewer-api-endpoints-read-only-dashboard-data-laye/spec.md`
- `docs/brownfield-docs/migration/validation-criteria.md`
- `internal/models/entity_note.go`
- `internal/db/db.go`, `internal/db/migrate.go`, `internal/db/migrate_slug_backfill.go`, `internal/db/sqlite_driver.go`, `internal/db/turso_driver.go`, `internal/db/sqlite_dsn_test.go`, `internal/db/db_test.go`, `internal/db/migration_polymorphic_test.go`
- `internal/dbinit/init.go`
- `internal/repository/task/repository_list.go`, `internal/repository/task/repository_status.go`
- `internal/services/viewer_service.go`, `internal/services/viewer_service_test.go`
- `.github/workflows/ci.yml`, `Makefile`
- Local binary: `/home/jwwel/.turso/sqld --version` (`sqld 0.24.32 (40c272de 2025-02-14)`)
- `shark data get research/recipes.yaml` (universal research recipe v2)
