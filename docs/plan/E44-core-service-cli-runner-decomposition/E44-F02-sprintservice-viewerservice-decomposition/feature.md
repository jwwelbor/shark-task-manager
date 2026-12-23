---
feature_key: E44-F02
epic_key: E44
title: SprintService & ViewerService Decomposition
order: 2
size: 5
description: Decompose SprintService (3,941 LOC) and ViewerService (2,867 LOC) into cohesive <= 500 LOC services obeying C <= 10, eliminating concrete repository instantiation and consuming E43's Schema v37, entity_history, worksession median, and repoerr-standardized repository contracts.
---

# SprintService & ViewerService Decomposition

Decompose `internal/services/sprint_service.go` (3,941 LOC) and `internal/services/viewer_service.go` (2,867 LOC) into cohesive `<= 500` LOC services obeying `C <= 10`, eliminating concrete `repository.NewTaskRepository(s.db)` instantiation and building directly on `E43`'s Schema v37 polymorphic integrity, `entity_history`-backed sprint analytics, `worksession` median fix, and `repoerr`-standardized repository interfaces. This feature removes the two largest god services in `internal/services/` and stabilizes service contracts consumed by `E45`; it stays `draft` until `E43` delivers `X-15` and `E44` enters active planning/decomposition. Execution order: 2 (sequenced after `E43` and `E44-F01`). Consumer test-planning obligation: `X-15-E44-persistence-consumer-contract-coverage` (closure owner for `SprintService` & `ViewerService` persistence consumption). Consumes: X-15 (shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`).

- **Epic PRD**: [epic.md](../epic.md)
- **Producer Architecture (`X-15`)**: [E43 architecture.md](../../E43-persistence-schema-v37-modernization/architecture.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
