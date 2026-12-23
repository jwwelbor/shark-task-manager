---
feature_key: E43-F04
epic_key: E43
title: Worksession Median Fix, Co-Located Tests & repoerr Standardization — Specification
status: proposed
last_updated: 2026-12-23
---

# E43-F04 Specification: Worksession Median Fix, Co-Located Tests & `repoerr` Standardization

## Upstream Context & Critical-Path Guard

- **Business context & epic goals:** See [epic.md](../epic.md) §1–§2 (#5, #6) and §6 (#5, #6).
- **System architecture & ADRs:** See [architecture.md](../architecture.md) §4.2.
- **Research report & verified facts:** See [research-report.md](research-report.md) (Schema v2, `rigor: complex`).
- **Schema boundary:** **Zero new database tables, zero new columns, and zero new migrations.** `CurrentSchemaVersion` stays `37`.
- **Product critical-path guard (advisory — missing files do not block):**
  - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
  - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
  - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
  - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Requirements

Incremental over [epic.md](../epic.md) §2 #5–#6 and [uat-plan.md](../uat-plan.md) UAT-05.

### Functional Requirements

- **REQ-F-001 (True statistical median in `worksession` & `<= 500`-LOC split):**
  - Add `computeMedianDuration(durations []time.Duration) time.Duration` in `internal/repository/worksession/analytics.go` using `slices.Sort`: empty slice returns `0`, odd length returns middle element `d[n/2]`, even length returns `(d[n/2-1] + d[n/2]) / 2` (avoiding mutation surprises on caller slices).
  - Replace the mean-as-median bugs in `GetSessionStatsByTaskID` (`repository.go:393-396`; fulfills `feature.md`'s `GetTaskSessionStats` reference without breaking existing callers), `GetSessionAnalyticsByEpic`, and `GetSessionAnalyticsByFeature`.
  - Extract duplicated epic/feature scan-and-aggregation logic into `queryAndAggregateAnalytics` inside `internal/repository/worksession/analytics.go`, keeping both `repository.go` and `analytics.go` well under `500` LOC with `funlen <= 50` and `gocyclo <= 10`.
  - Preserve `GetActiveSessionByTaskID` returning raw `sql.ErrNoRows` (strict `err != sql.ErrNoRows` callers at `work_session_repository_test.go:359` and `Create:103`).

- **REQ-F-002 (Co-located unit test suites in 4 packages):**
  - Add co-located `*_test.go` suites passing directly via package targets against F01's clean Schema v37 `db.InitImmediateDB` baseline (where DB-backed) with zero regressions in existing parent `internal/repository/*_test.go` suites:
    1. `internal/repository/worksession/analytics_test.go`: skewed datasets `[10s, 20s, 300s]` → `20s`, `[10s, 20s, 30s, 300s]` → `25s`, `[45s]` → `45s`, `[]` → `0s` across all 3 methods, plus `I-03` cascade delete removing `work_sessions` rows when a parent task is deleted.
    2. `internal/repository/document/repository_test.go`: CRUD, `CreateOrGet`, `GetByID`, `GetByTitle`, `Delete`, `repoerr.ErrNotFound`, `repoerr.ErrDatabaseFailure`, and `I-03` cascade delete removing `entity_documents` rows when a parent entity is deleted.
    3. `internal/searchindex/sql_test.go` (**`package searchindex_test`** — breaks `internal/db/migrations_legacy_recent.go:9` import cycle): tests every exported symbol in `internal/searchindex/sql.go` (`Columns`, `CreateTableSQL`, `RebuildSQL`, `InsertSQL`, `SupportsEntity`) and executes `RebuildSQL`/`InsertSQL` plus the test's own `DELETE FROM entity_search_fts` query (delete builders live in `internal/repository/search/repository.go`) against a real v37 `InitImmediateDB` to assert FTS5 search hits, updates, and deletions.
    4. `internal/progress/calculator_test.go`: pure-package tests covering weighted/unweighted progress calculation, edge cases (empty tasks, zero weights, completed/blocked/draft statuses, rounding).

- **REQ-F-003 (`repoerr` standardization across 6 target packages):**
  - Keep `repoerr.IsSQLiteUniqueViolation` string-based for Turso/libsql portability (`internal/repository/repoerr/errors.go`).
  - Wrap missing-row errors with `fmt.Errorf("...: %w", repoerr.ErrNotFound)`, unique-violation checks via `repoerr.IsSQLiteUniqueViolation(err)`, and non-`ErrNoRows` SQL/scan/rows errors with dual wrapping **`fmt.Errorf("...: %w: %w", repoerr.ErrDatabaseFailure, err)`** (preserving `%w` cause chains per `architecture.md` §4.2, matching `techdebt/repository.go:157` and `changecard/repository.go:148`) across:
    1. `internal/repository/document/repository.go`: replace `CreateOrGet`'s string check with `!errors.Is(err, repoerr.ErrNotFound)`; when `INSERT` fails with `repoerr.IsSQLiteUniqueViolation(err)` (concurrent race on `UNIQUE(title, file_path)`), re-query `r.getByTitleAndPath(ctx, title, filePath)` and return the existing `*models.Document, nil`; map `sql.ErrNoRows` in `GetByID`, `getByTitleAndPath`, and `GetByTitle` to `repoerr.ErrNotFound`; wrap all raw DB errors with `%w: %w` (`repoerr.ErrDatabaseFailure, err`).
    2. `internal/repository/entityrel/repository.go`: in `createRelationship`, replace `strings.Contains` with `repoerr.IsSQLiteUniqueViolation(err)` and return `fmt.Errorf("relationship already exists: %s(%d) -[%s]-> %s(%d): %w", ..., err)` (preserving both `"already exists"` callers at `task_link.go:122` / `entityrel/repository_test.go:92` AND `repoerr.IsSQLiteUniqueViolation` on the returned error); map missing-row errors in `Delete` and `DeleteByEntitiesAndType` to `repoerr.ErrNotFound`; wrap all raw SQL/scan/`rows.Err` errors with `%w: %w` (`repoerr.ErrDatabaseFailure, err`).
    3. `internal/repository/note/` (`repository.go`, `repository_rejection.go`, `repository_search.go`, `repository_tx.go`, `rework_resume.go`): map missing-row errors in `GetByID` and `Delete` to `repoerr.ErrNotFound`; wrap all remaining raw SQL/scan/`rows.Err` errors with `%w: %w` (`repoerr.ErrDatabaseFailure, err`).
    4. `internal/repository/tag/` (`tag_repository.go`, `entity_tag_repository.go`): define `var ErrTagNotFound = fmt.Errorf("tag not found: %w", repoerr.ErrNotFound)` so **both** `errors.Is(err, tagrepo.ErrTagNotFound)` and `errors.Is(err, repoerr.ErrNotFound)` return `true`; replace `isUniqueConstraintError` with `repoerr.IsSQLiteUniqueViolation(err)`; preserve `ErrTagInUse`, `ErrTagConflict`, `ErrEmptyTagIDs`; wrap all raw SQL/scan/`rows.Err` errors with `%w: %w` (`repoerr.ErrDatabaseFailure, err`); decompose `(*TagRepository).Delete` (`funlen 54, gocyclo 14`) and `(*EntityTagRepository).FilterEntityIDs` (`funlen 65`) cleanly for `--whole-files`.
    5. `internal/repository/entityhistory/repository.go`: map `LatestStatusTx` `sql.ErrNoRows` to `repoerr.ErrNotFound`; **preserve** `GetLastNonTerminalStatus` returning `("", false, nil)` (`cascade_reopen.go:450` contract); wrap all non-`ErrNoRows` SQL/scan/`rows.Err` errors with `%w: %w` (`repoerr.ErrDatabaseFailure, err`).
    6. `internal/repository/planhierarchy/repository.go`: **preserve** `readLeafParent` returning `Snapshot{Children: []Child{}}, nil` (`ParentFound: false`, `plan_hierarchy_service.go:215` contract); explicitly **exclude** the `json.Unmarshal` dependency-decode error in `scanFeatureTasks` from `repoerr.ErrDatabaseFailure`; wrap all non-`ErrNoRows` SQL/scan/`rows.Err` errors with `%w: %w` (`repoerr.ErrDatabaseFailure, err`).

- **REQ-F-004 (Documented `repoerr` exemptions):**
  - Create `internal/repository/repoerr/README.md` documenting the canonical `repoerr` contract, the 6 standardized packages, and factual 1-line exemptions for all 8 exempt packages: `templateenrich` (returns zero-struct `&config.TemplateEnrichmentData{}, nil` on `sql.ErrNoRows`, `I-04`), `entitydoc`, `portfolio`, `search`, `advanceguard`, `dbconn`, `repoerr`, and `repoutil`.

### Non-Functional Requirements

- **NFR-001 (Code quality & size caps):** Zero new `//nolint`; every changed/new production and test `.go` file `<= 500` LOC (`make check-file-length BASELINE=e3337845a17942db4212cbcb17e2ef9f86061f71`); `funlen <= 50`; `gocyclo <= 10`; nesting `<= 4`. Do **not** edit legacy `entityhistory/repository_test.go`, `entityrel/repository_test.go`, `planhierarchy/repository_test.go`, `tag/tag_repository_test.go`, `tag/entity_tag_repository_test.go`, or parent `work_session_repository_test.go` / `document_repository_test.go`.
- **NFR-002 (Backward compatibility):** Zero broken `errors.Is(err, tagrepo.ErrTagNotFound)` callers; underlying error causes survive `%w: %w` wrapping (`errors.Is`/`errors.As`); `worksession.GetActiveSessionByTaskID` keeps returning `sql.ErrNoRows`; `entityhistory.GetLastNonTerminalStatus`, `planhierarchy.readLeafParent`, and `templateenrich` preserve their intentional no-row semantics. CLI exit code `2` (`cmd/shark/main.go:36` on `repoerr.ErrDatabaseFailure`) for database errors is intentional and matches documented CLI exit codes.
- **NFR-003 (Test isolation):** All DB tests use `db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))` with all 10 DB env vars unset and `SHELL=/bin/bash TMPDIR=/var/tmp`.
- **NFR-004 (Turso portability):** `repoerr.IsSQLiteUniqueViolation` remains string-based (never switched to SQLite-only `*sqlite.Error` type assertion).

### Acceptance Criteria

- **AC-01 (`worksession` median & split — `REQ-F-001`):** `GetSessionStatsByTaskID`, `GetSessionAnalyticsByEpic`, and `GetSessionAnalyticsByFeature` return `20s` for `[10s, 20s, 300s]`, `25s` for `[10s, 20s, 30s, 300s]`, `45s` for `[45s]`, and `0s` for `[]`; `internal/repository/worksession/repository.go` and `analytics.go` are each `<= 500` LOC with zero duplicated epic/feature scan/aggregation loops; `GetActiveSessionByTaskID` still returns raw `sql.ErrNoRows`.
- **AC-02 (Co-located tests — `REQ-F-002`, `I-03`):** `go test -count=1 ./internal/repository/worksession ./internal/repository/document ./internal/searchindex ./internal/progress` all pass with real co-located tests (`package searchindex_test` breaking the `internal/db` import cycle), cascade delete removes `work_sessions` and `entity_documents` rows, and existing parent `internal/repository/` tests pass with zero regressions.
- **AC-03 (`repoerr` standardization — `REQ-F-003`, `NFR-002`, `NFR-004`):** `document`, `entityrel`, `note`, `tag`, `entityhistory`, and `planhierarchy` consistently map missing-row (`repoerr.ErrNotFound`), unique-violation (`repoerr.IsSQLiteUniqueViolation`, string-based), and DB failure (`fmt.Errorf("...: %w: %w", repoerr.ErrDatabaseFailure, err)`, preserving underlying cause) errors; `document.CreateOrGet` re-queries and returns the existing row on unique-violation race; `entityrel.createRelationship` preserves `"already exists"` and wraps the unique-violation error; `errors.Is(err, tagrepo.ErrTagNotFound)` AND `errors.Is(err, repoerr.ErrNotFound)` both hold for missing tags; `entityhistory.LatestStatusTx` maps `sql.ErrNoRows` to `repoerr.ErrNotFound` while `GetLastNonTerminalStatus` returns `("", false, nil)`; `planhierarchy.readLeafParent` preserves `ParentFound: false, err: nil` and excludes `json.Unmarshal` dependency decoding from `ErrDatabaseFailure`.
- **AC-04 (Exemptions & quality gates — `REQ-F-004`, `NFR-001`, `I-04`):** `internal/repository/repoerr/README.md` documents all 8 exempt packages (incl. `templateenrich` returning zero-struct on `sql.ErrNoRows`); `make fmt && go vet ./... && make lint && make lint-sqld && make check-file-length BASELINE=e3337845a17942db4212cbcb17e2ef9f86061f71 && go test -count=1 ./... && make test-sqld && make test-bench` pass with `0` new `//nolint`.

## Cross-feature interactions

- **Consumes**: `I-03` — Clean Schema v37 Test Database Baseline (`InitImmediateDB` + polymorphic cascade triggers + `entity_history`); producer feature: `E43-F01` — Schema v37 Baseline, Polymorphic Triggers & Versioned Migrations; gate mode: `live` (`E43-F01` `completed` at `bc4b1212`).
  - **Shape source**: [architecture.md#42-repository-error-contract-and-co-located-test-layout](../architecture.md#42-repository-error-contract-and-co-located-test-layout).
  - **Producer contract test**: `tests/contracts/e43_interactions_test.go#TestTC003_I03CleanV37BaselineForSubpackages`.
  - **Consumer contract tests**: `internal/repository/worksession/analytics_test.go#TestWorkSession_CascadeDeleteOnTaskRemoval`, `internal/repository/document/repository_test.go#TestDocument_CascadeDeleteOnEntityRemoval`, `internal/searchindex/sql_test.go#TestSearchIndex_RebuildAndInsertOnV37DB`, `internal/repository/tag/repoerr_test.go#TestTag_RepoErrContract`, `internal/repository/entityhistory/repoerr_test.go#TestEntityHistory_I04_ErrorAndNoRowContracts`, and `internal/repository/planhierarchy/repoerr_test.go#TestPlanHierarchy_RepoErrContract`.
- **Consumes**: `I-04` — Final `entityhistory` and `templateenrich` Repository Query Signatures over `entity_history`; producer feature: `E43-F02` — `entity_history` Consolidation & Multi-Entity Sprint Analytics; gate mode: `live` (`E43-F02` `completed` at `ce88275c`).
  - **Shape source**: [architecture.md#42-repository-error-contract-and-co-located-test-layout](../architecture.md#42-repository-error-contract-and-co-located-test-layout).
  - **Producer contract test**: `tests/contracts/e43_f02_reconcile_test.go#TestTC004_I04EntityHistoryAndTemplateEnrichContract`.
  - **Consumer contract tests**: `internal/repository/entityhistory/repoerr_test.go#TestEntityHistory_I04_ErrorAndNoRowContracts` (and `templateenrich` exemption verified against existing `internal/repository/templateenrich/repository_test.go`).

## Cross-epic integrations

- **Produces**: `X-15` — Supply the decomposed `internal/db/` + `internal/dbinit/` persistence layer, Schema v37 polymorphic integrity, `entity_history` consolidation, unified backend/config loader, bounded `TursoDriver` pooling, and `repoerr`-standardized repositories required before `E44` decomposes `SprintService`/`ViewerService`, removes raw SQL from `taskcreation/creator.go`, and cleans up CLI/runner paths.
  - **Consumer epic(s)/feature(s)**: `E44` — Core Service, CLI & Runner Decomposition; activation owners: `E44-F01`, `E44-F02`, `E44-F03` (`E44` `draft`, `E44-F01..F03` `draft`, confirmed live in Shark).
  - **Contract / shape source**: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`.
  - **UX / CX handoff notes**: CX handoff is not applicable (internal persistence/repository refactor with equivalent external CLI/JSON/HTTP contracts).
  - **Staged-readiness (`contract-only`)**:
    - Gate mode: `contract-only` (cross-epic staged handoff; `E43` merges independently before `E44` executes).
    - Closure key: `X-15-E44-persistence-consumer-contract-coverage` (logged in `docs/product/progress.md`).
    - Review basis: `E43` `epic.md`, `architecture.md`, `uat-plan.md` UAT-01–UAT-06 + `E44-F01..F03` `feature.md` declarations.
  - **Test coverage**: Producer: [uat-plan.md](../uat-plan.md) UAT-05 (and epic UAT-01–UAT-06); consumer: deferred to `E44-F01..F03` test planning (`X-15-E44-persistence-consumer-contract-coverage`).

### Out of Scope
- Schema/table/column/migration changes (`CurrentSchemaVersion` stays `37`).
- Modifying `worksession.GetActiveSessionByTaskID` to wrap `repoerr.ErrNotFound`.
- Converting `repoerr.IsSQLiteUniqueViolation` to a SQLite-only typed error.
- Refactoring untouched legacy `*_test.go` files in `entityhistory`, `entityrel`, `planhierarchy`, `tag`, or parent `internal/repository/`.
