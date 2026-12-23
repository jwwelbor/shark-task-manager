---
feature_key: E44-F03
epic_key: E44
title: Parallel Legacy Path Retirement & Workflow Status Unification — Test Plan
last_updated: 2026-12-23
---

# E44-F03 Test Plan: Parallel Legacy Path Retirement & Workflow Status Unification

## 1. AC Test Matrix

Techniques (`state-space-coverage.md`):
- **Decision table** for `REQ-F-001` (`AC-01`): `CompletionTerminalStatus` / `IsCompletionTerminalStatus` × `{route-based, legacy status_flow, nil/empty}` × `{canonical completion, excluded terminal, other non-excluded terminal, ambiguous}`.
- **State-space / consumer matrix** for `REQ-F-004` (`AC-04`): `KeyService.Parse`/`Format` × `{9 entity types, 5 digit-leading slug shapes, malformed hyphens/underscores}` × `{6 shipped consumers}`.

| TC ID | AC / REQ | Technique | Test Case Description | Input / Setup | Expected Outcome & Edge Cases |
|---|---|---|---|---|---|
| TC-F03-001 | AC-01 / REQ-F-001 | Decision table | `CompletionTerminalStatus` & `IsCompletionTerminalStatus` across route-based, legacy `status_flow` (`O3`), ambiguous, and empty configs | `internal/workflow/service_completion_test.go#TestCompletionTerminalStatus_DecisionTable` | Route-based delegates to `ArchiveTerminalStatus()`; legacy picks first non-`ExcludeFromProgress` `_complete_` entry; ambiguous errors propagate; nil/empty returns `NoCandidateError` / `(false, nil)` |
| TC-F03-002 | AC-01 / REQ-F-001 | Unit + Integration | Retired legacy reopen/transition symbols absent; `resolveReopenTargetTx` enforces `len(terminalSet) > 0` (`U-05`); existing preservation tests pass unchanged | Static grep + `aggregate_policy_test.go`, `feature_progress_service_test.go`, `internal/services/aggregate_mutation_coordinator_test.go`, `positional_selection_test.go`, `task_service_test.go`, `feature_service_test.go` | Zero surviving legacy reopen symbols; seeded history row + empty terminal set logs warning & falls back to aggregation/initial; existing preservation tests pass unchanged |
| TC-F03-003 | AC-02 / REQ-F-002 | Unit + Integration | `PlanHierarchyService.DescribeDispatchableChildren` replaces `CascadeService`; leaf types short-circuit; active claims are NOT filtered; unmet deps skipped | `internal/services/plan_hierarchy_cascade_test.go#TestPlanHierarchyService_DescribeDispatchableChildren` + `task_dependency_readiness_test.go` + `task_dependency_readiness_db_test.go` + `tests/contracts/b115_recovered_child_readiness_test.go` | Leaf/non-container types return `(CascadeChildrenState{}, nil)`; claimed non-terminal children remain dispatchable; `b115_recovered_child_readiness_test.go` passes; `CascadeService` & `GetCascadeService()` absent |
| TC-F03-004 | AC-02 / REQ-F-002 | Static + Unit | Zero raw SQL in production `internal/taskcreation/*.go`; `Creator` calls `EntityHistoryTxCreator.CreateTx`; `MaxKeyByPrefixTx` wraps DB errors with `repoerr.ErrDatabaseFailure` | Static scan + `internal/taskcreation/creator_history_test.go` + `internal/taskcreation/creator_commit_test.go` + `internal/repository/task/max_key_prefix_test.go` | `0` SQL strings in `internal/taskcreation/` (non-test); `entity_history` row created via `CreateTx`; `MaxKeyByPrefixTx` returns `("", nil)` on no match and wraps cancelled/closed-tx errors with `repoerr.ErrDatabaseFailure` |
| TC-F03-005 | AC-03 / REQ-F-003 | Unit + Integration | 14 workflow-driven service files obey custom workflows (`aggregate_policy.go` `"shipped"`/`"cancelled"` reopen preservation & alias-normalized `100%` progress, `O1`, `O4`, `bug_service` split, `epic_base_commit.go:49,158`, `sprint_analytics_service.go:276-285`, custom completion terminal `completed_at`, stored terminal-alias preservation) | `internal/services/workflow_status_unification_test.go#TestWorkflowStatusUnification_CustomWorkflows` + `internal/repository/task/dependency_batch_test.go` + `tests/contracts/b115_feature_completion_test.go` + `tests/contracts/b115_feature_alias_batch_test.go` + `parking_exit_test.go` + `bug_status_concurrency_test.go` | `"shipped"` reopens at `< 100%`, `"cancelled"` and manual `"archived"` stay preserved; stored `"legacy_done"` computes `100%` progress and is preserved with `0` forced-cascade task history rows while incomplete siblings advance to `"shipped"` with `completed_at` stamped and cross-feature dependents released; sibling-refresh failure rolls back atomically; custom triage target, custom aggregation status, and `O4` (`"cancelled"` task has `CompletionMeta == nil`) pass; `b115` `"ready_for_review"` fallback, `dependency_batch_test.go` `"legacy_done"` traversal, & bug concurrency tests pass; `make lint` `0` issues |
| TC-F03-006 | AC-04 / REQ-F-004 | State-space | `KeyService.Parse` & `Format` cover all 9 entity types, all 5 digit-leading slug shapes, and reject malformed hyphens/underscores | `internal/keys/service_widening_test.go#TestKeyService_WidenedTypesAndDigitLeadingSlugs` | `TD-###` → `tech_debt`, `I-YYYY-MM-DD-##` → `idea`, digit-leading slugs parse & preserve specificity (`taskFull > taskShort > featureFull > featureSuffix > epic`); `E07-`, `E07--foo`, `E07-foo-`, `E07-F01-001-`, `E07-F01-001-a--b`, `E07-foo_bar` → `unknown` |
| TC-F03-007 | AC-04 / REQ-F-004 | Consumer matrix | `commands.DetectEntityType` 1-line delegation & all 6 shipped consumers re-verified (`sprint_assignment`, `sprint_admission`, `ClassifyQuestionLinkTarget`, `gateresult`, `gatepersist`) + `TestTC012_RegistrationBaselineV1` | `e18_dispatch_gaps_test.go#TestDetectEntityType_ParityWithKeyService`, `sprint_assignment_test.go`, `sprint_admission_service_test.go`, `link_target_test.go`, `gateresult_test.go`, `kickback_test.go#TestValidateKickbacks_TechDebtAllowedAndIdeaRejected`, `e39_interactions_helpers4_test.go` | Full parity incl. `O4` malformed rejections; `I-YYYY-MM-DD-##` emits `"unsupported entity type \"idea\" for sprint assignment"`; `gatepersist` rejects `EntityTypeIdea` and allows `EntityTypeTechDebt`; `TestTC012` passes |
| TC-F03-008 | AC-04 / REQ-F-004 | DB integration | `ClaimRepository.ForceClaim` returns wrapped `sql.ErrNoRows` when `BEFORE INSERT RAISE(IGNORE)` suppresses insert (`8570`) | `internal/repository/claim/claim_repository_test.go#TestForceClaim_SuppressedInsertReturnsErrNoRows` | `got == nil` and `errors.Is(err, sql.ErrNoRows)` |
| TC-F03-009 | AC-05 / REQ-F-005 | Contract (SQLite + `sqld`) | `I-04` and `X-15` (`E44-F03` slice: `taskcreation`, `AggregateMutationCoordinator`, `PlanHierarchyService`) pass on pure-Go SQLite and `sqld 0.24.32` | `tests/contracts/e44_interactions_test.go#TestTC_I04_WidenedKeysGatepersistAndPlanHierarchyCascade`, `e44_f03_x15_consumer_test.go`, `e44_f03_x15_sqld_test.go` | All pass with `0` skips on both backends; `e44_f02_x15_sqld_test.go` reuses `e43F02ResetCLIAtDir` (`R2-05`) |
| TC-F03-010 | AC-05 / NFR-001..003 | Static + Suite | `make lint`, `make check-file-length`, unreachable-Turso unit tests, and `NFR-002` untouched-file audit | `git diff 8b247e4d -- <NFR-002 list>`, `make lint`, `make check-file-length BASELINE=3302001535d17587aa2e61d979e717f7fdfca4e2` | `0` diffs on NFR-002 files; `0` lint issues; `0` new `//nolint`; unreachable-Turso unit tests pass |

