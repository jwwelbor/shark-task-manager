---
research_schema: 2
rigor: complex
categories:
  - backend
  - data
  - workflow_operations
  - documentation
related_work: true
feature_key: E43-F04
epic_key: E43
title: Worksession Median Fix, Co-Located Tests & repoerr Standardization — Research Report
last_updated: 2026-12-23
---

# E43-F04 Research Report

## Scope

Fix `internal/repository/worksession/repository.go` to compute true statistical median durations (and split analytics under `500` LOC), add co-located `*_test.go` unit test suites in `worksession`, `document`, `searchindex`, and `progress` against Schema v37 `InitImmediateDB`, and standardize error mapping onto `internal/repository/repoerr` across 6 target packages with documented exemptions for 8 packages.

Primary scope: [feature.md](feature.md). **Explicit non-goals:** zero schema/table/column/migration changes (`CurrentSchemaVersion` stays `37`), no changes to `worksession.GetActiveSessionByTaskID` strict `sql.ErrNoRows` return, no Turso-unsafe driver-type check in `repoerr.IsSQLiteUniqueViolation`, and no edits to untouched legacy `*_test.go` files.

## Research checklist

- [x] `scope_vocabulary` — Evidence: [feature.md](feature.md); [epic.md](../epic.md); [architecture.md](../architecture.md) §4.2; [uat-plan.md](../uat-plan.md) UAT-05, UAT-06
- [x] `affected_implementation_or_contract` — Evidence: `internal/repository/worksession/repository.go:243,361-615`; `internal/repository/document/repository.go`; `internal/repository/entityrel/repository.go`; `internal/repository/note/*.go`; `internal/repository/tag/*.go`; `internal/repository/entityhistory/repository.go`; `internal/repository/planhierarchy/repository.go`; `internal/searchindex/sql.go`; `internal/progress/calculator.go`
- [x] `related_work` — Evidence: [E43-interaction-map.md](../E43-interaction-map.md) `I-03`, `I-04`; [E43-cross-epic-map.md](../E43-cross-epic-map.md) `X-15`; `internal/repository/repoerr/errors.go`; `internal/repository/work_session_repository_test.go:359`
- [x] `pattern_contract` — Evidence: `internal/repository/sprint/analytics_multientity_test.go:19-25` (`db.InitImmediateDB` v37 pattern); `internal/repository/repoerr/errors.go:11-49`; `internal/runner/rework_candidate.go:194` (`slices.Sort`)
- [x] `dependency_impact` — Evidence: `internal/db/migrations_legacy_recent.go:9` imports `internal/searchindex` (requires `package searchindex_test`); `internal/services/tag_service.go:144-395` checks `errors.Is(err, tagrepo.ErrTagNotFound)`
- [x] `cross_boundary_risks` — Evidence: `internal/repository/worksession/repository.go:243` (strict `sql.ErrNoRows`); `internal/repository/entityhistory/repository.go:198-200` (`("", false, nil)`); `internal/repository/planhierarchy/repository.go:85-87` (`ParentFound: false`); `tag_repository.go:206` (`funlen 54, gocyclo 14`); `entity_tag_repository.go:189` (`funlen 65`); 27+ legacy test lint hotspots
- [x] `alternatives` — Evidence: `var ErrTagNotFound = fmt.Errorf("tag not found: %w", repoerr.ErrNotFound)` vs bare alias; new `repoerr_test.go` files vs editing legacy `*_test.go`; `package searchindex_test` vs moving SQL builders

## Capability map

| Capability | Decision | Evidence and relationship |
|---|---|---|
| `E43-F01` Schema v37 `InitImmediateDB` test DB baseline (`I-03`) | REUSE | Already delivered in `E43-F01` (`bc4b1212`); used by co-located `worksession`, `document`, and `searchindex` tests. |
| `E43-F02` final `entityhistory` and `templateenrich` signatures (`I-04`) | REUSE | Already delivered in `E43-F02` (`ce88275c`); `entityhistory.LatestStatusTx` wraps `ErrNotFound`, `GetLastNonTerminalStatus` and `templateenrich` keep no-row contracts. |
| `internal/repository/repoerr` error contract | REUSE | Already exists (49 LOC); keep `IsSQLiteUniqueViolation` string-based for Turso portability. |
| `internal/repository/worksession` median & analytics | MODIFY | Fix mean-as-median bugs and split into `analytics.go` (`<= 500` LOC, `funlen <= 50`, `gocyclo <= 10`). |
| Co-located test suites (`worksession`, `document`, `searchindex`, `progress`) | NEW | Close test blind spots with zero regression in parent `internal/repository/` suites. |

