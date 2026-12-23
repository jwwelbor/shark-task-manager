---
epic_key: E44
title: Core Service, CLI & Runner Decomposition — UAT Plan
last_updated: 2026-12-23
---

# E44 UAT Plan: Core Service, CLI & Runner Decomposition

## 1. Traceability to Epic Success Criteria

| UAT ID | Epic PRD Success Criterion (`epic.md` §2 & §6) | Primary Feature Owner | Verification Level |
|---|---|---|---|
| UAT-01 | #1 CLI exit-code unification, `0` `os.Exit` / `unsafe.Pointer`, post-init timeouts, `cmd/server` & `wire.go` config unification (notes `8561`, `8572`) | E44-F01 | Unit + static scan + integration (`I-01`, `I-02`, `X-15`, `X-18`) |
| UAT-02 | #2 `SprintService` & `ViewerService` `<= 500` LOC decomposition, injected repo, shared `file_scope_policy.go` (note `8562`) | E44-F02 | Unit + complexity lint + contract (`I-03`, `X-15`, `X-16`, `X-17`, `X-18`) |
| UAT-03 | #3 Single transition/reopen/hierarchy paths, `0` raw SQL in `taskcreation`, `14` workflow-driven service files, 6-consumer `KeyService.Parse`, `ForceClaim` test (note `8570`) | E44-F03 | Unit + dual-backend SQLite/`sqld` integration (`I-04`, `X-15`) |
| UAT-04 | #4 `sharkdata` 5-file split + `question.yaml`, shared `envelopeguards`, `DispatchPreflighter` `Effort` validation (note `8584`), `outcome_routing.go` deprecation boundary, `B127`/`B128` | E44-F04 | Unit + contract + static scan (`I-02`, `I-04`) |
| UAT-05 | #5 `X-15` consumer contract closure, `X-18` producer readiness, `X-06`–`X-14` `make test-bench`, and repo quality gates | All (`E44-F01`–`E44-F04`) | Full CI / repo-wide gate |

## 2. Acceptance Scenarios (What to Verify)

### UAT-01 — CLI Exit-Code Unification, Zero `os.Exit` / `unsafe`, and Server/Viewer Config Wiring
- **Given** the refactored `cmd/shark`, `internal/cli`, `internal/cli/commands`, `cmd/server`, and `internal/viewer/server` packages.
- **Verify:**
  - Static scan finds `0` `os.Exit(` calls in production files under `internal/cli/commands/` (down from `75` across `19` files) and `0` `"unsafe"` imports / `unsafe.Pointer` references in production files under `internal/cli/`.
  - `helpers.go`, `epic_helpers.go`, and `idea.go` are decomposed to `<= 500` LOC per file, and production-compiled test stubs (`"E15"`, `"E10-F03"`, `"T-E10-F02-005"`) no longer exist in `internal/cli/commands/`.
  - In-process CLI unit tests verify: exit `0` on success, exit `1` for genuine `repoerr.ErrNotFound` / `*services.NotFoundError`, exit `2` for injected DB failure or `context.DeadlineExceeded` / `context.Canceled` (including `runEpicGet` and all `8` formerly unconditional not-found handlers), exit `3` for invalid input, and exit `4` for `*cli.FieldNotFoundError`, with `--json` stdout purity preserved (`X-08`).
  - All `29` previously pre-init `context.WithTimeout` handlers initialize DB/services before starting the per-query timeout.
  - `cmd/server/main.go` and `viewerserver.StartServer` resolve `projectroot.FindProjectRoot()` and pass it to `loadObservabilityConfig`, `InitProviderWithRoot`, `InitLoggerWithRoot`, and `viewerserver.Options.ProjectRoot`.
  - `internal/viewer/server/wire.go` no longer defines `loadAuthTokenFileConfig` (note `8561`), loads `.sharkconfig.json` exactly once per `WireServices` call via `dbinit.LoadDatabaseConfig`, surfaces malformed JSON parse errors, and applies `db.LoadAuthToken` semantics (no pre-`"eyJ"` `TrimSpace`).
  - `cmd/shark/main_test.go` checks `dbFlag.Value.Set(origVal)` cleanup errors (note `8572`).

