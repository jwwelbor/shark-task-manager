---
feature_key: E44-F02
epic_key: E44
title: SprintService & ViewerService Decomposition — Test Plan
last_updated: 2026-12-23
---

# E44-F02 Test Plan: SprintService & ViewerService Decomposition

## 1. AC Test Matrix

Technique for `REQ-F-004` (`AC-04`): **decision-table** (`state-space-coverage.md`), covering `fileScopeMode` (`fileScopeRead`, `fileScopeWrite`, invalid mode) × `{regular root, symlinked root}` × `{allowed doc, allowed non-doc, denied path, lexical ../ escape, symlink escape}`.

| TC ID | AC / REQ | Technique | Test Case Description | Input / Setup | Expected Outcome & Edge Cases |
|---|---|---|---|---|---|
| TC-F02-001 | AC-01 / REQ-F-001 | Static AST/file | Exact 11 `sprint_*.go` files exist, each `<= 450` LOC, `0` `//nolint`, `funlen <= 50`, `gocyclo <= 10` | Walk the 11 files in `internal/services/` + `make lint` | Every file `<= 450` LOC; `0` `//nolint` directives; `0` lint issues |
| TC-F02-002 | AC-01 / REQ-F-001 | Unit | Decomposed `SprintService` behaviors (`AddEntityToSprint`, `buildOrderedView`, `ReorderAssignment`, `BulkAddToSprint`, `CloseSprintWithCarryover`) match existing tests | Existing `sprint_service_test.go` (untouched), `sprint_close_test.go`, `sprint_atomic_tx_test.go`, `positional_selection_test.go`, `sprint_decoupling_test.go` | All pass unchanged with `-race` |
| TC-F02-003 | AC-01 / REQ-F-001 | Static contract | `E19-F10` shared admission markers remain intact across `sprint_*.go` | `tests/contracts/e19_f10_interactions_test.go` globbing non-test `sprint_*.go` | All 11 `E19-F10` markers found |
| TC-F02-004 | AC-02 / REQ-F-002 | Static + Unit | Zero `TaskRepository` / `NewTaskRepository` in **non-test** `internal/services/sprint_*.go`; `SetExternalTaskLookupRepo` mock injection works with `s.db == nil` and explicit `nil` disables lookup | AST/text scan (excluding `*_test.go`) + `sprint_external_lookup_test.go` with mock repo (`s.db == nil`), chunking `> 500` keys, lookup error propagation, and `SetExternalTaskLookupRepo(nil)` | Count == `0`; mock satisfies external dep credit, propagates errors, chunks batches, and `nil` skips lookup |
| TC-F02-005 | AC-03 / REQ-F-003 | Static AST/file | Exact 9 `viewer_*.go` files exist, each `<= 450` LOC, `0` `//nolint`, `13` superseded `TD-286`/`TD-287` rows deleted from `coding-standards.md` | `viewer_decomposition_test.go` + `make lint` | Every file `<= 450` LOC; `0` `//nolint`; `coding-standards.md` has `0` `TD-286`/`TD-287` rows |
| TC-F02-006 | AC-03 / REQ-F-003 | Unit | Decomposed `ViewerService` behaviors (`Hierarchy`, `applyTagsToHierarchy`, `pruneHierarchy`, `resolveEntityID`, `resolveFilePath`, `FeatureTasks`) match existing tests | Existing `viewer_service_test.go` (untouched) + targeted helper tests in `viewer_decomposition_test.go` | All pass unchanged with `-race` |
| TC-F02-007 | AC-04 / REQ-F-004 | Decision table | Unified `file_scope_policy.go` (`checkPreflightScope`, `verifyCanonicalScope`) covers `fileScopeRead`, `fileScopeWrite`, invalid mode across regular and symlinked `projectRoot` | `file_scope_unified_test.go`: symlinked root dir (`linkRoot -> realRoot`), allowed `.md`/`.yaml`, `.go`/`.json`, `.env`/`.git`/configured `auth_token_file`, `../` traversal, symlink escape outside `rootCanon`, invalid `fileScopeMode(99)` | Read allows doc & non-doc; write allows doc ext only; denied & escape paths return `*SecurityError` on both regular & symlinked roots; invalid mode fails closed with `*SecurityError` |
| TC-F02-008 | AC-04 / REQ-F-004 | Static + Integration | `viewer_file_scope.go` and `edit_service.go` have no duplicate `checkPreflight*` / `verifyCanonical*` helpers | Static check + `internal/api/viewer/file_scope_test.go` + `internal/services/edit_service_test.go` + `internal/services/file_scope_policy_test.go` | All pass unchanged; `viewer_file_scope.go` & `edit_service.go` delegate solely to `file_scope_policy.go` |
| TC-F02-009 | AC-05 / REQ-F-005 | Contract (SQLite + `sqld`) | `I-03`, `X-15` (pure-Go SQLite + `sqld 0.24.32`, `0` skips), and `X-18` producer seams work with `testDefaultExternalTaskLookupFromDB == nil` | `tests/contracts/e44_interactions_test.go#TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`, `e44_f02_x15_consumer_test.go`, `e44_f02_x15_sqld_test.go` | `cli.GetSprintService()` & `viewerserver.WireServicesWithConfig()` credit completed external deps in `GetSprintReadiness` & `PlanSprint`; `ViewerService` reads v37 `entity_history`; `EditService`/`ViewerService` enforce shared file scope |
| TC-F02-010 | AC-05 / REQ-F-005 | Contract | Preserved `X-16` & `X-17` + zero diff in legacy test files | `tests/contracts/e43_f02_analytics_test.go`, `tests/contracts/e43_interactions_test.go`, `git diff --name-only 3302001535d17587aa2e61d979e717f7fdfca4e2..HEAD` | `X-16` & `X-17` pass unchanged; `sprint_service_test.go` and `viewer_service_test.go` untouched |