## Findings

### 1. Worksession Median Bug & `<= 500`-LOC Split (`internal/repository/worksession/`)
- `internal/repository/worksession/repository.go` is **615 LOC** (over the 500-LOC limit by 115 lines) with **0** co-located `*_test.go` files.
- **Method-name note:** The task-level stats method in code is **`GetSessionStatsByTaskID`** (`repository.go:361-400`), not `GetTaskSessionStats` (as informally named in `feature.md`).
- Median bugs (all three currently assign mean to median):
  - `GetSessionStatsByTaskID` (`repository.go:393-396`): `stats.MedianDuration = stats.AverageDuration`
  - `GetSessionAnalyticsByEpic` (`repository.go:500-503`): `analytics.MedianDuration = analytics.AverageDuration`
  - `GetSessionAnalyticsByFeature` (`repository.go:601-604`): `analytics.MedianDuration = analytics.AverageDuration`
- `GetSessionAnalyticsByEpic` (`:415-514`, `funlen` 96, `gocyclo` 17) and `GetSessionAnalyticsByFeature` (`:517-615`, `funlen` 95, `gocyclo` 17) duplicate the `agentType` filter, row-scan loop, and `SessionAnalytics` aggregation verbatim — differing only in the `FROM`/`JOIN`/`WHERE` clause.
- **Trap:** `GetActiveSessionByTaskID` (`:243-244`) returns raw `sql.ErrNoRows`, and both `internal/repository/work_session_repository_test.go:358-361` and `Create` (`:103`) check `err != sql.ErrNoRows` (strict equality). Leave `GetActiveSessionByTaskID` untouched (`worksession` is not in the `repoerr` target list).
- Existing parent test `internal/repository/work_session_repository_test.go` (877 LOC) does not assert `MedianDuration` or test `GetSessionAnalyticsByFeature` — keep it untouched.

### 2. Co-Located Tests (4 Target Packages)
| Package | Production File(s) & LOC | Co-located Tests Today | Import-Cycle / Test-DB Note |
|---|---|---|---|
| `internal/repository/worksession/` | `repository.go` (615) | None | No cycle; use `db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))` |
| `internal/repository/document/` | `repository.go` (145) | None | No cycle; use `db.InitImmediateDB(...)` (parent `document_repository_test.go` 198 LOC untouched) |
| `internal/searchindex/` | `sql.go` (205) | None | **Cycle risk:** `internal/db/migrations_legacy_recent.go:9` imports `internal/searchindex` → DB-backed test **MUST** use `package searchindex_test` |
| `internal/progress/` | `calculator.go` (101) | None | Pure package (`fmt`, `internal/config`); no DB needed |

### 3. `repoerr` Standardization & Exemptions
- `internal/repository/repoerr/errors.go` (49 LOC) exports:
  - `ErrNotFound`, `ErrDatabaseFailure`, `ErrConditionalWriteConflict`, `ErrAmbiguousKey`
  - `IsNotFound(err)` (matches `ErrNotFound` or `sql.ErrNoRows`)
  - `IsDatabaseFailure(err)`
  - `IsSQLiteUniqueViolation(err)` (**string-based** for Turso/libsql portability — keep string-based)
- Required target packages (6 total):
  1. `internal/repository/document/repository.go` (145 LOC): `UNIQUE(title, file_path)`; internal string check at `:30`; missing `ErrNotFound` at `:74,:100,:126`; raw DB errors at `:42,:47,:77,:103,:129,:141`.
  2. `internal/repository/entityrel/repository.go` (474 LOC): `UNIQUE` constraint; raw `strings.Contains(..., "UNIQUE constraint failed")` at `:54-58`; missing `ErrNotFound` at `:95,:122`; raw DB errors at `:60,:65,:88,:92,:115,:119,:145,:176,:207,:244,:288,:309,:314,:346,:353,:358,:401,:408,:413,:456,:463,:468`.
  3. `internal/repository/note/` (`repository.go` 134, `repository_rejection.go` 220, `repository_search.go` 108, `repository_tx.go` 160, `rework_resume.go` 47): missing `ErrNotFound` at `repository.go:77,:130`; raw DB errors across all 5 files.
  4. `internal/repository/tag/` (`tag_repository.go` 276, `entity_tag_repository.go` 339): `ErrTagNotFound` (`:33`) has **6 live `errors.Is` callers** in `internal/services/tag_service.go` (`:144,:215,:221,:271,:324,:395`) and 19 mock sites in `tag_service_test.go`. Local `isUniqueConstraintError` (`:269-276`) called at `:66,:191`. Keep `ErrTagInUse`, `ErrTagConflict`, `ErrEmptyTagIDs`. **Lint hotspot:** `(*TagRepository).Delete` (`funlen 54, gocyclo 14`) and `(*EntityTagRepository).FilterEntityIDs` (`funlen 65`) must be decomposed under `--whole-files`.
  5. `internal/repository/entityhistory/repository.go` (408 LOC): final `E43-F02` signatures. `GetLastNonTerminalStatus` (`:198-200`) **deliberately** returns `("", false, nil)` on `sql.ErrNoRows` (`cascade_reopen.go:450` consumes `found` bool). `LatestStatusTx` (`:210-213`) currently wraps raw `sql.ErrNoRows` — map it to `repoerr.ErrNotFound`, and wrap other DB errors with `repoerr.ErrDatabaseFailure`.
  6. `internal/repository/planhierarchy/repository.go` (323 LOC): `readLeafParent` (`:85-87`) **deliberately** returns `Snapshot{Children: []Child{}}, nil` (`ParentFound: false`) on `sql.ErrNoRows` (`plan_hierarchy_service.go:215`). Wrap only non-`ErrNoRows` DB errors with `repoerr.ErrDatabaseFailure`.
