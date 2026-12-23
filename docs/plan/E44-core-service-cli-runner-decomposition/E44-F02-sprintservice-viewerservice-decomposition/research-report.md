---
research_schema: 2
rigor: complex
categories:
  - backend
  - api
related_work: true
---

# E44-F02 Research Report: SprintService & ViewerService Decomposition

## Scope

Survey `internal/services/sprint_service.go`, `internal/services/viewer_service.go`, `internal/services/viewer_file_scope.go`, `internal/services/edit_service.go`, `internal/services/file_scope_policy.go`, their composition roots, and their contract/unit test suites at commit `b520c182` to drive `E44-F02` specification, test planning, and TDD task generation. Primary scope: [feature.md](feature.md), [epic.md](../epic.md), and [architecture.md](../architecture.md) §3.2.

**Shared vocabulary:**
- **`SprintExternalTaskLookupRepo`:** Narrow interface (`GetByKeys(ctx context.Context, keys []string) (map[string]*models.Task, error)`) replacing concrete `repository.NewTaskRepository(s.db)` inside `SprintService.batchLookupExternalTasks`.
- **`fileScopeMode`:** Closed enum (`fileScopeRead`, `fileScopeWrite`) distinguishing viewer read/folder-browse enforcement from write enforcement (which adds `isAllowedWriteExtension`).
- **Two-branch preflight containment:** Checking `isContained(absRoot, cleanAbs)` **or** `isContained(rootCanon, cleanAbs)` (never Boolean `&&`) before `EvalSymlinks`, followed by strict `isContained(rootCanon, targetCanon)` after `EvalSymlinks`.
- **`TD-286` / `TD-287` limit exceptions:** The 13 `coding-standards.md` rows (`2` file-length rows + `11` function rows) marked *"Superseded when Epic E44 decomposes viewer_service.go / sprint_service.go"*.

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E44-core-service-cli-runner-decomposition/E44-F02-sprintservice-viewerservice-decomposition/feature.md; docs/plan/E44-core-service-cli-runner-decomposition/epic.md; docs/plan/E44-core-service-cli-runner-decomposition/architecture.md
- [x] `affected_implementation_or_contract` — Evidence: internal/services/sprint_service.go; internal/services/viewer_service.go; internal/services/viewer_file_scope.go; internal/services/edit_service.go; internal/services/file_scope_policy.go; internal/services/interface_checks.go; internal/cli/services_domain_accessors.go; internal/viewer/server/wire_helpers.go; docs/architecture/coding-standards.md
- [x] `related_work` — Evidence: docs/plan/E44-core-service-cli-runner-decomposition/research-report.md; internal/services/sprint_atomic_tx.go:15-16; internal/services/file_scope_policy_test.go; docs/architecture/coding-standards.md:107-119
- [x] `pattern_contract` — Evidence: internal/services/sprint_service.go:185-248,3105-3170; internal/services/viewer_file_scope.go:13-225; internal/services/edit_service.go:61-111; internal/services/helpers.go:23-25; .golangci-limits.yml; .golangci.yml
- [x] `dependency_impact` — Evidence: internal/services/sprint_service_test.go:4152,4186,4220,4248,4284,4328,4969; internal/services/viewer_service_test.go:1753; tests/contracts/e19_f10_interactions_test.go:17; tests/contracts/e43_f02_analytics_test.go; tests/contracts/e43_interactions_test.go
- [x] `cross_boundary_risks` — Evidence: internal/services/viewer_file_scope.go:68-86,163-176; internal/services/edit_service.go:68-97; .golangci-limits.yml:1-23; internal/services/sprint_service.go:736-773,1469-1595
- [x] `alternatives` — Evidence: internal/services/sprint_atomic_tx.go:15-16; internal/services/sprint_service.go:2915-3653; internal/services/viewer_service.go:2192-2685

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| `SprintService` decomposition (`internal/services/sprint_service.go`, 3,818 LOC) | EXTEND | Decompose in-package into 11 cohesive `sprint_*.go` files (`<= 450` LOC each, target `250–425` LOC). Pre-existing sibling files (`sprint_atomic_tx.go`, `sprint_reorder_queue.go`, `sprint_capacity_defaults.go`, `sprint_repo_adapter.go`, `sprint_admission_service.go`, `sprint_analytics_*.go`) remain intact. |
| `TD-287` & `TD-286` `//nolint` retirement | CONTRADICTS | `sprint_service.go` has `5` `//nolint:gocyclo[,funlen]` functions (`:801,1366,1977,2278,2610`) plus `3` `defer tx.Rollback() //nolint:errcheck` (`:2090,2586,2683`); `viewer_service.go` has `6` `//nolint:gocyclo,funlen` functions (`:1170,1556,1652,1956,2081,2192`). Decompose all 11 functions to `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, replace the 3 `defer tx.Rollback()` nolints with `defer func() { _ = tx.Rollback() }()`, and delete all 13 superseded rows from `docs/architecture/coding-standards.md:107-119`. |
| Concrete `TaskRepository` instantiation (`sprint_service.go:3151`) | CONTRADICTS | `sprint_service.go:3151` is the sole `repository.New*` call in non-test `internal/services/*.go`. Replace with injected `SprintExternalTaskLookupRepo` wired via `SetExternalTaskLookupRepo` in `internal/cli/services_domain_accessors.go:230` and `internal/viewer/server/wire_helpers.go:247` (using existing `d.taskRepo`), plus compile-time check in `internal/services/interface_checks.go`. |
| Legacy `sprint_service_test.go` (7,835 LOC) & `viewer_service_test.go` (6,091 LOC) | REUSE | `.golangci-limits.yml` runs `--whole-files` against every Go file changed since `4745edab4597ed0ee9ff9f36fec22acc6dd203f6` with no `_test.go` exclusion; touching either file triggers `37` (`sprint_service_test.go`) or `27` (`viewer_service_test.go`) pre-existing violations. Leave both files completely untouched (`TD-287` `sprint_atomic_tx.go:15-16` precedent) and place all new tests in `<= 450`-LOC files. |
| `ViewerService` decomposition (`internal/services/viewer_service.go`, 2,685 LOC) | EXTEND | Decompose in-package into 9 cohesive `viewer_*.go` files (`<= 450` LOC each, target `190–410` LOC), keeping `viewer_file_scope.go` alongside. |
| Shared `file_scope_policy.go` (note `8562`) | EXTEND | Consolidate `resolveCanonicalRoot`, `checkPreflightScope` (two-branch `absRoot` / `rootCanon` `switch`), and `verifyCanonicalScope` with `fileScopeMode` into `internal/services/file_scope_policy.go`; delegate from `viewer_file_scope.go` and `edit_service.go` (deleting `checkPreflightReadScope`, `checkFolderPreflightScope`, `verifyCanonicalReadScope`, `checkPreflightEditScope`, `verifyCanonicalEditScope`). |
| Source-scanning contract test (`tests/contracts/e19_f10_interactions_test.go:17`) | EXTEND | Sole repo test reading `internal/services/sprint_service.go` directly. Update to glob and concatenate all non-test `internal/services/sprint_*.go` files. |
| Preserved `X-16` / `X-17` contracts | REUSE | `tests/contracts/e43_f02_analytics_test.go` (`X-16`) and `tests/contracts/e43_interactions_test.go` (`X-17` `FeatureTasks()`) must pass unchanged. |

## Findings

### 1. `SprintService` Split Inventory & Exact `<= 450`-LOC Budget
- `internal/services/sprint_service.go` (`3,818` LOC): naive `sprint_readiness.go` (`:2915-3408,3593-3653`) is `555` raw LOC. Moving `PlanSprint` + `SprintPlanView` + `buildCapacityRows` + `aggregateCapacityTotals` + `collectSizedAnomalies` into `sprint_capacity.go` (~`345` LOC), moving external-dependency lookup helpers (`buildAssignedKeys`, `parseAssignmentDependsOn`, `computeExternalDependencyTerminalStatus`, `collectExternalDepKeys`, `batchLookupExternalTasks`, `externalDepBatchSize`) into `sprint_reorder.go` (~`395` LOC), moving `CountNullSprintOrder` into `sprint_reorder.go`, and moving `ArchiveSprint` into `sprint_goal_review.go` (~`365` LOC) keeps all **11** `sprint_*.go` files strictly `<= 450` LOC without stripping bug-rationale comments (`B044`, `B058`, `B059`, `TD-153`).
- `5` `TD-287` `//nolint` functions to decompose (`funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`): `AddEntityToSprint` (`:801`), `buildOrderedView` (`:1366`), `ReorderAssignment` (`:1977`), `BulkAddToSprint` (`:2278`), `CloseSprintWithCarryover` (`:2610`).
- `3` `defer tx.Rollback() //nolint:errcheck` sites (`:2090, 2586, 2683`) replaced with `defer func() { _ = tx.Rollback() }()`.

### 2. `SprintExternalTaskLookupRepo` vs 7 `B058` Tests in `sprint_service_test.go`
- Lines `4152, 4186, 4220, 4248, 4284, 4328, 4969` in `internal/services/sprint_service_test.go` pass `testDB` / `schemalessDB` to `NewSprintService(mockRepo, wf, mockAssignRepo, nil, nil, testDB)` without calling `SetExternalTaskLookupRepo`.
- `.golangci.yml` does **not** enable `gochecknoglobals` or `gochecknoinits`. Declaring unexported `var testDefaultExternalTaskLookupFromDB func(*repository.DB) SprintExternalTaskLookupRepo` in `sprint_service.go` (always `nil` in production binaries) and initializing it solely in `internal/services/sprint_external_lookup_test.go`'s `func init()` preserves `sprint_service_test.go` untouched, requires `0` `//nolint` directives, is write-once at process init (`-race` safe), keeps `0` `TaskRepository` / `NewTaskRepository` references inside `internal/services/sprint_*.go`, and lets `computeExternalDependencyTerminalStatus` check `if s.externalTaskRepo == nil` (so pure mocks work with `s.db == nil` and `SetExternalTaskLookupRepo(nil)` explicitly disables lookup).
- In `package contracts` (`tests/contracts/`), `internal/services/*_test.go` is not compiled, so `testDefaultExternalTaskLookupFromDB == nil`. Testing `cli.GetSprintService()` and `viewerserver.WireServicesWithConfig()` on `GetSprintReadiness`/`PlanSprint` with a completed external task dependency in `tests/contracts/` proves production wiring works without the test fallback.

### 3. `ViewerService` Split Inventory & Exact `<= 450`-LOC Budget
- `internal/services/viewer_service.go` (`2,685` LOC): naive `viewer_browse.go` (`:2192-2685`) is `494` raw LOC. Moving `RecentActivity`, `WorkflowMeta`, `buildWorkflowLevelMeta`, `transitionDirection`, and `projectNameFromRoot` into `viewer_core.go` (~`325` LOC) keeps all **9** `viewer_*.go` files strictly `<= 450` LOC.
- `6` `TD-286` `//nolint` functions to decompose: `Hierarchy` (`:1170`), `applyTagsToHierarchy` (`:1556`), `pruneHierarchy` (`:1652`), `resolveEntityID` (`:1956`), `resolveFilePath` (`:2081`), `FeatureTasks` (`:2192`).
- Preserved `internal/services/viewer_service.go` nesting check found `0` functions currently exceeding depth `4`; all newly extracted helpers must maintain nesting `<= 4`.

### 4. `file_scope_policy.go` Symlinked-Root Preflight & `SecurityError.Path` Audit (Note `8562`)
- `viewer_file_scope.go:68-86` (`checkPreflightReadScope`) uses a two-branch `switch` (`isContained(absRoot, cleanAbs)` or `isContained(rootCanon, cleanAbs)`); `checkFolderPreflightScope` (`:163-176`) and `edit_service.go:70-96` (`checkPreflightEditScope`) check `absRoot` only.
- **Critical invariant:** When `projectRoot` traverses a symlink (`absRoot != rootCanon`), a pre-`EvalSymlinks` path `filepath.Join(absRoot, relPath)` is contained in `absRoot` and **not yet** in `rootCanon`. Requiring Boolean `&&` in preflight would reject every valid read/write under a symlinked root. Preflight MUST preserve the two-branch `switch`, and Stage 2 `verifyCanonicalScope` MUST strictly enforce `isContained(rootCanon, targetCanon)` after `EvalSymlinks`.
- Repo-wide scan confirmed zero tests assert `SecurityError.Path` on `File`, `FileByPath`, `FolderFiles`, or `WriteFile` (only `TestSecurityError_Error` at `viewer_service_test.go:1753` tests `.Error()` on a struct literal). Passing `filepath.Join(root.absPath, relPath)` from `listScopedFolderFiles` into `checkPreflightScope` is safe.

### 5. Cross-Boundary & Existing Test Findings
- `tests/contracts/e19_f10_interactions_test.go:17` reads `internal/services/sprint_service.go` and asserts 11 markers (`AddEntityToSprint`, `s.admissionSvc.Evaluate(ctx, input.EntityKey)`, `BulkAddToSprint`, `SelectSprint`, `filterSprintSelectionAdmission`, `GetSprintReadiness`, `applyReadinessAdmission`, `PlanSprint`, `filterSprintPlanAdmission`, `CloseSprintWithCarryover`, `GetLatestGoalReviewTx`). Updating it to concatenate all non-test `internal/services/sprint_*.go` files keeps the contract test meaningful post-split.
- `internal/cli/commands/tags_test.go:660` statically checks `./internal/services/` imports (must include `internal/repository/tag`, must exclude `internal/cli` and `spf13/cobra`). Preserved naturally.

## Decisions

1. Keep the exact `11` `sprint_*.go` and `9` `viewer_*.go` filenames from `architecture.md §3.2`, every file strictly `<= 450` LOC with `0` `//nolint` directives.
2. Inject `SprintExternalTaskLookupRepo` via `SetExternalTaskLookupRepo` in `GetSprintService()` and `wireViewer()`; keep `sprint_service_test.go` untouched via write-once `testDefaultExternalTaskLookupFromDB` initialized solely in `sprint_external_lookup_test.go`, proven `nil`-safe in `tests/contracts/`.
3. Decompose all `11` `TD-286`/`TD-287` functions to `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, and delete all `13` superseded rows from `docs/architecture/coding-standards.md`.
4. Consolidate `resolveCanonicalRoot`, `checkPreflightScope` (two-branch `switch`), and `verifyCanonicalScope` with `fileScopeMode` in `file_scope_policy.go`, updating `viewer_file_scope.go` and `edit_service.go`.
5. Leave `sprint_service_test.go` and `viewer_service_test.go` completely untouched; update `tests/contracts/e19_f10_interactions_test.go` to glob `sprint_*.go`.

## Sources

- [feature.md](feature.md), [epic.md](../epic.md), [architecture.md](../architecture.md), [E44-interaction-map.md](../E44-interaction-map.md), [E44-cross-epic-map.md](../E44-cross-epic-map.md), [coding-standards.md](../../../architecture/coding-standards.md)
- Verified Go source files cited above at commit `b520c182`.
