---
feature_key: E44-F02
epic_key: E44
title: SprintService & ViewerService Decomposition
order: 2
size: 5
description: Decompose SprintService (3,818 LOC) into 11 <=450-LOC files and ViewerService (2,685 LOC) into 9 <=450-LOC files obeying funlen<=50 and gocyclo<=10, inject SprintExternalTaskLookupRepo replacing repository.NewTaskRepository(s.db) at line 3151, unify viewer_file_scope.go and edit_service.go onto file_scope_policy.go preserving absRoot+rootCanon symlink containment (note 8562), and validate X-16 and X-17 unchanged.
---

# SprintService & ViewerService Decomposition

Triggered by `shark sprint *` CLI commands and `/api/v1/viewer/*` + `/api/v1/edit/*` HTTP requests along `internal/services/sprint_*.go`, `internal/services/viewer_*.go`, `internal/services/file_scope_policy.go`, `internal/services/edit_service.go`, and CLI/Viewer service wiring, this feature decomposes `internal/services/sprint_service.go` (3,818 LOC) in-package into 11 cohesive `<= 450`-LOC files and `internal/services/viewer_service.go` (2,685 LOC) in-package into 9 cohesive `<= 450`-LOC files obeying `funlen <= 50`, `gocyclo <= 10`, and nesting `<= 4`, eliminates concrete `repository.NewTaskRepository(s.db)` instantiation inside `batchLookupExternalTasks` (`sprint_service.go:3151`) via an injected `SprintExternalTaskLookupRepo` interface, consolidates duplicated preflight and canonical path-containment helpers across `viewer_file_scope.go` and `edit_service.go` into shared `file_scope_policy.go` (`checkPreflightScope` / `verifyCanonicalScope`, note `8562`) preserving both `absRoot` and `rootCanon` symlinked-root checks for reads and writes plus write-only `isAllowedWriteExtension`, and preserves existing `X-16` sprint analytics (`e43_f02_analytics_test.go`) and `X-17` `FeatureTasks()` viewer relationship (`e43_interactions_test.go`) contracts atop `E43`'s Schema `v37`, `entity_history`, `worksession` median fix, and `repoerr`-standardized repositories. Size `5` (`L`) stays whole because `SprintService`, `ViewerService`, and `file_scope_policy.go` share package `services` types and CLI/Viewer wiring constructors; internal task checkpoints are (1) `SprintService` 11-file split + injected `SprintExternalTaskLookupRepo`, (2) `ViewerService` 9-file split, and (3) shared `file_scope_policy.go` + `X-16`/`X-17` contract verification. Execution order: 2. Prerequisites: `E43` `X-15` delivered on `main` and `E44-F01` (`I-01`). Complete UAT: `UAT-02`, `UAT-05` (`X-15` service consumer slice). Outputs for consumers: decomposed `sprint_*.go` / `viewer_*.go` seams (`resolveEntityTypeAndID`, workflow index) and shared `file_scope_policy.go`. Produces: I-03 (shape source: `architecture.md §3.2 In-Package SprintService and ViewerService Decomposition and Shared File-Scope Policy`), X-18 (shape source: `E44 architecture.md §3.1, §3.2`). Consumes: I-01 (shape source: `architecture.md §3.1 CLI Typed Exit-Code, Atomic Singletons, and Unified Server/Viewer Config Wiring`), X-15 (shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`; closure key: `X-15-E44-persistence-consumer-contract-coverage`). Validates: X-16 (shape source: `E43 architecture.md §3.3`), X-17 (shape source: `E43 architecture.md §3.2`).

- **Epic PRD**: [epic.md](../epic.md)
- **E44 Architecture**: [architecture.md](../architecture.md)
- **Interaction Map**: [E44-interaction-map.md](../E44-interaction-map.md)
- **Cross-Epic Map**: [E44-cross-epic-map.md](../E44-cross-epic-map.md)
- **Producer Architecture (`X-15`)**: [E43 architecture.md](../../E43-persistence-schema-v37-modernization/architecture.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)

## Split review

`E44-F02` (`size: 5` / `L`) stays whole because `SprintService`, `ViewerService`, `viewer_file_scope.go`, `edit_service.go`, and `file_scope_policy.go` share package `services` types (`SprintPlanView`, `SprintReadiness`, `SecurityError`, `FileTooLargeError`, `isContained`) and the same CLI/Viewer composition roots (`internal/cli/services_domain_accessors.go`, `internal/viewer/server/wire_helpers.go`). Execution is governed by 4 sequential TDD task checkpoints (`T-E44-F02-001`..`T-E44-F02-004`).