## 2. Caller-Path Contracts

| TC ID | Production Entrypoint | Lowest Allowed Mock Seam | Forbidden Mocks | Counter-Factual |
|---|---|---|---|---|
| TC-F02-001, TC-F02-005 | Static AST/file-length scanner (`viewer_decomposition_test.go`) | Justification: structural file-length/nolint/import invariants have no runtime seam | Skipping any `sprint_*.go` or `viewer_*.go` file | Catches oversized split files, retained `//nolint`, or `NewTaskRepository` leak |
| TC-F02-004 | `SprintService.GetSprintReadiness` / `PlanSprint` | `SprintExternalTaskLookupRepo` mock (`s.db == nil`) | Setting `s.db` in mock unit tests (hides fallback dependence) | Catches coupling back to `s.db` or swallowed lookup errors |
| TC-F02-007, TC-F02-008 | `ViewerService.FileByPath`, `ViewerService.FolderFiles`, `EditService.WriteFile` | Real temp filesystem + symlinked `projectRoot` | Calling `validateReadFileScope` / `validateEditFileScope` only without preflight/canonical path resolution | Catches symlinked-root Boolean-`&&` rejection bugs and `edit_service.go` missing `rootCanon` parity |
| TC-F02-009 | `cli.GetSprintService()`, `viewerserver.WireServicesWithConfig()` (`package contracts`) | Real SQLite (`:memory:`/temp) & `sqld 0.24.32` (`testDefaultExternalTaskLookupFromDB == nil`) | Running only inside `package services` where `init()` sets test fallback | Catches missing `SetExternalTaskLookupRepo` wiring in CLI or Viewer production roots |
| TC-F02-010 | `tests/contracts/e43_f02_analytics_test.go`, `tests/contracts/e43_interactions_test.go` | Existing contract harness | Modifying `X-16`/`X-17` assertions | Catches accidental regressions in analytics or `FeatureTasks()` relationship loading |

