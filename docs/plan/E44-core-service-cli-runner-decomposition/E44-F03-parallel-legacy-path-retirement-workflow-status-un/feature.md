---
feature_key: E44-F03
epic_key: E44
title: Parallel Legacy Path Retirement & Workflow Status Unification
order: 3
size: 5
description: Consolidate duplicate parent-reopen paths, legacyTaskTransition vs AggregateMutationCoordinator, and N+1 CascadeService vs PlanHierarchyService, remove raw SQL from taskcreation/creator.go atop E43's entity_history/repoerr layer, replace hardcoded workflow status literals with workflow.Service queries, and complete keys.KeyService.Parse.
---

# Parallel Legacy Path Retirement & Workflow Status Unification

Consolidate the 3 duplicate parent-reopen implementations, dual `legacyTaskTransition` vs `AggregateMutationCoordinator`, and N+1 `CascadeService` vs set-oriented `PlanHierarchyService`, remove raw SQL from `internal/taskcreation/creator.go` atop `E43`'s `entity_history` and `repoerr`-standardized repository layer, replace hardcoded `"completed"`/`"ready_for_review"` literals with `workflow.Service` queries, and complete `keys.KeyService.Parse` for `TD-###`/`I-YYYY-MM-DD-##`. This feature eliminates triple-maintenance drift across workflow transitions and custom workflows; it stays `draft` until `E43` delivers `X-15` and `E44` enters active planning/decomposition. Execution order: 3 (sequenced after `E43` and `E44-F02`). Consumer test-planning obligation: `X-15-E44-persistence-consumer-contract-coverage` (closure owner for `taskcreation` & legacy-path persistence consumption). Consumes: X-15 (shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`).

- **Epic PRD**: [epic.md](../epic.md)
- **Producer Architecture (`X-15`)**: [E43 architecture.md](../../E43-persistence-schema-v37-modernization/architecture.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