## 2. Caller-Path Contracts

| TC ID | Production Entrypoint | Lowest Allowed Mock Seam | Forbidden Mocks | Counter-Factual |
|---|---|---|---|---|
| TC-F03-001, TC-F03-002 | `workflow.Service.IsCompletionTerminalStatus`, `AggregateMutationCoordinator.RefreshFeatureAndEpic`, `FeatureProgressService.RecalculateAndSetProgress` | Real in-memory SQLite + workflow YAML | Bypassing `ProgressMutationRepository.GetLastNonTerminalStatusTx` | Catches missing `U-05` guard, `cancelled`/`archived` reopen bugs, and legacy `_complete_` ordering bugs |
| TC-F03-003 | `cli.GetPlanHierarchyService().DescribeDispatchableChildren` (via `run_session_prepare.go`) | Real `planhierarchy.Repository` over SQLite | Mocking `CascadeChildrenService` | Catches claim-filtering regressions or `ParentFound: false` errors on leaf entities |
| TC-F03-004 | `taskcreation.Creator.CreateTask`, `TaskRepository.MaxKeyByPrefixTx` | Real SQLite tx (or narrow `EntityHistoryTxCreator` mock for `creator_history_test.go`) | Direct SQL assertions without running `CreateTask` / `MaxKeyByPrefixTx` | Catches missing `repoerr.ErrDatabaseFailure` wrapping or dropped `entity_history` fields |
| TC-F03-007 | `commands.DetectEntityType`, `SprintService.resolveEntityTypeAndID`, `gatepersist.ValidateKickbacks` | Real `keys.KeyService` | Re-implementing key regexes in consumer tests | Catches `EntityTypeIdea` slipping past `gatepersist` or stale `"unknown"` error text |
| TC-F03-008 | `ClaimRepository.ForceClaim` | Isolated SQLite DB with `BEFORE INSERT RAISE(IGNORE)` trigger | Mocking `scanRow` | Catches `(nil, nil)` silent suppression on empty `RETURNING` |
| TC-F03-009 | `cli.GetPlanHierarchyService()`, `taskcreation.Creator`, `gatepersist.ValidateKickbacks` | Real SQLite & `sqld 0.24.32` | Skipping `sqld` test | Catches backend-specific `RETURNING`/SQL/`repoerr` divergence |

