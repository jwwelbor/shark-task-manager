---
feature_key: E43-F04
epic_key: E43
title: Worksession Median Fix, Co-Located Tests & repoerr Standardization
order: 4
size: 3
description: "Compute true statistical median durations and split worksession/repository.go under 500 LOC, add co-located tests in worksession, document, searchindex, and progress, and standardize repository error mapping onto repoerr with documented exemptions. Consumes: I-03 (architecture.md#42-repository-error-contract-and-co-located-test-layout), I-04 (architecture.md#42-repository-error-contract-and-co-located-test-layout). Produces: X-15 (E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2)."
---

# Worksession Median Fix, Co-Located Tests & repoerr Standardization

Fix `internal/repository/worksession/repository.go` to compute true statistical median duration (empty = 0, odd = middle element, even = mean of two middle elements) across `GetTaskSessionStats`, `GetSessionAnalyticsByEpic`, and `GetSessionAnalyticsByFeature` while extracting duplicated epic/feature scan-and-aggregation logic so the file stays `<= 500` LOC. Add co-located `*_test.go` unit test suites directly in `internal/repository/worksession/`, `internal/repository/document/`, `internal/searchindex/`, and `internal/progress/` against the clean Schema v37 `InitImmediateDB` baseline without regressing existing parent `internal/repository/` tests. Standardize error mapping onto `internal/repository/repoerr` (`ErrNotFound`, `IsSQLiteUniqueViolation`, `ErrDatabaseFailure`, keeping `IsSQLiteUniqueViolation` string-based for Turso portability) across `document`, `entityrel`, `note`, `tag` (wrapping/aliasing `ErrTagNotFound`), `entityhistory`, and `planhierarchy`, while documenting explicit exemptions for pure read-only/join/utility packages (`templateenrich`, `entitydoc`, `portfolio`, `search`, `advanceguard`, `dbconn`, `repoerr`, `repoutil`). This feature fixes misreported session medians, closes co-located test blind spots, and provides uniform repository error contracts for `E44`; key integration points are `WorkSessionRepository`, the four test packages, and the listed repository subpackages. Execution order: 4 (depends on `E43-F01` for the Schema v37 test DB baseline and `E43-F02` for final `entityhistory` and `templateenrich` query signatures). Owns UAT-05 (`docs/plan/E43-persistence-schema-v37-modernization/uat-plan.md`). Consumes: I-03, I-04. Produces: X-15.

## Shared Contract Citations

- **Consumes `I-03` (producer: `E43-F01`):** Shape source — [architecture.md §4.2 Repository Error Contract and Co-Located Test Layout](../architecture.md#42-repository-error-contract-and-co-located-test-layout).
- **Consumes `I-04` (producer: `E43-F02`):** Shape source — [architecture.md §4.2 Repository Error Contract and Co-Located Test Layout](../architecture.md#42-repository-error-contract-and-co-located-test-layout).
- **Produces `X-15` (consumers: `E44-F01`, `E44-F02`, `E44-F03`):** Shape source — `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`.

- **Epic PRD**: [epic.md](../epic.md)
- **Epic Architecture**: [architecture.md](../architecture.md)
- **Interaction Map**: [E43-interaction-map.md](../E43-interaction-map.md)
- **Cross-Epic Map**: [E43-cross-epic-map.md](../E43-cross-epic-map.md)