### UAT-02 — `SprintService` & `ViewerService` Decomposition and Shared File-Scope Policy
- **Given** decomposed `internal/services/sprint_*.go` (11 files) and `internal/services/viewer_*.go` (9 files) plus shared `internal/services/file_scope_policy.go`.
- **Verify:**
  - Every new or refactored production Go file derived from `sprint_service.go` and `viewer_service.go` is `<= 500` LOC with `funlen <= 50`, `gocyclo <= 10`, and nesting `<= 4`.
  - `0` concrete `repository.NewTaskRepository(s.db)` calls remain in `internal/services/sprint_*.go` (`batchLookupExternalTasks` uses injected `SprintExternalTaskLookupRepo`).
  - `viewer_file_scope.go` and `edit_service.go` delegate preflight and canonical checks to `file_scope_policy.go` (note `8562`), rejecting symlink escapes outside both `absRoot` and `rootCanon` for both reads and writes while preserving `isAllowedWriteExtension` exclusively on writes.
  - Existing sprint analytics (`X-16`, `tests/contracts/e43_f02_analytics_test.go`) and viewer relationship (`X-17`, `tests/contracts/e43_interactions_test.go` `FeatureTasks()`) contract tests pass unchanged.

### UAT-03 — Legacy Path Retirement, Zero Raw SQL in `taskcreation`, Workflow Status Unification, and `KeyService.Parse`
- **Given** consolidated `AggregateMutationCoordinator`, `PlanHierarchyService.DescribeDispatchableChildren`, refactored `internal/taskcreation/`, `14` workflow-driven service files, widened `keys.KeyService`, and `claim_repository_test.go`.
- **Verify:**
  - `cascadeParentReopens`, `legacyMaybeReopenParentFeature`, `refreshLegacyTaskTransition`, `refreshLegacyTaskDependents`, `SetCascadeDeps`, `CascadeService`, and `cli.GetCascadeService()` no longer exist in production code.
  - `AggregateMutationCoordinator.resolveReopenTargetTx` enforces the `len(terminalSet) > 0` guard (`U-05 / REQ-F-005`), and `deriveFeatureProgressStatus` uses `featureWorkflow.IsTerminalStatus` instead of hardcoded `models.FeatureStatusCompleted`.
  - `PlanHierarchyService.DescribeDispatchableChildren` executes a single set-oriented SQL query (including leaf `action:cascade` parents returning `(CascadeChildrenState{}, nil)`) and preserves `shark run`'s non-claim-filtering child semantics.
  - Static scan finds `0` raw SQL statements anywhere in `internal/taskcreation/` (`creator.go` uses `EntityHistoryRepository.CreateTx` with unused `historyRepo` removed; `keygen.go` uses `TaskRepository.MaxKeyByPrefixTx` wrapping DB errors with `%w: %w` `repoerr.ErrDatabaseFailure`).
  - Custom-workflow tests verify the `14` refactored production service files read `workflow.Service` statuses rather than hardcoded status literals (with documented config-absent defaults in `sprint_service.go`/`sprint_atomic_tx.go` and fixed non-workflow `Idea` statuses preserved).
  - `keys.KeyService.Parse` and `Format` pass unit tests for `TD-###` (`EntityTypeTechDebt = "tech_debt"`) and `I-YYYY-MM-DD-##` (`EntityTypeIdea = "idea"`) alongside existing formats, and all 6 shipped consumers pass re-verification: `commands.DetectEntityType`, `SprintService.resolveEntityTypeAndID`, `sprint_admission_service.isStandaloneAdmissionEntityKey`, `keys.ClassifyQuestionLinkTarget`, `gateresult.Validate`/`ValidateRole`, and `gatepersist.kickbackEntityType` explicitly rejecting non-workflow `models.EntityTypeIdea`.
  - `internal/repository/claim/claim_repository_test.go` passes the `BEFORE INSERT RAISE(IGNORE)` empty-`RETURNING` test verifying `ForceClaim` returns wrapped `sql.ErrNoRows` (note `8570`).

### UAT-04 — `sharkdata` Modularization, Shared `envelopeguards`, Runner Preflight, and Deprecation Boundary
- **Given** modularized `internal/sharkdata/`, new leaf package `internal/envelopeguards/`, widened `runner.DispatchPreflighter`, and documented `outcome_routing.go` deprecation boundary.
- **Verify:**
  - `internal/sharkdata/` contains no file `> 500` LOC and no duplicated validator constants; `expectedWorkflowFiles` includes `"question.yaml"` alongside the other 7 workflow YAMLs (missing `question.yaml` surfaces a validation error).
  - `internal/workercontrol/envelope.go`, `internal/gateresult/{gateresult,text}.go`, and `internal/models/question.go` import `internal/envelopeguards` with zero duplicated bounds/redaction constants and zero import cycles.
  - `DispatchPreflighter.Preflight(DispatchInput)` rejects invalid effort values (outside `"" | "low" | "medium" | "high" | "xhigh"`) and NUL-byte `Model` or `Effort` inputs prior to claim acquisition in `ClaudeDispatcher`, `CodexDispatcher`, and `run_leases.go` pre-claim route preflight (note `8584`), while keeping `routeDiagnosticText` credential redaction intact.
  - `internal/runner/outcome_routing.go` and `controller_question.go:82-106` carry a formal deprecation boundary comment listing active callers and contract tests; all 33 `internal/runner/` and 11 `tests/contracts/` test files plus `B127`/`B128` regression tests pass untouched.