## 3. Integration Scenarios

- **Cross-feature `I-04` (`E44-F03` → `E44-F04`):** `tests/contracts/e44_interactions_test.go#TestTC_I04_WidenedKeysGatepersistAndPlanHierarchyCascade` exercises widened `KeyService.Parse`/`DetectEntityType`, `gatepersist` rejecting `I-YYYY-MM-DD-##` / allowing `TD-###`, and `PlanHierarchyService.DescribeDispatchableChildren` in one contract test.
- **Epic UAT traceability:** `TC-F03-001`–`TC-F03-008` satisfy `uat-plan.md` `UAT-03`; `TC-F03-009`–`TC-F03-010` satisfy `UAT-05` (`X-15` `taskcreation`/legacy slice).

## 4. Test Infrastructure

- Reuse `internal/test`, `tests/contracts/` `sqld 0.24.32` harness (`startContractSQLD`, `writeSQLDSharkConfig`, `e43F02ResetCLIAtDir`), and isolated `:memory:` SQLite DBs.
- New focused test files (`<= 450` LOC each): `internal/workflow/service_completion_test.go`, `internal/services/aggregate_mutation_coordinator_test.go`, `internal/services/plan_hierarchy_cascade_test.go`, `internal/services/workflow_status_unification_test.go`, `internal/services/sprint_assignment_test.go`, `internal/taskcreation/creator_history_test.go`, `internal/repository/task/max_key_prefix_test.go`, `internal/keys/service_widening_test.go`, `internal/keys/link_target_test.go`, `tests/contracts/e44_f03_x15_consumer_test.go`, `tests/contracts/e44_f03_x15_sqld_test.go`.

## 5. Cross-feature contract tests (I-##)

- **`I-01` (`Consumes`, `live`, producer: `E44-F01`):** `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring` — already passing from `E44-F01`.
- **`I-03` (`Consumes`, `live`, producer: `E44-F02`):** `tests/contracts/e44_interactions_test.go#TestTC_I03_DecomposedSprintViewerAndFileScopeSeams` — already passing from `E44-F02`.
- **`I-04` (`Produces`, `live`, consumer: `E44-F04`):** `tests/contracts/e44_interactions_test.go#TestTC_I04_WidenedKeysGatepersistAndPlanHierarchyCascade` — shape source: `architecture.md#33-consolidated-aggregate-transitions-set-oriented-cascade-hierarchy-and-workflow-status-queries`.
- **Internal contracts:** `CONTRACT-F03-001` → `service_completion_test.go`, `plan_hierarchy_cascade_test.go`, `creator_history_test.go`, `max_key_prefix_test.go`; `CONTRACT-F03-002` → `workflow_status_unification_test.go`; `CONTRACT-F03-003` → `service_widening_test.go`, `e18_dispatch_gaps_test.go`, `claim_repository_test.go`.

## 6. Cross-epic integration tests (X-##)

- **`X-15` (`Consumes`, staged `contract-only`, counterpart status: `E43` `completed` read live in Shark, activation owners: `E44-F01` [`completed`], `E44-F02` [`completed`], `E44-F03` [`task_review`], closure key: `X-15-E44-persistence-consumer-contract-coverage`, review_basis: `E43 integration_review R1`, `E44 architecture.md`/`uat-plan.md`):**
  - `tests/contracts/e44_f03_x15_consumer_test.go#TestX15_F03_TaskCreationAndAggregateOverV37` (pure-Go SQLite)
  - `tests/contracts/e44_f03_x15_sqld_test.go#TestSQLD_X15_F03_TaskCreationAndAggregateOverSQLD` (`sqld 0.24.32`, `0` skips)