## 3. Integration Scenarios

- **Cross-feature `I-03` (`E44-F02` → `E44-F03`):** `tests/contracts/e44_interactions_test.go#TestTC_I03_DecomposedSprintViewerAndFileScopeSeams` verifies decomposed `SprintService` / `ViewerService` and shared `file_scope_policy.go` seams across CLI and Viewer wiring.
- **Epic UAT traceability:** `TC-F02-001`–`TC-F02-008` satisfy `uat-plan.md` `UAT-02`; `TC-F02-009`–`TC-F02-010` satisfy `UAT-05` (`X-15` service consumer slice, `X-18` producer readiness, `X-16`/`X-17`).

## 4. Test Infrastructure

- Reuse `internal/test/testdb.go`, existing `internal/services/*_test.go` fixtures (`newTestDB`, `testWorkflowSvc`, `buildNoopEntityRelSvc`, `writeTestFile`), `internal/api/viewer/file_scope_test.go`, and `tests/contracts/` `sqld 0.24.32` harness (`startContractSQLD`, `writeSQLDSharkConfig`).
- New focused test files (`<= 450` LOC each): `internal/services/sprint_external_lookup_test.go`, `internal/services/viewer_decomposition_test.go`, `internal/services/file_scope_unified_test.go`, `tests/contracts/e44_f02_x15_consumer_test.go`, `tests/contracts/e44_f02_x15_sqld_test.go`.

## 5. Cross-feature contract tests (I-##)

- **`I-01` (`Consumes`, `live`, producer: `E44-F01`):** `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring` — already passing from `E44-F01`.
- **`I-03` (`Produces`, `live`, consumer: `E44-F03`):** `tests/contracts/e44_interactions_test.go#TestTC_I03_DecomposedSprintViewerAndFileScopeSeams` — shape source: `architecture.md#32-in-package-sprintservice-and-viewerservice-decomposition-and-shared-file-scope-policy`.
- **Internal contracts:** `CONTRACT-F02-001` → `sprint_external_lookup_test.go#TestSprintService_ExternalTaskLookupRepoInjection`; `CONTRACT-F02-002` → `viewer_decomposition_test.go#TestViewerAndSprintDecompositionInvariants`; `CONTRACT-F02-003` → `file_scope_unified_test.go#TestFileScopeUnified_DecisionTable`.

## 6. Cross-epic integration tests (X-##)

- **`X-15` (`Consumes`, staged `contract-only`, counterpart status: `E43` `completed` read live in Shark, activation owners: `E44-F01`, `E44-F02`, `E44-F03`, closure key: `X-15-E44-persistence-consumer-contract-coverage`, review_basis: `E43 integration_review R1`, `E44 architecture.md`/`uat-plan.md`):**
  - `tests/contracts/e44_f02_x15_consumer_test.go#TestX15_F02_SprintViewerServicesOverV37` (pure-Go SQLite)
  - `tests/contracts/e44_f02_x15_sqld_test.go#TestSQLD_X15_F02_SprintViewerOverSQLD` (`sqld 0.24.32`, `0` skips)
- **`X-18` (`Produces`, staged `contract-only`, consumer: deferred to `E45` decomposition, counterpart status: `E45` `draft` with `0` features read live in Shark, closure key: `X-18-E45-viewer-spa-consumer-coverage`, review_basis: `E44 architecture.md §3.1–§3.2`, `uat-plan.md UAT-01/UAT-02`):**
  - `internal/services/file_scope_unified_test.go#TestFileScopeUnified_DecisionTable`
  - `tests/contracts/e44_f02_x15_consumer_test.go#TestX15_F02_SprintViewerServicesOverV37`
- **`X-16` & `X-17` (`Validates`, `covered`):** `tests/contracts/e43_f02_analytics_test.go` and `tests/contracts/e43_interactions_test.go` run unchanged.