### UAT-05 — `X-15` Consumer Contract Coverage, `X-18` Readiness, and Quality Gates
- **Verify:**
  - Consumer contract tests covering `E44-F01` (CLI/server init & `dbinit.LoadDatabaseConfig`), `E44-F02` (`SprintService` / `ViewerService` against Schema `v37` / `entity_history` / `repoerr`), and `E44-F03` (`taskcreation` `EntityHistoryRepository.CreateTx` / `MaxKeyByPrefixTx` & legacy retirement) pass on both pure-Go SQLite (`modernc.org/sqlite`) and `sqld 0.24.32`, closing `X-15-E44-persistence-consumer-contract-coverage`.
  - `X-18` (`E44 → E45`) producer contracts (`cmd/server` / `viewerserver.StartServer` / `ViewerService` / `SprintService` / `file_scope_policy.go`) pass, with `E45` consumer coverage explicitly deferred to `E45` decomposition (`X-18-E45-viewer-spa-consumer-coverage`).
  - `make fmt && make lint && make lint-sqld && make test && make test-sqld`, `make test-bench` (`X-06`–`X-14`), and `make check-file-length BASELINE=<base>` pass with `0` failures, `0` skipped tests introduced, and `0` new `//nolint` directives.

## 3. Cross-Feature Integration Scenarios

- **I-01 (`E44-F01` → `E44-F02`, `E44-F03`):** Invoke CLI handlers and `viewerserver.WireServices` against decomposed `SprintService`, `ViewerService`, `TaskService`, and `FeatureService` with injected DB errors and expired contexts; verify exit code `2` (never `"does not exist"`), `atomic.Pointer[T]` reset isolation across concurrent tests, single `.sharkconfig.json` read, and `commands.DetectEntityType` parity with `keys.KeyService.DetectEntityType`.
- **I-02 (`E44-F01` → `E44-F04`):** Run `shark validate` (missing `question.yaml`) and `shark run` pre-claim preflight (`run_leases.go` passing invalid `Effort`) through the unified typed-exit CLI path; verify accurate non-zero exit codes, `--json` stdout purity (`X-08`), and credential redaction in stderr diagnostics.
- **I-03 (`E44-F02` → `E44-F03`):** Exercise `SprintService.resolveEntityTypeAndID` and decomposed workflow-index helpers against widened `keys.KeyService.Parse` (`TD-###` admitted, `I-YYYY-MM-DD-##` rejected with preserved error message) and custom `workflow.Service` statuses, plus `file_scope_policy.go` symlink containment.
- **I-04 (`E44-F03` → `E44-F04`):** Execute `shark run` cascade child discovery via `PlanHierarchyService.DescribeDispatchableChildren` (verifying leaf return and zero N+1 `GetTaskDependencies` calls) and `gatepersist.kickbackEntityType` rejecting `I-YYYY-MM-DD-##` alongside `envelopeguards` bounds validation and `make test-bench`.

## 4. Performance and Security Considerations

- **Performance:** `PlanHierarchyService.DescribeDispatchableChildren` replaces `CascadeService`'s N+1 `GetTaskDependencies` loop with a single set-oriented SQL query (`planhierarchy.Repository.ReadDirectChildren`). `WireServices` halves `.sharkconfig.json` reads from 2 to 1.
- **Security & Isolation:** `file_scope_policy.go` preserves both `absRoot` and `rootCanon` symlinked-root checks for both reads and writes plus `resolveDeniedPaths` and write-only `isAllowedWriteExtension`. `internal/envelopeguards` keeps credential-label and forbidden-substring enforcement unified across `models`, `gateresult`, and `workercontrol`. `run_leases.go` preserves `routeDiagnosticText` credential redaction when formatting widened `Preflight(DispatchInput)` errors. All tests run against isolated temp or `:memory:` databases and never delete or mutate `shark-tasks.db` or `.sharkconfig.json`.
