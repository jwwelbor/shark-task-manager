---
feature_key: E43-F04
epic_key: E43
title: Worksession Median Fix, Co-Located Tests & repoerr Standardization — Test Plan
status: proposed
last_updated: 2026-12-23
---

# Test Plan: E43-F04 — Worksession Median Fix, Co-Located Tests & `repoerr` Standardization

**Feature Spec:** [spec.md](spec.md)
**Research Report:** [research-report.md](research-report.md)
**Epic UAT Plan:** [uat-plan.md](../uat-plan.md) (UAT-05, UAT-06)

> **Product critical-path guard (advisory):**
> - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
> - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
> - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
> - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Traceability Matrix

| Requirement / NFR / AC | Test Case(s) | Owner Task | Notes |
|---|---|---|---|
| `REQ-F-001` / `AC-01` (median + `<= 500` LOC split) | `TC-F04-001`, `TC-F04-002`, `TC-F04-003` | `T-E43-F04-001` | Skewed odd `[10s,20s,300s]=20s`, even `[10s,20s,30s,300s]=25s`, single `[45s]=45s`, empty `[]=0s` across all 3 methods; `GetActiveSessionByTaskID` keeps raw `sql.ErrNoRows` |
| `REQ-F-002` / `AC-02` (`I-03` co-located tests) | `TC-F04-004`, `TC-F04-005`, `TC-F04-006`, `TC-F04-007` | `T-E43-F04-001` (`004`), `T-E43-F04-003` (`005`), `T-E43-F04-002` (`006`,`007`) | Real v37 `InitImmediateDB` baseline; `package searchindex_test` avoids cycle; cascade deletes verified for `work_sessions` & `entity_documents` |
| `REQ-F-003` / `AC-03` (`document`, `entityrel`, `note` `repoerr`) | `TC-F04-008`, `TC-F04-009`, `TC-F04-010` | `T-E43-F04-003` | `ErrNotFound`, `IsSQLiteUniqueViolation`, `ErrDatabaseFailure`; new `repoerr_test.go` in `entityrel` & `note` |
| `REQ-F-003` / `AC-03` (`tag`, `entityhistory`, `planhierarchy` `repoerr` + `I-04`) | `TC-F04-011`, `TC-F04-012`, `TC-F04-013` | `T-E43-F04-004` | `ErrTagNotFound` wraps `repoerr.ErrNotFound`; `LatestStatusTx` vs `GetLastNonTerminalStatus`; `readLeafParent` `ParentFound: false`; new `repoerr_test.go` in all 3 |
| `REQ-F-004` / `AC-04` (8 exemptions doc) | Static audit (`repoerr/README.md`) | `T-E43-F04-004` | Covers `templateenrich`, `entitydoc`, `portfolio`, `search`, `advanceguard`, `dbconn`, `repoerr`, `repoutil` |
| `NFR-001` (quality limits, `<= 500` LOC, `0` new `//nolint`) | Full repo gate | All (`T-001`..`T-004`) | `make lint`, `make lint-sqld`, `make check-file-length` |
| `NFR-002` (backward compatibility) | `TC-F04-003`, `TC-F04-011`, `TC-F04-012`, `TC-F04-013` | `T-001`, `T-004` | Parent `internal/repository/` tests + `internal/services/` tests pass |
| `NFR-003` (test isolation & stripped DB env) | All tests | All (`T-001`..`T-004`) | `t.TempDir()` + all 10 DB env vars unset + `SHELL=/bin/bash TMPDIR=/var/tmp` |
| `NFR-004` (Turso-portable string-based `IsSQLiteUniqueViolation`) | `TC-F04-009`, `TC-F04-011` | `T-003`, `T-004` | `repoerr/errors.go` untouched (string-based) |

## Cross-Feature (`I-03`, `I-04`) & Cross-Epic (`X-15`) Contract Tests