- All 8 exempt packages verified present: `templateenrich` (zero-struct `&config.TemplateEnrichmentData{}, nil` on `sql.ErrNoRows`, `I-04`), `entitydoc`, `portfolio`, `search`, `advanceguard`, `dbconn`, `repoerr`, `repoutil`.
- **Legacy `*_test.go` `--whole-files` trap:** Do NOT edit `entityhistory/repository_test.go`, `entityrel/repository_test.go`, `planhierarchy/repository_test.go`, `tag/tag_repository_test.go`, or `tag/entity_tag_repository_test.go` (27+ pre-existing `funlen`/`gocyclo` issues). Place new `repoerr` tests in new `repoerr_test.go` files.

## Decisions
1. **Keep `GetSessionStatsByTaskID` signature unchanged** (no rename/alias churn across `cli`, `viewer`, `services`); note in `spec.md` that it fulfills `feature.md`'s `GetTaskSessionStats` intent.
2. **Use `slices.Sort(durations)`** on a copy/local slice in `computeMedianDuration(durations []time.Duration) time.Duration` (empty `= 0`, odd `= d[n/2]`, even `= (d[n/2-1]+d[n/2])/2`, `O(n log n)`).
3. **Split `internal/repository/worksession/analytics.go`** (new) out of `repository.go` with shared `queryAndAggregateAnalytics` helper so both files stay well under `500` LOC, `funlen <= 50`, `gocyclo <= 10`.
4. **Wrap `tag.ErrTagNotFound = fmt.Errorf("tag not found: %w", repoerr.ErrNotFound)`** so both `errors.Is(err, tagrepo.ErrTagNotFound)` and `errors.Is(err, repoerr.ErrNotFound)` succeed while preserving the exact `"tag not found"` error prefix.
5. **External test package `package searchindex_test`** in `internal/searchindex/sql_test.go` to break the `internal/db -> internal/searchindex` import cycle cleanly.
6. **New `repoerr_test.go` files** in `entityrel`, `note`, `tag`, `entityhistory`, and `planhierarchy` (plus `document/repository_test.go` and `worksession/analytics_test.go`) to avoid dragging 27+ untouched legacy test-function lint violations into `--whole-files`.
7. **Document all 8 `repoerr` exemptions** in `internal/repository/repoerr/README.md` (new concise reference doc) so `E44` consumers have a single canonical contract table.

## Sources
- `docs/plan/E43-persistence-schema-v37-modernization/E43-F04-worksession-median-fix-co-located-tests-repoerr-st/feature.md`
- `docs/plan/E43-persistence-schema-v37-modernization/architecture.md` (§4.2)
- `docs/plan/E43-persistence-schema-v37-modernization/uat-plan.md` (UAT-05, UAT-06, I-03, I-04)
- `internal/repository/worksession/repository.go`, `internal/repository/repoerr/errors.go`, `internal/repository/document/repository.go`, `internal/repository/entityrel/repository.go`, `internal/repository/note/*.go`, `internal/repository/tag/*.go`, `internal/repository/entityhistory/repository.go`, `internal/repository/planhierarchy/repository.go`, `internal/repository/templateenrich/repository.go`
- `internal/searchindex/sql.go`, `internal/db/migrations_legacy_recent.go:9`, `internal/progress/calculator.go`
