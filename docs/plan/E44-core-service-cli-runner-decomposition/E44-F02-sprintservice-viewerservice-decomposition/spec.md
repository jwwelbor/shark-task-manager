---
feature_key: E44-F02
epic_key: E44
title: SprintService & ViewerService Decomposition — Specification
last_updated: 2026-12-23
---

# E44-F02 Specification: SprintService & ViewerService Decomposition

## Upstream Context & Critical-Path Guard

- **Business context & epic goals:** See [epic.md](../epic.md) §1–§2 (#2, #5) and §6 (`UAT-02`, `UAT-05`).
- **System architecture & ADRs:** See [architecture.md](../architecture.md) §1, §2 (ADR-004), and §3.2.
- **Research report & verified inventory:** See [research-report.md](research-report.md) (schema v2, `rigor: complex`).
- **Schema boundary:** **Zero database schema changes, zero new tables, zero new migrations.** `CurrentSchemaVersion` remains `37` (`E43` `X-15`).
- **Product critical-path guard (advisory — missing files do not block):**
  - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
  - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
  - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
  - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Requirements

Incremental over [epic.md](../epic.md) §2 #2/#5, §6 `UAT-02`/`UAT-05`, and [uat-plan.md](../uat-plan.md) `UAT-02`/`UAT-05`.

### Functional Requirements

- **REQ-F-001 (`SprintService` 11-File `<= 450`-LOC Decomposition & `TD-287` Compliance):**
  Decompose `internal/services/sprint_service.go` (`3,818` LOC) in-package into these **exact 11 files**, each strictly `<= 450` LOC (preserving all exported signatures, error messages, and bug-rationale comments `B044`, `B058`, `B059`, `TD-153`), obeying `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, and **`0` `//nolint` directives** (decomposing all 5 `TD-287` functions — `AddEntityToSprint`, `buildOrderedView`, `ReorderAssignment`, `BulkAddToSprint`, `CloseSprintWithCarryover` — and replacing all 3 `defer tx.Rollback() //nolint:errcheck` with `defer func() { _ = tx.Rollback() }()`). Pre-existing sibling files (`sprint_atomic_tx.go`, `sprint_reorder_queue.go`, `sprint_capacity_defaults.go`, `sprint_repo_adapter.go`, `sprint_admission_service.go`, `sprint_analytics_*.go`) remain intact.
  1. `sprint_service.go` (~315 LOC): `pluralize`, repository/reader interfaces (incl. `SprintExternalTaskLookupRepo`), input/filter DTOs, `SprintService`, `testDefaultExternalTaskLookupFromDB`, `NewSprintService`, setters (incl. `SetExternalTaskLookupRepo`), `TransitionStatus`, `GetNextStatus`, `makeResolveActionFn`, `getTracer`.
  2. `sprint_crud.go` (~390 LOC): `CreateSprint`, `GetSprint`, `ListSprints`, `listSprintsByExactStatuses`, `listSprintsByWorkflowStatuses`, `UpdateSprint`, `DeleteSprint`, `StartSprint`, `CloseSprint`.
  3. `sprint_assignment.go` (~415 LOC): `AddEntityInput`, `CapacityWarning`, `resolveEntityTypeAndID`, `lookupEntityID`, `resolveFallbackEntityTypeAndID` (stable seam for `E44-F03` `I-03`), decomposed `AddEntityToSprint` + step helpers (preserving `"s.admissionSvc.Evaluate(ctx, input.EntityKey)"`), `validSprintOverrideReason`, `computeCapacityWarning`, `RemoveEntityFromSprint`.
  4. `sprint_backlog.go` (~345 LOC): backlog DTOs/options, `sprintAssignableWorkflowLevels`, `validBacklogEntityTypes`, `normalizeBacklogEntityType`, `GetSprintBacklog`, decomposed `buildOrderedView` + `compareBacklogItemViews`, `buildGroupedView`, `backlogItemToView`, `resolveBacklogViewMode`, `validateBacklogEntityTypeFilter`, `resolveBacklogBlockedStatuses`, `filterBlockedBacklogItems`, `countCompletedBacklogItems`, `computeCompletionPercent`.
  5. `sprint_workflow.go` (~355 LOC): sprint status/phase helpers, `sprintEntityWorkflowIndex` + methods, `sprintPullWorkflowIndex` + methods, `normalizedStatusSet`, `workflowStatusKey`, `canonicalWorkflowStatuses`, `workflowStatusMatchesAny`, `workflowStatusVocabulary`, `terminalSet`, `successfulTerminalSet` (stable seam for `E44-F03` `I-03`).
  6. `sprint_selection.go` (~390 LOC): `GetNextTask`, `SprintSelectionInput`, `SprintSelection`, `SelectSprint`, `SelectActiveSprint`, selection filter/sort/reason helpers, `evaluateAndOverride`.
  7. `sprint_reorder.go` (~395 LOC): `CountNullSprintOrder`, decomposed `ReorderAssignment` + helpers, `orderedWithoutTarget`, `buildReorderClearOps`, `buildRenumberOps`, `topNAssignments`, plus external-dependency lookup helpers (`buildAssignedKeys`, `parseAssignmentDependsOn`, `computeExternalDependencyTerminalStatus`, `collectExternalDepKeys`, `batchLookupExternalTasks`, `externalDepBatchSize`).
  8. `sprint_bulk_add.go` (~320 LOC): `BulkAddInput`, `BulkAddResult`, decomposed `BulkAddToSprint` + candidate/admission/order-repair/attribution/warning helpers, `GetCarryoverBehavior`, `bulkMin`.
  9. `sprint_goal_review.go` (~365 LOC): `ArchiveSprint`, `CarryoverMode`, `SprintCloseResult`, `SubmitSprintGoalReviewInput`, `validateGoalReviewInput`, `SubmitSprintGoalReview`, decomposed `CloseSprintWithCarryover` + helpers (keeping `GetLatestGoalReviewTx`), `recordSprintCloseTx`, `resolveCarryoverMode`.
  10. `sprint_capacity.go` (~345 LOC): `CapacityRow`, `SetSprintCapacityInput`, `SetSprintCapacity`, `GetSprintCapacity`, `SprintPlanView`, `PlanSprint` + loaders/admission helpers, `buildCapacityRows`, `aggregateCapacityTotals`, `collectSizedAnomalies` (headroom: may also hold `computeReadinessFromData` if `sprint_readiness.go` approaches `450` LOC).
  11. `sprint_readiness.go` (~420–444 LOC, or ~385 LOC with `computeReadinessFromData` in `sprint_capacity.go`): `ReadinessFactor`, `SprintReadiness`, `GetSprintReadiness`, `applyReadinessAdmission`, the 6 factor calculators, `computeReadinessFromData`.
  Update `tests/contracts/e19_f10_interactions_test.go` to glob and concatenate all non-test `internal/services/sprint_*.go` files before asserting the 11 `E19-F10` shared-admission markers.

- **REQ-F-002 (`SprintExternalTaskLookupRepo` Injection — `CONTRACT-F02-001`):**
  Define `SprintExternalTaskLookupRepo` (`GetByKeys(ctx context.Context, keys []string) (map[string]*models.Task, error)`) and `(*SprintService).SetExternalTaskLookupRepo(repo SprintExternalTaskLookupRepo)`. Add compile-time assertion `var _ SprintExternalTaskLookupRepo = (*repository.TaskRepository)(nil)` in `internal/services/interface_checks.go`. Wire `svc.SetExternalTaskLookupRepo(repository.NewTaskRepository(db))` in `internal/cli/services_domain_accessors.go:GetSprintService()` and `sprintSvc.SetExternalTaskLookupRepo(d.taskRepo)` in `internal/viewer/server/wire_helpers.go:wireViewer()`. Replace `repository.NewTaskRepository(s.db)` inside `batchLookupExternalTasks` with `s.externalTaskRepo.GetByKeys(ctx, keys[i:end])`, checking `if s.externalTaskRepo == nil` in `computeExternalDependencyTerminalStatus` (so pure mocks work with `s.db == nil` and `SetExternalTaskLookupRepo(nil)` disables lookup). Keep `internal/services/sprint_service_test.go` completely untouched via write-once `var testDefaultExternalTaskLookupFromDB func(*repository.DB) SprintExternalTaskLookupRepo` (`nil` in all production builds, set only in `internal/services/sprint_external_lookup_test.go` `init()`).

- **REQ-F-003 (`ViewerService` 9-File `<= 450`-LOC Decomposition & `TD-286`/`TD-287` Exception Retirement — `CONTRACT-F02-002`):**
  Decompose `internal/services/viewer_service.go` (`2,685` LOC) in-package into these **exact 9 files**, each strictly `<= 450` LOC (preserving all exported signatures, JSON tags, and `B017`/`ADR-F06-2`/`ADR-F06-4` rationale comments), obeying `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, and **`0` `//nolint` directives** (decomposing all 6 `TD-286` functions: `Hierarchy`, `applyTagsToHierarchy`, `pruneHierarchy`, `resolveEntityID`, `resolveFilePath`, `FeatureTasks`):
  1. `viewer_service.go` (~205 LOC): constants, `SecurityError`, `FileTooLargeError`, `Viewer*Repository` interfaces, `BulkEntityDoc`, `TagReader`.
  2. `viewer_types.go` (~355 LOC): DTO types (`TagDTO`..`SprintCatalog`), `ViewerSprintService`, `ViewerSprintAnalyticsService`, `hierarchySprintSummaryStatuses`.
  3. `viewer_core.go` (~325 LOC): `ViewerService`, `NewViewerService`, `With*` builders, `Tags`, `RecentActivity`, `WorkflowMeta`, `buildWorkflowLevelMeta`, `transitionDirection`, `projectNameFromRoot`.
  4. `viewer_sprint.go` (~205 LOC): `resolveSprint`, `buildSprintCatalog`, `SprintOverview`, `SprintPlan`, `SprintReport`, `isSprintSummaryStatus`.
  5. `viewer_summary.go` (~245 LOC): `Summary`, `summarizeBugs`, `summarizeTechDebts`, `summarizeIdeas`, `enrichEntityCounts`, `buildStatusColorInfo`, `ideaStatusOrder`, `ideaStatusColors`, `enrichIdeaCounts`, `getProgressWeight`, `parseViewerRelationships` (headroom: may also hold `synthesizeIdeaContent` / `synthesizeIdeaMarkdown` if `viewer_entity_reads.go` approaches `450` LOC).
  6. `viewer_hierarchy.go` (~335 LOC): decomposed `Hierarchy` + tree/doc/flat-section builder helpers, `listHierarchyQuestions`, `colorOrGray`, `phaseOrUnknown`.
  7. `viewer_hierarchy_filter.go` (~265 LOC): `computeHierarchyTagIDSets`, `fetchTagsForHierarchy`, `flatEntityIDs`, decomposed `applyTagsToHierarchy` + shared `applyTagsToFlatSlice`, decomposed `pruneHierarchy` + shared `pruneFlatSlice`.
  8. `viewer_entity_reads.go` (~405–430 LOC, or ~370 LOC with `synthesizeIdea*` in `viewer_summary.go`): `synthesizeIdeaContent`, `synthesizeIdeaMarkdown`, `History`, `Notes`, `RelatedDocs`, `detectEntityType`, decomposed `resolveEntityID`, `File`, `FileByPath`, decomposed `resolveFilePath`.
  9. `viewer_browse.go` (~395 LOC): decomposed `FeatureTasks` + sort/tag/filter/paginate/decorate helpers, `canonicalProjectRoot`, `resolvedProjectPath`, `resolveRelativePath`, `resolveMissingPath`, `deepestExistingAncestor`, `navFolder`, `buildNavFolder`, `NavFolders`, `readFolderEntries`, `folderFileEntries`, `emptyFolderFiles`, `FolderFiles`.
  Delete all `13` superseded `TD-286` / `TD-287` rows from `docs/architecture/coding-standards.md` (`### Limit exceptions` lines `112-124`; leave active `TD-279` rows untouched).

- **REQ-F-004 (Shared `file_scope_policy.go` Preflight & Canonical Containment, Note `8562` — `CONTRACT-F02-003`):**
  Move `resolveCanonicalRoot(projectRoot, op string) (string, string, error)` into `internal/services/file_scope_policy.go` and add:
  - `type fileScopeMode int` (`fileScopeRead`, `fileScopeWrite`).
  - `checkPreflightScope(absRoot, rootCanon, absPath string, mode fileScopeMode, denied []string) error`: cleans `absPath`, selects `baseRoot` via the **two-branch `switch`** (`case isContained(absRoot, cleanAbs)` / `case isContained(rootCanon, cleanAbs)` / `default: return &SecurityError{Path: cleanAbs}` — never Boolean `&&`, which breaks symlinked `projectRoot`s!), computes `cleanRel`, and validates via `validateReadFileScope` or `validateEditFileScope`.
  - `verifyCanonicalScope(rootCanon, targetCanon string, mode fileScopeMode, denied []string) (string, error)`: enforces `isContained(rootCanon, targetCanon)` after `EvalSymlinks`, computes `relFromRoot`, and validates via `validateReadFileScope` or `validateEditFileScope`.
  Update `viewer_file_scope.go` (`resolveReadTarget`, `listScopedFolderFiles`; deleting `checkPreflightReadScope`, `checkFolderPreflightScope`, `verifyCanonicalReadScope`) and `edit_service.go` (`resolveWriteTarget`; removing the `absRoot`-only pre-check at `:70-72` and deleting `checkPreflightEditScope`, `verifyCanonicalEditScope`) to delegate exclusively to `file_scope_policy.go`.

  **Closed `fileScopeMode` Decision Table (`state-space-coverage.md`):**

  | Mode | Regular / Symlinked Root | Target Case | Preflight Check | Canonical Check | Result |
  |---|---|---|---|---|---|
  | `fileScopeRead` | Regular or symlinked (`absRoot != rootCanon`) | Allowed doc (`.md`, `.yaml`) or non-doc (`.go`, `.json`) | Contained in `absRoot` or `rootCanon`; not denied | Contained in `rootCanon`; not denied | Allow |
  | `fileScopeRead` | Regular or symlinked | Denied segment/suffix/`.env*`/`auth_token_file` | Rejected if lexical match | Rejected if symlink resolves to denied path | `*SecurityError` |
  | `fileScopeRead` | Regular or symlinked | Lexical `../` or symlink escape outside `rootCanon` | Rejected if outside both `absRoot` and `rootCanon` | Rejected if outside `rootCanon` | `*SecurityError` |
  | `fileScopeWrite` | Regular or symlinked (`absRoot != rootCanon`) | Allowed doc extension (`.md`, `.markdown`, `.yaml`, `.yml`, `.txt`, `.mmd`) | Contained in `absRoot` or `rootCanon`; not denied; allowed ext | Contained in `rootCanon`; not denied; allowed ext | Allow |
  | `fileScopeWrite` | Regular or symlinked | Non-doc extension (`.go`, `.json`, extensionless) | Rejected by `isAllowedWriteExtension` | Rejected if symlink targets non-doc ext | `*SecurityError` |
  | `fileScopeWrite` | Regular or symlinked | Denied path or lexical/symlink escape | Rejected | Rejected | `*SecurityError` |
  | Invalid / unknown mode | Any | Any | Fail closed (treat unknown mode as denied) | Fail closed (return `*SecurityError`) | `*SecurityError` |

- **REQ-F-005 (`I-01` Consumption, `I-03` & `X-18` Production, `X-15` Dual-Backend Consumer Closure, `X-16`/`X-17` Validation):**
  Preserve `X-16` (`tests/contracts/e43_f02_analytics_test.go`) and `X-17` (`tests/contracts/e43_interactions_test.go` `FeatureTasks()`) unchanged. Add `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams` in `tests/contracts/e44_interactions_test.go`. Add dual-backend `X-15` service-consumer contract tests in `tests/contracts/e44_f02_x15_consumer_test.go` (pure-Go SQLite) and `tests/contracts/e44_f02_x15_sqld_test.go` (`sqld 0.24.32`, `0` skips) exercising `cli.GetSprintService()` and `viewerserver.WireServicesWithConfig()` external-dependency readiness (where `testDefaultExternalTaskLookupFromDB == nil`), `ViewerService.Hierarchy`/`History`/`FeatureTasks` over Schema `v37` `entity_history`, and `EditService`/`ViewerService` shared `file_scope_policy.go` containment (`X-18`).

### Non-Functional Requirements

- **NFR-001 (Code limits & lint):** Every decomposed `sprint_*.go` (11 files) and `viewer_*.go` (9 files) file plus `file_scope_policy.go`, `viewer_file_scope.go`, `edit_service.go`, and new `*_test.go` files are `<= 450` LOC, `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, and `0` `//nolint` directives.
- **NFR-002 (Legacy test file preservation):** Zero edits to `internal/services/sprint_service_test.go` or `internal/services/viewer_service_test.go`.
- **NFR-003 (Test isolation & dual-backend safety):** Unit tests pass with unreachable Turso env (`SHARK_DB_BACKEND=turso SHARK_DB_URL=libsql://invalid.invalid`); `X-15` tests pass on isolated SQLite and `sqld 0.24.32` with `0` skips.

### Acceptance Criteria

- **AC-01 (`REQ-F-001`):** Exact 11 `sprint_*.go` files exist, each `<= 450` LOC, `0` `//nolint` directives, `make lint` reports `0` issues; `tests/contracts/e19_f10_interactions_test.go` passes against `sprint_*.go`.
- **AC-02 (`REQ-F-002`):** `0` `repository.NewTaskRepository` / `TaskRepository` references exist in **non-test** `internal/services/sprint_*.go` files; `GetSprintService()` and `wireViewer()` inject `SprintExternalTaskLookupRepo`; `tests/contracts/` verifies `GetSprintReadiness` and `PlanSprint` external-dep credit with `testDefaultExternalTaskLookupFromDB == nil`.
- **AC-03 (`REQ-F-003`):** Exact 9 `viewer_*.go` files exist, each `<= 450` LOC, `0` `//nolint` directives, `make lint` reports `0` issues; all 13 superseded `TD-286`/`TD-287` rows are deleted from `docs/architecture/coding-standards.md`.
- **AC-04 (`REQ-F-004`):** `viewer_file_scope.go` and `edit_service.go` delegate exclusively to `file_scope_policy.go` (`resolveCanonicalRoot`, `checkPreflightScope`, `verifyCanonicalScope`); symlinked-root reads, folder browse, writes, write-only extensions, denied paths, and escapes all match the closed table.
- **AC-05 (`REQ-F-005`):** `I-03`, `X-15` (SQLite + `sqld 0.24.32`, `0` skips), `X-18` producer checks, `X-16`, and `X-17` all pass with zero regressions; `sprint_service_test.go` and `viewer_service_test.go` have zero diff vs `3302001535d17587aa2e61d979e717f7fdfca4e2`.

### Out of Scope

- `SprintService.resolveEntityTypeAndID` `TD-###` / `I-YYYY-MM-DD-##` behavior change (`E44-F03`).
- Hardcoded workflow status unification across the 14 service files (`E44-F03`).
- Viewer SPA modularization and strict CSP (`E45`).

## Architecture

### Internal Contracts

- **`CONTRACT-F02-001` (`internal/services/sprint_service.go`):** `SprintExternalTaskLookupRepo`, `(*SprintService).SetExternalTaskLookupRepo(repo SprintExternalTaskLookupRepo)`. Contract test: `internal/services/sprint_external_lookup_test.go#TestSprintService_ExternalTaskLookupRepoInjection`.
- **`CONTRACT-F02-002` (`internal/services/viewer_*.go`):** Preserved `ViewerService` public API decomposed into 9 `<= 450`-LOC files with `0` `//nolint`. Contract test: `internal/services/viewer_decomposition_test.go#TestViewerAndSprintDecompositionInvariants`.
- **`CONTRACT-F02-003` (`internal/services/file_scope_policy.go`):** `fileScopeMode`, `resolveCanonicalRoot`, `checkPreflightScope`, `verifyCanonicalScope`. Contract test: `internal/services/file_scope_unified_test.go#TestFileScopeUnified_DecisionTable`.

### File Modification & Creation Inventory

- **Modify:** `internal/services/sprint_service.go`, `internal/services/viewer_service.go`, `internal/services/viewer_file_scope.go`, `internal/services/edit_service.go`, `internal/services/file_scope_policy.go`, `internal/services/interface_checks.go`, `internal/cli/services_domain_accessors.go`, `internal/viewer/server/wire_helpers.go`, `docs/architecture/coding-standards.md`, `tests/contracts/e19_f10_interactions_test.go`, `tests/contracts/e44_interactions_test.go`.
- **Create:** `internal/services/sprint_crud.go`, `sprint_assignment.go`, `sprint_backlog.go`, `sprint_workflow.go`, `sprint_selection.go`, `sprint_reorder.go`, `sprint_bulk_add.go`, `sprint_goal_review.go`, `sprint_capacity.go`, `sprint_readiness.go`, `viewer_types.go`, `viewer_core.go`, `viewer_sprint.go`, `viewer_summary.go`, `viewer_hierarchy.go`, `viewer_hierarchy_filter.go`, `viewer_entity_reads.go`, `viewer_browse.go`, `sprint_external_lookup_test.go`, `viewer_decomposition_test.go`, `file_scope_unified_test.go`, `tests/contracts/e44_f02_x15_consumer_test.go`, `tests/contracts/e44_f02_x15_sqld_test.go`.

### Integration & Decisions

Follows `architecture.md` ADR-004 and §3.2, with these refined unexported helper signatures and file placements matching existing code: `checkPreflightScope(absRoot, rootCanon, absPath string, mode fileScopeMode, denied []string) error` (accepts `absPath` + `denied` rather than `relPath`), `verifyCanonicalScope(rootCanon, targetCanon string, mode fileScopeMode, denied []string) (string, error)` (returns `(relFromRoot, error)`), and exact `<= 450`-LOC file balancing moving `PlanSprint` helpers to `sprint_capacity.go`, external-dep lookup + `CountNullSprintOrder` to `sprint_reorder.go`, `ArchiveSprint` to `sprint_goal_review.go`, and `RecentActivity`/`WorkflowMeta` to `viewer_core.go` (plus headroom rules in `REQ-F-001` / `REQ-F-003`). No unresolved material `Q###` questions remain.

## Cross-feature interactions

- **Consumes**: `I-01` (`live`) — typed `*cli.ExitError`, `atomic.Pointer[T]` singletons, and `WireServicesWithConfig` wiring from `E44-F01`; shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring`.
- **Produces**: `I-03` (`live`) — decomposed `sprint_*.go` (`<= 450` LOC, `SprintExternalTaskLookupRepo`, `resolveEntityTypeAndID`, workflow index) and `viewer_*.go` (`<= 450` LOC, shared `file_scope_policy.go`) seams; consumer: `E44-F03`; shape source: `architecture.md#32-in-package-sprintservice-and-viewerservice-decomposition-and-shared-file-scope-policy`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`.

## Cross-epic integrations

- **Consumes**: `X-15` (staged `contract-only`) — Schema `v37`, `entity_history`, `worksession` median fix, and `repoerr` repositories; producer: `E43-F01..F04` (`completed`); consumer activation owners: `E44-F01`, `E44-F02`, `E44-F03`; closure key: `X-15-E44-persistence-consumer-contract-coverage`; contract / shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`; review basis: `E43 integration_review R1`, `E44 architecture.md`/`uat-plan.md`; CX note: not applicable; test coverage: `tests/contracts/e44_f02_x15_consumer_test.go#TestX15_F02_SprintViewerServicesOverV37`, `tests/contracts/e44_f02_x15_sqld_test.go#TestSQLD_X15_F02_SprintViewerOverSQLD`.
- **Produces**: `X-18` (staged `contract-only`) — decomposed `ViewerService`/`SprintService` and shared `file_scope_policy.go` seams for `E45`; producer owners: `E44-F01`, `E44-F02`; consumer: deferred to `E45` decomposition (`E45` `draft`, `0` features, verified live via `shark feature list E45 --json`); closure key: `X-18-E45-viewer-spa-consumer-coverage`; contract / shape source: `E44 architecture.md §3.1, §3.2`; review basis: `E44 architecture.md §3.1–§3.2`, `uat-plan.md UAT-01/UAT-02`; CX note: internal-to-viewer; test coverage: `internal/services/file_scope_unified_test.go#TestFileScopeUnified_DecisionTable`, `tests/contracts/e44_f02_x15_consumer_test.go#TestX15_F02_SprintViewerServicesOverV37`.
- **Validates**: `X-16` (`tests/contracts/e43_f02_analytics_test.go`, `E43 architecture.md §3.3`) and `X-17` (`tests/contracts/e43_interactions_test.go` `FeatureTasks()`, `E43 architecture.md §3.2`) — preserved unchanged.