| ID | Producer | Consumer | Gate Mode | Shape source | Contract test pointer |
|---|---|---|---|---|---|
| `I-03` | `E43-F01` | `E43-F04` | `live` | [architecture.md §4.2](../architecture.md#42-repository-error-contract-and-co-located-test-layout) | Producer: `tests/contracts/e43_interactions_test.go#TestTC003_I03CleanV37BaselineForSubpackages`; Consumer: `worksession/analytics_test.go#TestWorkSession_CascadeDeleteOnTaskRemoval`, `document/repository_test.go#TestDocument_CascadeDeleteOnEntityRemoval`, `internal/searchindex/sql_test.go#TestSearchIndex_RebuildAndInsertOnV37DB`, `tag/repoerr_test.go#TestTag_RepoErrContract`, `entityhistory/repoerr_test.go#TestEntityHistory_I04_ErrorAndNoRowContracts`, `planhierarchy/repoerr_test.go#TestPlanHierarchy_RepoErrContract` |
| `I-04` | `E43-F02` | `E43-F04` | `live` | [architecture.md §4.2](../architecture.md#42-repository-error-contract-and-co-located-test-layout) | Producer: `tests/contracts/e43_f02_reconcile_test.go#TestTC004_I04EntityHistoryAndTemplateEnrichContract`; Consumer: `internal/repository/entityhistory/repoerr_test.go#TestEntityHistory_I04_ErrorAndNoRowContracts` |
| `X-15` | `E43` (`F01..F04`) | `E44` (`F01..F03`) | `contract-only` (staged) | `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2` | Producer UAT-05 (and epic UAT-01–UAT-06); consumer deferred under `X-15-E44-persistence-consumer-contract-coverage` |

## Caller-Path Contracts & Counterfactuals

| TC | Production Entrypoint | Lowest Mock Seam | Counterfactual (must go RED if reverted) |
|---|---|---|---|
| `TC-F04-001` | `WorkSessionRepository.GetSessionStatsByTaskID` | Real v37 `InitImmediateDB` | Reverting median to `AverageDuration` returns `110s` instead of `20s` (odd) and `90s` instead of `25s` (even) |
| `TC-F04-002` | `GetSessionAnalyticsByEpic` & `GetSessionAnalyticsByFeature` | Real v37 `InitImmediateDB` | Reverting median to `AverageDuration` returns `110s`/`90s` instead of `20s`/`25s` |
| `TC-F04-003` | `GetActiveSessionByTaskID` | Real v37 `InitImmediateDB` | Wrapping `sql.ErrNoRows` breaks strict `err == sql.ErrNoRows` assertion |
| `TC-F04-004` | Task deletion on v37 DB (`work_sessions` polymorphic cascade trigger) | Real v37 `InitImmediateDB` with an `entity_key`-only row (`task_id = NULL`, `entity_type = 'task'`, `entity_key = task.Key`) plus a `Create` row | Dropping the `I-03` trigger leaves `1` orphan `entity_key`-only row (whereas `task_id` FK alone only removes the `Create` row) |
| `TC-F04-005` | Document CRUD + entity deletion (`entity_documents` cascade) | Real v37 `InitImmediateDB` | Dropping cascade trigger leaves orphan `entity_documents` row |
| `TC-F04-006` | `searchindex` exports (`Columns`, `CreateTableSQL`, `RebuildSQL`, `InsertSQL`, `SupportsEntity`) in `package searchindex_test` | Real v37 `InitImmediateDB` (test issues its own `DELETE FROM entity_search_fts`) | Breaking column projection or `InsertSQL` WHERE clause fails real FTS5 execution |
| `TC-F04-007` | `progress.Calculator` methods | Pure Go (no DB) | Wrong weight/empty handling fails assertion |
| `TC-F04-008` | `document.DocumentRepository` (`GetByID`, `GetByTitle`, `CreateOrGet`, `Delete`) | Real v37 `InitImmediateDB` (cancelled `context.Context` / closed DB; `BEFORE INSERT` trigger for unique-race simulation) | Dropping `%w repoerr.ErrNotFound`, dropping second `%w` cause (`context.Canceled` / `"database is closed"`), or dropping `IsSQLiteUniqueViolation` re-query in `CreateOrGet` fails assertions |
| `TC-F04-009` | `entityrel.EntityRelationshipRepository` (`createRelationship`, `Delete`, `DeleteByEntitiesAndType`, queries) | Real v37 `InitImmediateDB` (cancelled ctx / closed DB) | Dropping `IsSQLiteUniqueViolation` / wrapped cause / `"already exists"` / `ErrNotFound` / dual `%w` (`ErrDatabaseFailure` + cause) fails assertions |
| `TC-F04-010` | `note.EntityNoteRepository` (`GetByID`, `Delete`, rejection/search/tx/rework queries) | Real v37 `InitImmediateDB` (cancelled ctx / closed DB) | Dropping `%w repoerr.ErrNotFound` or dual `%w` (`ErrDatabaseFailure` + cause `context.Canceled` / `"database is closed"`) fails assertions |
| `TC-F04-011` | `tag.TagRepository` & `tag.EntityTagRepository` | Real v37 `InitImmediateDB` (cancelled ctx / closed DB) | Replacing `ErrTagNotFound` wrap breaks `errors.Is(err, repoerr.ErrNotFound)` or `tagrepo.ErrTagNotFound`; dropping second `%w` loses original cause |
| `TC-F04-012` | `entityhistory.EntityHistoryRepository` (`LatestStatusTx`, `GetLastNonTerminalStatus`, reads/writes) | Real v37 `InitImmediateDB` (cancelled ctx / closed DB) | Converting `GetLastNonTerminalStatus` no-row to error breaks `found == false, err == nil`; omitting `ErrNotFound` on `LatestStatusTx` or dropping second `%w` cause fails assertions |
| `TC-F04-013` | `planhierarchy.Repository` (`ReadDirectChildren`) | Real v37 `InitImmediateDB` (cancelled ctx / closed DB) | Converting `readLeafParent` no-row to error breaks `ParentFound == false, err == nil`; dropping second `%w` cause fails assertions; `json.Unmarshal` error excluded from `ErrDatabaseFailure` |
