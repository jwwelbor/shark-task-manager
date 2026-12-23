---
feature_key: E44-F03
epic_key: E44
title: Parallel Legacy Path Retirement & Workflow Status Unification — Specification
last_updated: 2026-12-23
---

# E44-F03 Specification: Parallel Legacy Path Retirement & Workflow Status Unification

## Upstream Context & Critical-Path Guard

- **Business context & epic goals:** See [epic.md](../epic.md) §1–§2 (#3, #5) and §6 (`UAT-03`, `UAT-05`).
- **System architecture & ADRs:** See [architecture.md](../architecture.md) §1, §2 (ADR-005, ADR-006), and §3.3.
- **Research report & verified inventory:** See [research-report.md](research-report.md) (schema v2, `rigor: complex`).
- **Schema boundary:** **Zero database schema changes, zero new tables, zero new migrations.** `CurrentSchemaVersion` remains `37` (`E43` `X-15`).
- **Product critical-path guard (advisory — missing files do not block):**
  - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
  - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
  - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
  - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Requirements

Incremental over [epic.md](../epic.md) §2 #3/#5, §6 `UAT-03`/`UAT-05`, and [uat-plan.md](../uat-plan.md) `UAT-03`/`UAT-05`.

### Functional Requirements

- **REQ-F-001 (`CompletionTerminalStatus` & Sole `AggregateMutationCoordinator` Parent-Reopen/Transition Path — `CONTRACT-F03-001`):**
  1. Add `internal/workflow/service_completion.go` (~50 LOC; leaving `794`-LOC `internal/workflow/service.go` untouched) implementing:
     - `(*Service).CompletionTerminalStatus() (string, error)`: when `s == nil || s.workflow == nil`, returns `"", &config.NoCandidateError{Selection: "completion terminal"}`; when `s.workflow.HasSteps()` is true (route-based), delegates directly to `s.ArchiveTerminalStatus()` (preserving `*config.AmbiguousSelectionError` and `validateTerminalProgressExclusion` parity); when `!s.workflow.HasSteps()` (legacy `status_flow`, **`O3`**), returns the first status in `s.workflow.SpecialStatuses[config.CompleteStatusKey]` without `meta.ExcludeFromProgress` (declaration order breaks ties among non-excluded terminals, documented in godoc), falling back to `s.ArchiveTerminalStatus()`.
     - `(*Service).IsCompletionTerminalStatus(status string) (bool, error)`: returns `(false, nil)` for empty/whitespace input or `*config.NoCandidateError`; propagates `*config.AmbiguousSelectionError`; otherwise returns `strings.EqualFold(s.NormalizeStatus(status), s.NormalizeStatus(canonical)), nil`.
  2. Move surviving shared types/helpers from `internal/services/cascade_reopen.go` (`EntityHistoryTxRecorder`, `levelWorkflow`, `cascadeLeg`/`cascadeLegFeature`/`cascadeLegEpic`, `cascadeTrigger`, `buildAutoReopenNotes`) into `< 120`-LOC `internal/services/aggregate_reopen_types.go`. Delete `internal/services/cascade_reopen.go` and retire `cascadeParentReopens`, `resolveReopenTarget`, `ParentReopenHistoryQuerier`, `CascadeFeatureRepo`, `CascadeEpicRepo`, `txBeginner`, `levelWorkflowProvider`, `workflowProviderAdapter`, `cascadeDeps`, `SetCascadeDeps` (both `TaskService` and `FeatureService`), `cascadeEnabled`, `cascadeDepsBundle`, `featureCascadeReadAdapter`, `maybeReopenParentFeature`, `legacyMaybeReopenParentFeature`, `legacyTaskReopenTarget`, `maybeReopenParentEpic`, `refreshLegacyTaskTransition`, `recalculateFeatureProgress`, and `refreshLegacyTaskDependents`. Keep `(*TaskService).SetFeatureService(_ *FeatureService)` as a compatibility no-op without an unread struct field. Remove `SetCascadeDeps` wiring from `services_task_accessors.go:86,123,167`, `service_accessors.go:323`, and `wire_helpers.go:166,167`.
  3. Port the `U-05` `if len(terminalSet) > 0` guard into `AggregateMutationCoordinator.resolveReopenTargetTx` (`aggregate_mutation_coordinator.go:180-196`) so empty terminal sets log `slog.Warn` and fall back to aggregation/initial rather than querying `GetLastNonTerminalStatusTx` without `NOT IN`. Decompose `refreshFeature` (`gocyclo=16`) and `RefreshEpicStatus` (`gocyclo=12`) to `gocyclo <= 10`, `funlen <= 50`.
  4. Keep non-tx single-entity mock branches when `s.aggregateCoordinator == nil` so mock-only unit tests keep working; migrate/retire parent-reopen and progress-recalc tests (`cascade_reopen_test.go`, `positional_selection_test.go:51-133`, `task_service_test.go:2409-3084`, `feature_service_test.go:3523-3772`). Both existing preservation tests (`TestDeriveFeatureProgressStatus_Boundaries/other_terminal_feature_is_preserved` and `TestFeatureProgressService_RecalculateAndSetProgress_StatusDerivation/preserves_manual_terminal_archived`) pass unchanged, plus a new custom route-based workflow test with renamed completion status `"shipped"` (`terminal: true, primary: true`) alongside `"cancelled"` (`terminal: true, exclude_from_progress: true`).

  **Closed `CompletionTerminalStatus` / `deriveFeatureProgressStatus` Decision Table:**

  | Workflow Format | Status Case | `CompletionTerminalStatus()` | `IsCompletionTerminalStatus(status)` | `deriveFeatureProgressStatus` at `< 100%` |
  |---|---|---|---|---|
  | Route-based (`steps:`) | Single / `primary: true` `action: archive` terminal (e.g. `"completed"`, `"shipped"`) | Returns canonical status | `true` | Reopens (via history → aggregation → initial) |
  | Route-based (`steps:`) | Other terminal (`"cancelled"`, `exclude_from_progress: true`) | Returns canonical status | `false` | Preserved unchanged |
  | Route-based (`steps:`) | Ambiguous `action: archive` terminals without `primary: true` | `*config.AmbiguousSelectionError` | Propagates error | Propagates error |
  | Legacy `status_flow` | `["_complete_": ["cancelled", "completed"]]` (`cancelled` excluded) | `"completed"` (first non-excluded) | `true` for `"completed"`, `false` for `"cancelled"` | Reopens `"completed"`; preserves `"cancelled"` |
  | Legacy `status_flow` | `["_complete_": ["completed", "archived"]]` (neither excluded) | `"completed"` (declaration order) | `true` for `"completed"`, `false` for `"archived"` | Reopens `"completed"`; preserves `"archived"` |
  | Nil / no `_complete_` | Any | `*config.NoCandidateError` | `(false, nil)` | Preserved unchanged |

- **REQ-F-002 (Set-Oriented `PlanHierarchyService.DescribeDispatchableChildren` & Zero Raw SQL in `internal/taskcreation/` — `CONTRACT-F03-001`):**
  1. Create `internal/services/plan_hierarchy_cascade.go` (leaving `555`-LOC `internal/services/plan_hierarchy_service.go` untouched) holding `CascadeChild`, `CascadeChildrenState`, and `(*PlanHierarchyService).DescribeDispatchableChildren(ctx, parentType, parentKey) (CascadeChildrenState, error)`. Short-circuit `parentType != string(models.EntityTypeEpic) && parentType != string(models.EntityTypeFeature)` to `(CascadeChildrenState{}, nil)` before calling `snapshotReader.ReadDirectChildren`. Ignore `child.Claimed` (preserving `shark run`'s non-claim-filtering dispatch and Question-block semantics); filter only terminal statuses and unsatisfied dependencies. Delete `internal/services/cascade_service.go`, `internal/services/cascade_service_test.go`, and `cli.GetCascadeService()` (`internal/cli/services_domain_accessors.go:169-181`). Switch `internal/cli/commands/run_session_prepare.go:47` to `cli.GetPlanHierarchyService()`. Migrate tests into `internal/services/plan_hierarchy_cascade_test.go` and update `task_dependency_readiness_test.go` / `task_dependency_readiness_db_test.go`.
  2. Eliminate all raw SQL from `internal/taskcreation/`:
     - `creator.go:305-308`: replace `insertTaskHistory` with `EntityHistoryTxCreator.CreateTx` (narrow interface replacing unused `*repository.TaskHistoryRepository` in `NewCreator` arg 6). Wire `repository.NewEntityHistoryRepository(db)` in `internal/cli/services_task_accessors.go:47`, `internal/viewer/server/wire_helpers.go:85` (initializing `d.entityHistoryRepo` in `initRepositories` and dropping unused `d.historyRepo`), and all 5 test files (new mock tests in `internal/taskcreation/creator_history_test.go`; keep `creator_test.go` `<= 500` LOC).
     - `keygen.go:102-109`: add `(*TaskRepository).MaxKeyByPrefixTx(ctx context.Context, tx *sql.Tx, prefix string) (string, error)` in `internal/repository/task/repository_read.go` (`("", nil)` on no rows; `%w: %w` `repoerr.ErrDatabaseFailure` wrapping on DB error). Narrow `NewKeyGenerator` parameters to `keygenTaskRepository` / `keygenFeatureRepository`. Place new unit/error-wrapping tests in `internal/repository/task/max_key_prefix_test.go` (leaving `1,378`-LOC `repository_test.go` untouched).

- **REQ-F-003 (14-File `workflow.Service` Status Unification & `O1`/`O4` Resolution — `CONTRACT-F03-002`):**
  Replace hardcoded workflow status comparisons/assignments across the 14 service files per the table below:

  | # | File | Action | Replacement & Limit Notes |
  |---|---|---|---|
  | 1 | `aggregate_policy.go` | Edit | `IsCompletionTerminalStatus` at `:58,70`; extract helper to drop `gocyclo` from `12` to `<= 10`. |
  | 2 | `bug_service.go` (`644` LOC) | Split | Split into `bug_service.go` + `bug_lifecycle.go` (`<= 400` LOC each); decompose `CreateBug`, `UpdateBug`, `TriageBug`; replace `"triaged"` (`:523,528`) with `resolveBugTriageTarget()`, advancing only from initial or parking status. |
  | 3 | `completion_route.go` | Edit | Replace `models.FeatureStatusCompleted` (`:17`) with `wf.CompletionTerminalStatus()`. |
  | 4 | `display_service.go` | Edit | Replace `specialStatuses` literal (`:301`) with `wfSvc.IsParkingStatus(t) \|\| wfSvc.IsBlockedStatus(t) \|\| wfSvc.GetStatusMetadata(t).ExcludeFromProgress \|\| strings.EqualFold(wfSvc.GetStatusMetadata(t).Phase, "paused")`. |
  | 5 | `epic_analytics_service.go` (`572` LOC) | **0 edits** | Exempt `featureWorkflow == nil` fallbacks only (`:95,101`). Leave file untouched. |
  | 6 | `epic_base_commit.go` | Edit | Wire `epicWf` (from `entitySvc` & `display_service_details.go:47`) and replace `"active"` at **both `:49` and `:158`** with `epicWf.PrimaryAggregationStatus()` (fallback `"active"` on nil / `*config.NoCandidateError`). |
  | 7 | `epic_service_crud.go` | Edit | Resolve completion targets via `CompletionTerminalStatus()` / `IsCompletionTerminalStatus`; extract helper from `CompleteEpic` (`funlen=50, gocyclo=10`). **`O1`:** review-ready satisfaction uses `taskWf.GetStatusesByPhase("review")` with config-absent fallback `[]string{"ready_for_review"}` when empty (preserves `tests/contracts/b115_feature_completion_test.go`). |
  | 8 | `epic_service_helpers.go` | Edit | `:73` → `GetInitialStatusString()`; `:191,198` → `isTaskSatisfiedForComplete` (`O1`); `:228,244,250` → resolved `targets.featureStatus` / `targets.taskStatus` / `targets.epicStatus`. |
  | 9 | `feature_completion_atomic.go` | Edit | `:57,75,76,134` → resolved `targets.featureStatus` / `targets.taskStatus` (compare `task.Status != targets.taskStatus` so `expectedCount` matches `WHERE status <> ?`). |
  | 10 | `feature_service_completion.go` | Edit | `:265,274` → `isTaskSatisfiedForComplete` (`O1`); `:278,294,312,329,350` → resolved targets; extract helpers to drop `CompleteFeature` / `featureCompletionResult` below `gocyclo=10`. |
  | 11 | `feature_service_progress_create.go` | Edit | `:161` → `GetInitialStatusString()`; extract 5-line helper from `CreateFeature` (`gocyclo=10`). |
  | 12 | `resume_service.go` | Edit | Add `SetWorkflowService` (wired in `services_global.go:215`, `wire_helpers.go:232`; keep 5-arg constructor). **`O4` (`:374`):** `IsCompletionTerminalStatus` OR `Phase == "review"` (NOT `IsTerminalStatus`). Decompose `GetEpicResume` (`55/13`) and `GetTaskResume` (`70/22`). |
  | 13 | `sprint_analytics_service.go` | Edit | Fix `isPlanningSprintStatus` fallthrough (`:276-285`); keep `:173,:291` `s.workflowSvc == nil` fallbacks intact. |
  | 14 | `task_query_service.go` | Edit | Add `SetWorkflowService` (auto-wired via `TaskService` and `services_task_accessors.go`; keep 1-arg constructor). `:75` → `taskWf.IsBlockedStatus(...)`; `:79` → `taskWf.CompletionTerminalStatus()`. Decompose `ListTasks` (`60/22`), `SearchByFile` (`gocyclo=12`), `GetTaskDisplayData` (`71/11`). |

- **REQ-F-004 (`KeyService.Parse` Widening, Digit-Leading Slugs, `DetectEntityType` Delegation, 6-Consumer Re-Verification & `ForceClaim` Test — `CONTRACT-F03-003`):**
  1. In `internal/keys/service.go`: add `EntityTypeTechDebt = "tech_debt"`, `EntityTypeIdea = "idea"`, `ParsedKey.{TechDebtNum,IdeaDate,IdeaNum}`, `Parse` branches (reusing `techDebtKeyPattern` and `ideaKeyPattern` from `validation.go` without editing `validation.go`), `Format` cases, and update all 5 slugged regexes (`:89,92,95,98,101`) from `(?:-([A-Z](?:[A-Z0-9-]*[A-Z0-9])?))?$` to `(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$`. Split `Parse` (`gocyclo=12`) into `parseHierarchicalKey` + `parseStandaloneKey` and split `Format` (`gocyclo=11`) to keep both `gocyclo <= 10`, `funlen <= 50`.
  2. Update `tests/contracts/e39_interactions_helpers4_test.go:108,114` (`TestTC012_RegistrationBaselineV1`) from `keys.EntityTypeUnknown` to `keys.EntityTypeTechDebt` (`"TD-001"`) and `keys.EntityTypeIdea` (`"I-2026-01-01-01"`).
  3. **6 shipped consumers & 5 excluded callers (`state-space-coverage.md`):**
     - `commands.DetectEntityType` (`internal/cli/commands/helpers.go:88-151`): 1-line delegation `return string(keys.NewKeyService().DetectEntityType(key))`; delete unused `detectStandaloneEntityType` and `detectSluggedEntityType`. Expand `TestDetectEntityType_ParityWithKeyService` (`internal/cli/commands/e18_dispatch_gaps_test.go`, hoisting table literals out of `TestDispatchInventory_FullStatus` and the parity test so `funlen <= 50` and file `<= 500` LOC) covering all 9 entity types, all 5 digit-leading slug shapes (`E07-2fa-login`, `F01-2fa`, `E07-F01-2fa`, `E07-F01-001-2fa`, `T-E07-F01-001-2fa`), and malformed rejections including **`O4`** (`E07-`, `E07--foo`, `E07-foo-`, `E07-F01-001-`, `E07-F01-001-a--b`, `E07-foo_bar`).
     - `SprintService.resolveEntityTypeAndID` (`internal/services/sprint_assignment.go:67-107`): add `keys.EntityTypeTechDebt: {"tech_debt", repo.GetTechDebtIDByKey}` to `byType`; verify `I-YYYY-MM-DD-##` now emits `"unsupported entity type \"idea\" for sprint assignment"` (tests in new `internal/services/sprint_assignment_test.go`; never touch `sprint_service_test.go`).
     - `sprint_admission_service.isStandaloneAdmissionEntityKey` (`internal/services/sprint_admission_service.go:220-226`): switch on `EntityTypeBug`, `EntityTypeChange`, `EntityTypeTechDebt` returning `true`, `default: false` (excluding `I-YYYY-MM-DD-##`; test in `sprint_admission_service_test.go`).
     - `keys.ClassifyQuestionLinkTarget` (`internal/keys/link_target.go:16-37`): unchanged behavior (`TD-###` allowed, `I-YYYY-MM-DD-##` rejected); add `internal/keys/link_target_test.go`.
     - `gateresult.Validate` / `ValidateRole` (`internal/gateresult/{gateresult,role}.go`): normalization only; add `TD-###` & `I-YYYY-MM-DD-##` test in `internal/gateresult/gateresult_test.go` (do not touch `role.go` / `role_test.go`).
     - `gatepersist.kickbackEntityType` (`internal/gatepersist/kickback.go:59-70`): explicitly reject `entityType == models.EntityTypeIdea` (because `models.ValidEntityTypes[models.EntityTypeIdea] == true`), allow `models.EntityTypeTechDebt`; add separate `TestValidateKickbacks_TechDebtAllowedAndIdeaRejected` in `internal/gatepersist/kickback_test.go`.
     - **5 excluded callers (verified unchanged):** `commands.ParseScope` (`internal/cli/commands/helpers_scope.go:231`), `template.keyParser` (`internal/config/template/helpers.go:18`), `viewer.Handler` (`internal/api/viewer/handler.go:515`), `viewer.MutationHandler` (`internal/api/viewer/mutation_handler.go:486`), `viewer.MutationService` (`internal/api/viewer/mutation_service.go:254`).
  4. Add `BEFORE INSERT RAISE(IGNORE)` trigger test in `internal/repository/claim/claim_repository_test.go` (`467` → `~485` LOC `<= 500`) verifying `ForceClaim` returns wrapped `sql.ErrNoRows` (note `8570`).

- **REQ-F-005 (`I-01`/`I-03` Consumption, `I-04` Production & Dual-Backend `X-15` Consumer Contract Closure):**
  Add `TestTC_I04_WidenedKeysGatepersistAndPlanHierarchyCascade` in `tests/contracts/e44_interactions_test.go`, plus `tests/contracts/e44_f03_x15_consumer_test.go` (pure-Go SQLite) and `tests/contracts/e44_f03_x15_sqld_test.go` (`//go:build sqld`, `0` skips) exercising `taskcreation.Creator` (`EntityHistoryRepository.CreateTx` + `TaskRepository.MaxKeyByPrefixTx`) and `AggregateMutationCoordinator` / `PlanHierarchyService.DescribeDispatchableChildren` over Schema `v37` `entity_history` and `repoerr`. Also replace duplicate `e44F02BindCLIToProjectRoot` in `tests/contracts/e44_f02_x15_sqld_test.go` with `e43F02ResetCLIAtDir` (opportunistic `R2-05` cleanup).

### Non-Functional Requirements

- **NFR-001 (Code limits & lint):** All new/split Go files are `<= 450` LOC; all touched Go files satisfy `make check-file-length` (`<= 500` LOC or net-shrinking legacy test files), `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, and `0` new `//nolint` directives.
- **NFR-002 (Untouched oversized / pre-existing-violation files):** Zero edits to `internal/services/sprint_service_test.go`, `internal/services/viewer_service_test.go`, `internal/workflow/service.go`, `internal/services/plan_hierarchy_service.go`, `internal/services/plan_hierarchy_service_test.go`, `internal/services/epic_analytics_service.go`, `internal/keys/validation.go`, `internal/keys/service_test.go`, `internal/repository/task/repository_test.go`, `internal/gateresult/role.go`, or `internal/gateresult/role_test.go`.
- **NFR-003 (Test isolation & dual-backend safety):** Unit tests pass with unreachable Turso URL (`SHARK_DB_BACKEND=turso SHARK_DB_URL=libsql://invalid.invalid`); `X-15` tests pass on isolated SQLite and `sqld 0.24.32` with `0` skips.

### Acceptance Criteria

- **AC-01 (`REQ-F-001`):** `cascadeParentReopens`, `legacyMaybeReopenParentFeature`, `refreshLegacyTaskTransition`, `refreshLegacyTaskDependents`, `SetCascadeDeps`, and `cascade_reopen.go` no longer exist; `resolveReopenTargetTx` enforces `len(terminalSet) > 0`; `CompletionTerminalStatus` / `IsCompletionTerminalStatus` satisfy the closed decision table (`O3` legacy `_complete_` rule); both existing preservation tests plus the custom `"shipped"`/`"cancelled"` test pass.
- **AC-02 (`REQ-F-002`):** `CascadeService` and `cli.GetCascadeService()` no longer exist; `PlanHierarchyService.DescribeDispatchableChildren` passes leaf, non-claim-filtering, and dependency tests; static scan finds `0` raw SQL statements in production `internal/taskcreation/*.go`; `MaxKeyByPrefixTx` wraps DB failures with `repoerr.ErrDatabaseFailure`.
- **AC-03 (`REQ-F-003`):** All 14 service files satisfy the table above (`epic_analytics_service.go` untouched; `bug_service.go` split into `<= 400`-LOC files); `O1` (`GetStatusesByPhase("review")` + empty-phase `"ready_for_review"` fallback preserving `b115_feature_completion_test.go`) and `O4` (`resume_service.go:374` `IsCompletionTerminalStatus`) pass custom-workflow tests; `make lint` reports `0` issues.
- **AC-04 (`REQ-F-004`):** `KeyService.Parse`/`Format` pass all 9 entity types, 5 digit-leading slug shapes, and malformed rejections (`O4`); `commands.DetectEntityType` delegates in 1 line; all 6 shipped consumers (incl. `gatepersist` rejecting `idea`, `sprint_assignment` `"idea"` error text) and `TestTC012_RegistrationBaselineV1` pass; `ForceClaim` `RAISE(IGNORE)` trigger test passes in `claim_repository_test.go`.
- **AC-05 (`REQ-F-005`):** `I-04`, `X-15` (`E44-F03` SQLite + `sqld 0.24.32`, `0` skips), `make lint`, and `make check-file-length` pass; all NFR-002 files remain untouched.

### Out of Scope

- `internal/sharkdata/` split, `internal/envelopeguards`, `DispatchPreflighter.Preflight(DispatchInput)`, and `outcome_routing.go` deprecation (`E44-F04`).
- Viewer SPA modularization and strict CSP (`E45`).

## Architecture

### Internal Contracts

- **`CONTRACT-F03-001` (`internal/workflow/service_completion.go`, `internal/services/aggregate_reopen_types.go`, `internal/services/plan_hierarchy_cascade.go`, `internal/taskcreation/`):** `CompletionTerminalStatus` / `IsCompletionTerminalStatus`, sole `AggregateMutationCoordinator` reopen/transition path, `PlanHierarchyService.DescribeDispatchableChildren`, `EntityHistoryTxCreator`, and `TaskRepository.MaxKeyByPrefixTx`. Contract tests: `internal/workflow/service_completion_test.go#TestCompletionTerminalStatus_DecisionTable`, `internal/services/plan_hierarchy_cascade_test.go#TestPlanHierarchyService_DescribeDispatchableChildren`, `internal/taskcreation/creator_history_test.go#TestCreator_UsesEntityHistoryCreateTx`, `internal/repository/task/max_key_prefix_test.go#TestTaskRepository_MaxKeyByPrefixTx`.
- **`CONTRACT-F03-002` (`14` workflow-driven service files):** Workflow-driven completion, phase, initial, blocked, triage, and aggregation status queries (`O1`, `O4`). Contract test: `internal/services/workflow_status_unification_test.go#TestWorkflowStatusUnification_CustomWorkflows`.
- **`CONTRACT-F03-003` (`internal/keys/service.go`, `internal/cli/commands/helpers.go`, `internal/gatepersist/kickback.go`):** Widened `KeyService.Parse`/`Format` (`TD-###`, `I-YYYY-MM-DD-##`, digit-leading slugs), `commands.DetectEntityType` delegation, 6-consumer re-verification, and `ForceClaim` guard test. Contract tests: `internal/keys/service_widening_test.go#TestKeyService_WidenedTypesAndDigitLeadingSlugs`, `internal/cli/commands/e18_dispatch_gaps_test.go#TestDetectEntityType_ParityWithKeyService`, `internal/repository/claim/claim_repository_test.go#TestForceClaim_SuppressedInsertReturnsErrNoRows`.

### File Modification, Creation & Deletion Inventory

- **Delete:** `internal/services/cascade_reopen.go`, `internal/services/cascade_reopen_test.go`, `internal/services/cascade_service.go`, `internal/services/cascade_service_test.go`.
- **Create:** `internal/workflow/service_completion.go`, `internal/workflow/service_completion_test.go`, `internal/services/aggregate_reopen_types.go`, `internal/services/plan_hierarchy_cascade.go`, `internal/services/plan_hierarchy_cascade_test.go`, `internal/services/bug_lifecycle.go`, `internal/services/workflow_status_unification_test.go`, `internal/services/sprint_assignment_test.go`, `internal/taskcreation/creator_history_test.go`, `internal/repository/task/max_key_prefix_test.go`, `internal/keys/service_widening_test.go`, `internal/keys/link_target_test.go`, `tests/contracts/e44_f03_x15_consumer_test.go`, `tests/contracts/e44_f03_x15_sqld_test.go`.
- **Modify:** `internal/services/{aggregate_mutation_coordinator,aggregate_policy,bug_service,completion_route,display_service,display_service_details,epic_base_commit,epic_service_crud,epic_service_helpers,feature_completion_atomic,feature_service,feature_service_completion,feature_service_display,feature_service_progress_create,feature_service_transition,resume_service,sprint_admission_service,sprint_analytics_service,sprint_assignment,task_dependency_aggregate,task_query_service,task_service,task_service_mutation,task_service_transition}.go`, `internal/services/{positional_selection_test,task_dependency_readiness_test,task_dependency_readiness_db_test,task_service_test,feature_service_test,sprint_admission_service_test}.go`, `internal/taskcreation/{creator,keygen}.go`, `internal/taskcreation/{creator_test,creator_commit_test,creator_file_helpers_test,integration_test}.go`, `internal/repository/task/repository_read.go`, `internal/repository/claim/claim_repository_test.go`, `internal/keys/service.go`, `internal/gateresult/gateresult_test.go`, `internal/gatepersist/{kickback,kickback_test}.go`, `internal/cli/{service_accessors,services_domain_accessors,services_global,services_task_accessors}.go`, `internal/cli/commands/{helpers,run_session_prepare,e18_dispatch_gaps_test}.go`, `internal/viewer/server/wire_helpers.go`, `tests/contracts/{e39_interactions_helpers4_test,e44_interactions_test,e44_f02_x15_sqld_test}.go`.

### Integration & Decisions

Follows `architecture.md` ADR-005, ADR-006, and §3.3, incorporating `O1` (review-phase fallback `"ready_for_review"` when `GetStatusesByPhase("review")` is empty to preserve `b115_feature_completion_test.go`), `O3` (legacy `status_flow` first non-excluded `_complete_` entry), `O4` (`IsCompletionTerminalStatus` in `resume_service.go:374` and malformed key list in `TestDetectEntityType_ParityWithKeyService`), and the `NFR-002` untouched-file guards. No unresolved material `Q###` questions remain.

## Cross-feature interactions

- **Consumes**: `I-01` (`live`) — typed `*cli.ExitError`, `atomic.Pointer[T]` singletons, `WireServicesWithConfig`, and unchanged `commands.DetectEntityType` seam from `E44-F01`; shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring`.
- **Consumes**: `I-03` (`live`) — decomposed `sprint_*.go` (`resolveEntityTypeAndID`, workflow index) and `viewer_*.go` seams from `E44-F02`; shape source: `architecture.md#32-in-package-sprintservice-and-viewerservice-decomposition-and-shared-file-scope-policy`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`.
- **Produces**: `I-04` (`live`) — widened `KeyService.Parse`/`DetectEntityType` (digit-leading slugs, `commands.DetectEntityType` delegation, `gatepersist.kickbackEntityType` rejecting `EntityTypeIdea`) and `PlanHierarchyService.DescribeDispatchableChildren` replacing `CascadeService` in `shark run`; consumer: `E44-F04`; shape source: `architecture.md#33-consolidated-aggregate-transitions-set-oriented-cascade-hierarchy-and-workflow-status-queries`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I04_WidenedKeysGatepersistAndPlanHierarchyCascade`.

## Cross-epic integrations

- **Consumes**: `X-15` (staged `contract-only`) — Schema `v37`, `entity_history`, `EntityHistoryRepository.CreateTx`, and `repoerr` repositories; producer: `E43-F01..F04` (`completed`, verified live in Shark); consumer activation owners: `E44-F01` (`completed`), `E44-F02` (`completed`), `E44-F03` (`assessment`); closure key: `X-15-E44-persistence-consumer-contract-coverage`; contract / shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`; review basis: `E43 integration_review R1`, `E44 architecture.md`/`uat-plan.md`; CX note: not applicable; test coverage: `tests/contracts/e44_f03_x15_consumer_test.go#TestX15_F03_TaskCreationAndAggregateOverV37`, `tests/contracts/e44_f03_x15_sqld_test.go#TestSQLD_X15_F03_TaskCreationAndAggregateOverSQLD`.
