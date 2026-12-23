---
epic_key: E44
title: Core Service, CLI & Runner Decomposition — Architecture
last_updated: 2026-12-23
---

# E44 Architecture: Core Service, CLI & Runner Decomposition

## 1. Component Overview: What Changes and What Stays

E44 decomposes Shark's remaining >1,000-LOC Go monoliths (`SprintService`, `ViewerService`, CLI helpers, and `sharkdata/embed.go`), eliminates direct `os.Exit` calls and `unsafe.Pointer` singletons from the CLI, retires unwired parallel legacy transition/cascade paths, removes raw SQL from `internal/taskcreation/`, and hardens shared envelope guards and runner preflight validation — while keeping all CLI flags, JSON envelopes, HTTP `/api/v1/viewer/*` shapes, database schema (`v37`), and `X-06`–`X-14` / `X-16` / `X-17` contracts unchanged.

```mermaid
flowchart TB
    SHARK["cmd/shark/main.go (central ExitError mapping)"] --> CLI["internal/cli (atomic.Pointer singletons)"]
    SERVER["cmd/server/main.go (projectroot + InitProviderWithRoot)"] --> VIEWER["internal/viewer/server (WireServicesWithConfig + dbinit.ParseDatabaseConfig)"]
    CLI --> CMDS["internal/cli/commands (0 os.Exit, post-init timeout, split <=500 LOC)"]
    CMDS --> SVC["internal/services"]
    VIEWER --> SVC
    SVC --> SPRINT["SprintService (11 sprint_*.go <=450 LOC, injected repo)"]
    SVC --> VIEWERSVC["ViewerService (9 viewer_*.go <=450 LOC, file_scope_policy.go)"]
    SVC --> AGG["AggregateMutationCoordinator (sole reopen/transition path)"]
    SVC --> PLAN["PlanHierarchyService.DescribeDispatchableChildren (replaces CascadeService)"]
    SVC --> WF["workflow.Service status queries (14 service files)"]
    SVC --> TC["internal/taskcreation (0 raw SQL via EntityHistoryRepository + MaxKeyByPrefixTx)"]
    CMDS --> RUN["internal/runner (Preflight(DispatchInput), deprecated outcome_routing boundary)"]
    RUN --> GUARDS["internal/envelopeguards (leaf package)"]
    KEYS["internal/keys (TD-###, I-YYYY-MM-DD-##)"] --> CMDS
    KEYS --> SVC
    KEYS --> GATE["internal/gatepersist (rejects EntityTypeIdea)"]
    DATA["internal/sharkdata (5 files <=400 LOC + question.yaml)"] --> CMDS
```

| Component | Status | Summary of Change |
|---|---|---|
| `cmd/shark/main.go`, `internal/cli/cli_error.go` | Changed | Introduce typed `*cli.ExitError` (`Code`, `Err`, `Silent`) handled centrally in `extractExitCode` / `handleExecuteError` alongside `repoerr.IsDatabaseFailure` (`2`) and `*cli.FieldNotFoundError` (`4`). |
| `internal/cli/commands/*.go` (`75` `os.Exit`, `29` timeouts, `8` not-found, `helpers.go`, `epic_helpers.go`, `idea.go`) | Changed | Replace all `75` direct `os.Exit(` calls across `19` production files with returned typed errors; move `context.WithTimeout` post-init across `29` handlers; classify errors via `repoerr.IsNotFound` in `8` unconditional not-found handlers; split `helpers.go`, `epic_helpers.go`, and `idea.go` `<= 500` LOC (removing `idea.go` production test stubs); extract `commands.DetectEntityType` with unchanged behavior in `E44-F01` (delegation to `keys.KeyService` moves exclusively to `E44-F03`). |
| `internal/cli/{db,services,observability,workflow}_global.go` | Changed | Migrate all 4 production singletons from `unsafe.Pointer` to stdlib `atomic.Pointer[T]` preserving public `Get*`, `CloseDB`, and `Reset*` signatures. |
| `cmd/shark/main_test.go` | Changed | Check `dbFlag.Value.Set(origVal)` error in `saveAndRestoreDBFlag` `t.Cleanup` (note `8572`). |
| `cmd/server/main.go`, `internal/viewer/server/{server,wire,wire_helpers}.go`, `internal/dbinit/config_loader.go` | Changed | Resolve `projectroot.FindProjectRoot()` once and pass to `loadObservabilityConfig`, `InitProviderWithRoot`, `InitLoggerWithRoot`, and `viewerserver.Options.ProjectRoot`. Extract pure `dbinit.ParseDatabaseConfig(cfg *config.Config, configPath string) (db.DatabaseConfig, error)` (called internally by `dbinit.LoadDatabaseConfig(configPath, defaultDir, LoadConfigOptions{FallbackOnLoadError: false})`). Add `WireServicesWithConfig(db, projectRoot) (*ServiceContainer, error)` loading `.sharkconfig.json` once via `config.Manager.Load()` for all 6 project-config readers, returning parse errors to `StartServer`, keeping `WireServices` as a backward-compatible wrapper, and retiring `loadAuthTokenFileConfig` (`wire.go:406-424`, note `8561`). |
| `internal/services/sprint_service.go` (3,818 LOC) | Changed | Decompose in-package into 11 cohesive `sprint_*.go` files `<= 450` LOC; inject `SprintExternalTaskLookupRepo` replacing `repository.NewTaskRepository(s.db)` at line `3151`. |
| `internal/services/viewer_service.go` (2,685 LOC) | Changed | Decompose in-package into 9 cohesive `viewer_*.go` files `<= 450` LOC. |
| `internal/services/{file_scope_policy,viewer_file_scope,edit_service}.go` | Changed | Consolidate preflight and canonical containment checks into shared `checkPreflightScope` / `verifyCanonicalScope` helpers preserving `absRoot` + `rootCanon` symlink checks and write-only extension allowlist (note `8562`). |
| `internal/services/{cascade_reopen,aggregate_mutation_coordinator,aggregate_policy,task_service_transition,task_dependency_aggregate,feature_service_transition,feature_service_progress_create}.go`, `internal/workflow/service.go` | Changed | Consolidate all 4 parent-reopen implementations and unwired `refreshLegacyTaskTransition` / `refreshLegacyTaskDependents` fallbacks onto `AggregateMutationCoordinator`; port empty-terminal-set guard (`U-05 / REQ-F-005`). Add `workflow.Service.CompletionTerminalStatus()` and `IsCompletionTerminalStatus(status)` (delegating to `ArchiveTerminalStatus()`) so `deriveFeatureProgressStatus` reopens only the canonical completion terminal while preserving `cancelled` / `wont_fix` / manual `archived`. |
| `internal/services/{cascade_service,plan_hierarchy_service}.go`, `internal/cli/commands/run_session_prepare.go` | Changed | Add `PlanHierarchyService.DescribeDispatchableChildren(ctx, entityType, key)` backed by single-SQL `planhierarchy.Repository.ReadDirectChildren` and retire `CascadeService` + `cli.GetCascadeService()`. |
| `internal/taskcreation/{creator,keygen}.go`, `internal/repository/task/` | Changed | Replace raw SQL in `creator.go:304-309` with `EntityHistoryRepository.CreateTx` (narrowing `Creator.historyRepo` to `EntityHistoryTxCreator`) and raw SQL in `keygen.go:109` with `TaskRepository.MaxKeyByPrefixTx` (`%w: %w` `repoerr.ErrDatabaseFailure` wrapping). |
| `14` hardcoded-status files in `internal/services/` | Changed | Replace workflow status comparisons/assignments with `workflow.Service` queries, preserving documented config-absent defaults in `sprint_service.go`/`sprint_atomic_tx.go` and fixed non-workflow `Idea` statuses. |
| `internal/keys/service.go`, `internal/cli/commands/helpers.go` (split file), `internal/gatepersist/kickback.go` | Changed | In `E44-F03`: add `EntityTypeTechDebt = "tech_debt"` (`TD-###`) and `EntityTypeIdea = "idea"` (`I-YYYY-MM-DD-##`), enable digit-leading slugs across all 5 slugged key patterns, switch `commands.DetectEntityType` to delegate to `KeyService.DetectEntityType`, re-verify all 6 affected shipped consumers (plus 5 excluded `KeyService` callers), and explicitly reject non-workflow `models.EntityTypeIdea` in `gatepersist.kickbackEntityType`. |
| `internal/repository/claim/claim_repository_test.go` | Changed | Add `BEFORE INSERT RAISE(IGNORE)` trigger test verifying `ForceClaim` empty-`RETURNING` returns wrapped `sql.ErrNoRows` (note `8570`). |
| `internal/sharkdata/embed.go` (1,553 LOC) | Changed | Split into 5 cohesive validator files `<= 400` LOC, deduplicate constants against `internal/templates/` / `yaml_loader.go`, and add `"question.yaml"` to `expectedWorkflowFiles`. |
| `internal/envelopeguards/` (new leaf package) | Added | Consolidate duplicated bounds and redaction constants/helpers across `internal/workercontrol/envelope.go`, `internal/gateresult/{gateresult,text}.go`, and `internal/models/question.go:30-39`. |
| `internal/runner/{dispatcher,claude_dispatcher,codex_dispatcher}.go`, `internal/cli/commands/run_leases.go` | Changed | Widen `DispatchPreflighter.Preflight` to `Preflight(input DispatchInput) error` validating `Model` and `Effort` (`action.ValidEffortLevels` + NUL-byte/quoting check) before claim acquisition (note `8584`). |
| `internal/runner/outcome_routing.go`, `controller_question.go` | Retained (Deprecated) | Formal documented deprecation boundary preserving 33 `internal/runner/` and 11 `tests/contracts/` test files and non-`gate_result_v1` workflow steps. |
| `internal/db/`, `internal/viewer/assets/`, `.goreleaser.yml` | Unchanged | Schema `v37` (`E43` `X-15`) consumed as-is; SPA modularization / strict CSP belong to `E45`; release flags belong to `TD-290`. (`internal/dbinit/config_loader.go` receives only the pure `ParseDatabaseConfig` extraction used by `LoadDatabaseConfig` and `WireServicesWithConfig`.) |

## 2. Key Technical Decisions (ADRs)

**ADR-001 — Typed `*cli.ExitError`, Post-Init `context.WithTimeout`, and `repoerr.IsNotFound` Classification**
- **Status:** Accepted.
- **Context:** `75` direct `os.Exit(` calls across `19` production files in `internal/cli/commands/` (`54` exit `1`, `14` exit `2`, `7` exit `3`) bypass Cobra cleanup and block in-process unit testing. `29` handlers create `context.WithTimeout` before lazy `cli.Get*Service()` DB init; during the live Turso Cloud v37 cutover, `runEpicGet` (`epic.go:248-259`, note `9761`) timed out and printed `"Error: Epic E43 does not exist"` with `os.Exit(1)`. Eight handlers unconditionally map any error to `"does not exist"` / `"not found"`.
- **Decision:** Introduce `*cli.ExitError` (`Code int`, `Err error`, `Silent bool`) handled centrally in `cmd/shark/main.go` (`extractExitCode` / `handleExecuteError` via `errors.As`). Preserve exit `1` (business/not-found), `2` (`repoerr.IsDatabaseFailure`, `context.DeadlineExceeded` / `context.Canceled`, system/DB init errors), `3` (invalid arguments/state), and `4` (`*cli.FieldNotFoundError`), preserving `X-08` `--json` stdout purity. Move `context.WithTimeout` strictly **after** `cli.Get*Service()` initialization across all `29` handlers (or initialize DB before creating the per-query timeout), classify all `8` unconditional not-found handlers via `repoerr.IsNotFound` / `*services.NotFoundError`, and surface DB init errors cleanly for injected-error tests rather than misreporting not-found.
- **Rationale:** Reuses existing `cmd/shark/main.go:32-105` infrastructure, fixes the live cutover defect class structurally, and makes every CLI handler testable in-process without subprocess forks.

**ADR-002 — `atomic.Pointer[T]` CLI Singletons and Monolith Split (`helpers.go`, `epic_helpers.go`, `idea.go`)**
- **Status:** Accepted.
- **Context:** Four production files (`db_global.go:28`, `services_global.go:62`, `observability_global.go:43`, `workflow_global.go:26`) still use `unsafe.Pointer`. `helpers.go` (1,077 LOC), `epic_helpers.go` (1,065 LOC with direct `db.BackupDatabase`/fileops calls), and `idea.go` (1,007 LOC with production-compiled test stubs `"E15"`, `"E10-F03"`, `"T-E10-F02-005"` at `:455-626,730-733`) exceed the `500`-LOC cap.
- **Decision:** Replace `unsafe.Pointer` with Go stdlib `atomic.Pointer[T]` preserving all exported `Get*`, `CloseDB`, and `Reset*` signatures (`0` `"unsafe"` imports in `internal/cli/`). Split `helpers.go` into 3 files, `epic_helpers.go` into 3 files (extracting backup/file-template ops behind helper seams), and `idea.go` into 2 files while removing production test stubs and updating `idea_test.go` / `idea_convert_test.go` to test real service-backed conversion.
- **Rationale:** Eliminates `"unsafe"` with zero API churn and removes dead test-only production paths.

**ADR-003 — Unified `projectroot` & Single Project-Config Load via `WireServicesWithConfig` and `dbinit.ParseDatabaseConfig` (Note `8561`)**
- **Status:** Accepted.
- **Context:** `cmd/server/main.go` reads `.sharkconfig.json` from CWD, passes `root=""` to `InitProvider` (causing `file_jsonl` to skip writes), passes `"."` to `InitLoggerWithRoot`, and passes `ProjectRoot: ""` to `viewerserver.StartServer` (`server.go:101-104` coerces `""` → `"."`). `internal/viewer/server/wire.go:406-424` (`loadAuthTokenFileConfig`, note `8561`) reads `.sharkconfig.json` independently (alongside 5 other `config.Manager.Load()` readers inside `WireServices`: `applyTemplateConfig`, `loadAdvanceGuardConfig`, `loadTagEnforcementConfig`, `loadClaimTTL`, and `loadBrowsableFoldersConfig`), drops JSON parse errors silently, and trims whitespace before `"eyJ"` unlike `internal/db/auth.go:22`. Furthermore, `WireServices(db, projectRoot)` returns only `*ServiceContainer` with no error channel, and `dbinit.LoadDatabaseConfig(configPath, defaultDir string, opts LoadConfigOptions)` with `FallbackOnLoadError: true` would swallow malformed JSON and return a default SQLite config with `nil` error.
- **Decision:** Resolve `root, _ := projectroot.FindProjectRoot()` (falling back to `"."` only if empty) in `cmd/server/main.go` and `viewerserver.StartServer`, passing `root` consistently to observability and service wiring. Extract pure helper `dbinit.ParseDatabaseConfig(cfg *config.Config, configPath string) (db.DatabaseConfig, error)` inside `internal/dbinit/config_loader.go` (reused by `dbinit.LoadDatabaseConfig(configPath, defaultDir, dbinit.LoadConfigOptions{FallbackOnLoadError: false})`). Add `WireServicesWithConfig(db *repository.DB, projectRoot string) (*ServiceContainer, error)` calling `config.NewManager(cfgPath).Load()` **once** for all 6 project-config consumers (note: `config.LoadMultiLevelWorkflow` stays separate for legacy workflow-level `template_directory` fallback); missing files still load cleanly as empty config (`config/manager.go:34-37`), while malformed JSON / read / non-object `"database"` errors fail fast and leave `WireServicesWithConfig` to `StartServer` (which calls `closeOwnedListener()` and returns the wrapped error before route setup or closing `opts.Ready`, keeping `StartServer`'s signature unchanged for `X-18`). Keep `WireServices(db, projectRoot)` (and `cmd/server.WireServices`) as a backward-compatible wrapper falling back to empty config on load error for existing unit tests. Retire `loadAuthTokenFileConfig`, deriving the deny-list **path** string from `dbConfig.AuthTokenFile` (no pre-check `strings.TrimSpace`; pass `""` when empty or prefixed with `"eyJ"`, matching `internal/db/auth.go:22`, and pass the path — never token contents from `db.LoadAuthToken` — to `ViewerService.WithAuthTokenFile` and `EditService.WithAuthTokenFile`).
- **Rationale:** Matches the real `internal/dbinit` API and error semantics, prevents silent auth-token deny-list loss on malformed `.sharkconfig.json`, consolidates all 6 project-config reads in `wire.go` into 1, and preserves `StartServer` and `WireServices` compatibility.

**ADR-004 — In-Package `<= 500` LOC Decomposition of `SprintService` & `ViewerService` and Shared File-Scope Policy (Note `8562`)**
- **Status:** Accepted.
- **Context:** `sprint_service.go` (3,818 LOC) and `viewer_service.go` (2,685 LOC) are Shark's largest monoliths; `sprint_service.go:3151` constructs concrete `repository.NewTaskRepository(s.db)`. `viewer_file_scope.go` and `edit_service.go` duplicate preflight/canonical path checks, with `checkPreflightEditScope` missing `rootCanon` symlinked-root containment (note `8562`).
- **Decision:** Keep both services in package `services` (avoiding cross-package import churn ahead of `E45`), splitting `sprint_service.go` into 11 cohesive `sprint_*.go` files `<= 450` LOC and `viewer_service.go` into 9 cohesive `viewer_*.go` files `<= 450` LOC. Replace `repository.NewTaskRepository(s.db)` at `:3151` with an injected narrow `SprintExternalTaskLookupRepo`. Consolidate preflight and canonical scope verification into `file_scope_policy.go` (`checkPreflightScope` / `verifyCanonicalScope`), enforcing **both** `absRoot` and `rootCanon` containment for reads and writes while keeping `isAllowedWriteExtension` write-only.
- **Rationale:** Non-material scope decision (no `Q###` required): splitting into new Go packages would churn hundreds of imports without changing behavior, whereas in-package decomposition achieves `<= 500` LOC, `funlen <= 50`, `gocyclo <= 10` cleanly.

**ADR-005 — Retire Unwired Legacy Parent-Reopen/Transition Paths and `CascadeService` onto `AggregateMutationCoordinator` and `PlanHierarchyService`**
- **Status:** Accepted.
- **Context:** Four parent-reopen implementations coexist (`cascadeParentReopens`, `legacyMaybeReopenParentFeature`, `AggregateMutationCoordinator`, `deriveFeatureProgressStatus`); `refreshLegacyTaskTransition` and `refreshLegacyTaskDependents` are unreachable in all production wiring (which always attaches `AggregateMutationCoordinator`). `CascadeService` (`cascade_service.go:1-214`, N+1 `GetTaskDependencies` loop) has only one production wiring caller (`run_session_prepare.go:47`), while `planhierarchy.Repository.ReadDirectChildren` already handles leaf `action:cascade` parents in one SQL query.
- **Decision:** Make `AggregateMutationCoordinator` the sole parent-reopen and aggregate transition path: port `if len(terminalSet) > 0` (`U-05 / REQ-F-005`) from `cascade_reopen.go:444-456` into `resolveReopenTargetTx`; add `workflow.Service.CompletionTerminalStatus()` and `IsCompletionTerminalStatus(status)` (delegating to `ArchiveTerminalStatus()`) so `deriveFeatureProgressStatus` (`aggregate_policy.go:58,70`) reopens **only** the canonical completion terminal at `< 100%` progress and preserves all other terminal statuses (`cancelled`, `wont_fix`, manual `archived`) at both `>= 100%` and `< 100%`; retire `cascadeParentReopens`, `SetCascadeDeps`, `maybeReopenParentFeature`, `legacyMaybeReopenParentFeature`, `maybeReopenParentEpic`, `refreshLegacyTaskTransition`, and `refreshLegacyTaskDependents` (keeping `cascadeTrigger`, `buildAutoReopenNotes`, and `levelWorkflow` in `< 120`-LOC `aggregate_reopen_types.go`), and wire `AggregateMutationCoordinator` in remaining unit tests. Add `DescribeDispatchableChildren(ctx, entityType, key) (CascadeChildrenState, error)` to `PlanHierarchyService` (preserving `shark run`'s non-claim-filtering child semantics and `(CascadeChildrenState{}, nil)` leaf return), switch `run_session_prepare.go:47` to `cli.GetPlanHierarchyService()`, and retire `CascadeService` + `cli.GetCascadeService()`.
- **Rationale:** Eliminates triple-maintenance drift and N+1 queries with zero behavior loss.

**ADR-006 — Zero Raw SQL in `internal/taskcreation/`, `workflow.Service` Status Queries, and Widened `KeyService.Parse` with Shipped-Consumer Re-Verification**
- **Status:** Accepted.
- **Context:** `internal/taskcreation/` still runs raw SQL in `creator.go:304-309` (`insertTaskHistory`) and `keygen.go:109` (`SELECT key FROM tasks WHERE key LIKE ? ORDER BY key DESC LIMIT 1`). Fourteen production service files contain hardcoded workflow status literals. `keys.KeyService.Parse` omits `TD-###` and `I-YYYY-MM-DD-##`, even though `validation.go` already defines their regexes.
- **Decision:** Replace `creator.go:304-309` with `EntityHistoryRepository.CreateTx` (narrowing `Creator.historyRepo` to `EntityHistoryTxCreator`) and move `keygen.go:109` to `TaskRepository.MaxKeyByPrefixTx(ctx, tx, prefix)` wrapping DB failures with `%w: %w` (`repoerr.ErrDatabaseFailure, err`). Replace hardcoded workflow status comparisons/assignments across the `14` service files using the exact completion-vs-terminal query mapping in `§3.3` (keeping documented nil-workflow / config-absent defaults in `epic_analytics_service.go`, `sprint_analytics_service.go`, `sprint_service.go`, and `sprint_atomic_tx.go` plus fixed non-workflow `Idea` statuses). **Solely in `E44-F03`** (after `E44-F01` extracts `commands.DetectEntityType` unchanged), extend `keys.KeyService` with `EntityTypeTechDebt = "tech_debt"` and `EntityTypeIdea = "idea"` plus digit-leading slug support across all 5 slugged patterns, delegate `commands.DetectEntityType` to `KeyService.DetectEntityType`, re-verify all 6 affected shipped consumers (plus 5 documented excluded `KeyService` callers), and explicitly reject non-workflow `models.EntityTypeIdea` in `gatepersist.kickbackEntityType`.
- **Rationale:** Completes `X-15` persistence hygiene and closes state-space widening safety obligations under `skills/quality/workflows/state-space-coverage.md`.

**ADR-007 — Modular `sharkdata` Validators, Shared Leaf `internal/envelopeguards`, Widened `DispatchPreflighter`, and Formal `outcome_routing.go` Deprecation Boundary**
- **Status:** Accepted.
- **Context:** `internal/sharkdata/embed.go` (1,553 LOC) duplicates constants and omits `"question.yaml"` from `expectedWorkflowFiles` (`embed.go:402-410` vs `yaml_loader.go:31`). Bounds and redaction constants are copy-pasted across `internal/workercontrol`, `internal/gateresult`, and `internal/models/question.go`. `DispatchPreflighter.Preflight(model string)` ignores `DispatchInput.Effort` (note `8584`). Legacy text outcome parsing (`outcome_routing.go` + `controller_question.go:82-106`) is still exercised by 33 `internal/runner/` and 11 `tests/contracts/` test files.
- **Decision:** Split `internal/sharkdata/embed.go` into 5 `<= 400`-LOC files, deduplicate constants, and add `"question.yaml"` to `expectedWorkflowFiles` (all 8 workflow files verified). Extract zero-domain-import leaf package `internal/envelopeguards` imported by `models`, `gateresult`, and `workercontrol`. Widen `runner.DispatchPreflighter` to `Preflight(input DispatchInput) error` validating executable availability, `action.ValidEffortLevels` (`"" | "low" | "medium" | "high" | "xhigh"` after `TrimSpace`/`ToLower`), and `BuildCommand(DispatchInput{Model: input.Model, Effort: input.Effort})`. Retain `outcome_routing.go` + `controller_question.go` behind an explicit documented deprecation boundary rather than deleting 44 active test suites; keep `B127`/`B128` regression guards intact.
- **Rationale:** Non-material scope decision (no `Q###` required): staging `outcome_routing.go` deprecation preserves backward compatibility for custom non-`gate_result_v1` workflows and all 44 contract/unit test suites while bounding risk inside `E44-F04`.

## 3. Subsystem & Contract Specifications

### 3.1 CLI Typed Exit-Code, Atomic Singletons, and Unified Server/Viewer Config Wiring

- **Typed error contract (`internal/cli/cli_error.go`, `cmd/shark/main.go`):**
  - `type ExitError struct { Code int; Err error; Silent bool }` with `Error() string`, `Unwrap() error`, and constructors `NewExitError(code int, err error) *ExitError` / `NewSilentExitError(code int, err error) *ExitError`.
  - Precedence in `cmd/shark/main.go` `handleExecuteError` / `extractExitCode`:
    - `err == nil` → exit `0`.
    - `errors.As(err, &fieldErr)` (`*cli.FieldNotFoundError`) → exit `4`.
    - `repoerr.IsDatabaseFailure(err)` or `errors.Is(err, context.DeadlineExceeded)` or `errors.Is(err, context.Canceled)` → exit `2`.
    - `errors.As(err, &exitErr)` (`*cli.ExitError`) → exit `exitErr.Code` (suppress duplicate stderr line when `Silent == true`; preserve `--json` stdout purity via `cli.ErrorJSON`).
    - Legacy `"exit code <N>: ..."` prefix → parsed `<N>` (kept for compatibility until all callers migrate).
    - Default fallback → exit `1`.
- **Pre-init timeout & unconditional not-found sweep:**
  - All `29` handlers creating `context.WithTimeout` before lazy `cli.Get*Service()` initialize services/DB first (or receive an explicit init context separate from the per-query timeout).
  - All `8` unconditional not-found handlers (`epic.go:253-258`, `epic_helpers.go:869-874,926-931`, `feature_helpers_part02.go:179-184`, `feature_helpers_part03.go:125-130`, `feature_helpers_part04.go:130-141`, `context.go:128-131`, `task_resume.go:64-67`) emit exit `1` `"does not exist"` / `"not found"` **only** when `repoerr.IsNotFound(err)` or `*services.NotFoundError`; all other errors (timeout, DB failure) emit exit `2`.
- **4 `atomic.Pointer[T]` singletons (`internal/cli/`):**
  - `db_global.go` (`atomic.Pointer[dbContainer]`), `services_global.go` (`atomic.Pointer[serviceContainer]`), `observability_global.go` (`atomic.Pointer[observabilityContainer]`), `workflow_global.go` (`atomic.Pointer[workflowContainer]`). Zero `"unsafe"` imports remain under `internal/cli/`.
- **CLI monolith splits (`<= 500` LOC each):**
  - `helpers.go` (1,077 LOC) → 3 files: key/arg helpers (extracting `commands.DetectEntityType` **with existing behavior 100% unchanged**; `KeyService` delegation belongs solely to `E44-F03`), `scopeInterpreter`, JSON `--field`/error helpers.
  - `epic_helpers.go` (1,065 LOC) → 3 files: display/table rendering, JSON DTO builders, mutation/backup/template helpers (zero inline `os.Exit`).
  - `idea.go` (1,007 LOC) → 2 files: Cobra registration/listing, conversion/update handlers — production test stubs (`"E15"`, `"E10-F03"`, `"T-E10-F02-005"`) deleted and `idea_test.go` / `idea_convert_test.go` updated to real service-backed conversion.
- **Unified `cmd/server` & `internal/viewer/server` wiring (note `8561`):**
  - `cmd/server/main.go` and `viewerserver.StartServer` (`server.go:101-104`) resolve `projectroot.FindProjectRoot()` (falling back to `"."` only when empty) and pass `root` into `loadObservabilityConfig`, `observability.InitProviderWithRoot(cfg, root)`, `observability.InitLoggerWithRoot(cfg, root)`, and `viewerserver.Options{ProjectRoot: root}`.
  - Inside `internal/dbinit/config_loader.go`: keep `LoadDatabaseConfig(configPath, defaultDir string, opts LoadConfigOptions) (db.DatabaseConfig, error)` (`opts.FallbackOnLoadError: false` returns default local SQLite on missing file via `config.Manager.Load()` at `manager.go:34-37`, while returning malformed JSON / read / non-object `"database"` errors) and extract pure `ParseDatabaseConfig(cfg *config.Config, configPath string) (db.DatabaseConfig, error)` called by both `LoadDatabaseConfig` and `WireServicesWithConfig`.
  - Inside `internal/viewer/server/wire.go`: retire `loadAuthTokenFileConfig` (`:406-424`, note `8561`) and add `WireServicesWithConfig(db *repository.DB, projectRoot string) (*ServiceContainer, error)`, loading `filepath.Join(projectRoot, ".sharkconfig.json")` **once** via `config.NewManager(cfgPath).Load()` for all 6 project-config readers (`applyTemplateConfigFromConfig`, `cfg.GetAdvanceGuard()`, `tagEnforcementFromConfig`, `claimTTLFromConfig`, `cfg.GetBrowsableFolders()`, and `dbinit.ParseDatabaseConfig(cfg, cfgPath)`; `config.LoadMultiLevelWorkflow` remains separate for legacy workflow-level `template_directory` fallback).
  - Derive the auth-token deny-list **path** string from `dbConfig.AuthTokenFile` (already `os.ExpandEnv`-expanded by `dbinit`): pass `""` when empty or `strings.HasPrefix(dbConfig.AuthTokenFile, "eyJ")` (matching `internal/db/auth.go:22` with **no** pre-check `strings.TrimSpace`), and otherwise pass the configured file **path** (NOT token contents from `db.LoadAuthToken`) to both `ViewerService.WithAuthTokenFile` and `EditService.WithAuthTokenFile`.
  - Error channel: `StartServer` (`server.go:129`, signature unchanged for `X-18`) calls `WireServicesWithConfig(repoDB, projectRoot)`; on error (including malformed `.sharkconfig.json` even when `opts.DB != nil`), `StartServer` calls `closeOwnedListener()` and returns the wrapped error before building routes or closing `opts.Ready`. `WireServices(db, projectRoot)` (and `cmd/server.WireServices`) remains as a backward-compatible wrapper falling back to empty `*config.Config` on load error for existing unit tests.
- **`I-02` consumer handoff (`E44-F01` → `E44-F04`):** Typed `*cli.ExitError` propagation and `atomic.Pointer[T]` container lifecycle defined above are consumed by `shark admin validate-data` and `internal/cli/commands/run_leases.go` pre-claim `Preflight(DispatchInput)` (see `§3.4` for validator and preflight contracts).
- **Test cleanup (note `8572`):** `cmd/shark/main_test.go:30` checks `dbFlag.Value.Set(origVal)` inside `saveAndRestoreDBFlag` `t.Cleanup`.

### 3.2 In-Package SprintService and ViewerService Decomposition and Shared File-Scope Policy

- **`SprintService` (3,818 LOC → 11 cohesive `internal/services/sprint_*.go` files, each `<= 450` LOC):**
  1. `sprint_service.go` (core struct, constructor, wiring setters; ~299 LOC)
  2. `sprint_crud.go` (CRUD & lifecycle; ~419 LOC)
  3. `sprint_assignment.go` (entity assignment incl. `resolveEntityTypeAndID`; ~381 LOC)
  4. `sprint_backlog.go` (backlog queries/views; ~330 LOC)
  5. `sprint_workflow.go` (workflow index & status sets; ~331 LOC)
  6. `sprint_selection.go` (`GetNextTask` & eligibility; ~374 LOC)
  7. `sprint_reorder.go` (reorder queue helpers; ~248 LOC)
  8. `sprint_bulk_add.go` (bulk add operations; ~290 LOC)
  9. `sprint_goal_review.go` (goal review & close; ~284 LOC)
  10. `sprint_capacity.go` (capacity calculations; ~156 LOC)
  11. `sprint_readiness.go` (readiness service, scoring kernel, `PlanSprint` — split into 2 files if >450 LOC; ~270–310 LOC each)
  - **Repository injection:** Replace `repository.NewTaskRepository(s.db)` inside `batchLookupExternalTasks` (`sprint_service.go:3151`) with injected narrow `SprintExternalTaskLookupRepo` interface wired in CLI & Viewer constructors.
- **`ViewerService` (2,685 LOC → 9 cohesive `internal/services/viewer_*.go` files, each `<= 450` LOC):**
  1. `viewer_service.go` (errors & repo interfaces; ~200 LOC)
  2. `viewer_types.go` (DTOs & sprint interfaces; ~346 LOC)
  3. `viewer_core.go` (constructor, builders, tags; ~194 LOC)
  4. `viewer_sprint.go` (sprint viewer reads; ~194 LOC)
  5. `viewer_summary.go` (summary & enrichment; ~198 LOC)
  6. `viewer_hierarchy.go` (hierarchy build; ~304 LOC)
  7. `viewer_hierarchy_filter.go` (tag-filter & pruning; ~282 LOC)
  8. `viewer_entity_reads.go` (entity-key reads; ~437 LOC)
  9. `viewer_browse.go` (FeatureTasks/Recent/WorkflowMeta + folder browsing; ~245–285 LOC each, split if >450 LOC)
- **Shared `file_scope_policy.go` (note `8562`):**
  - Centralize `checkPreflightScope(root, rootCanon, relPath string, mode fileScopeMode) error` and `verifyCanonicalScope(root, rootCanon, resolvedPath string, mode fileScopeMode) error` used by both `viewer_file_scope.go` and `edit_service.go`.
  - Both read and write paths enforce `absRoot` **AND** `rootCanon` containment (protecting symlinked roots) plus `resolveDeniedPaths`. Write mode additionally enforces `isAllowedWriteExtension`.
- **Preserved external contracts:** All exported `SprintService`, `ViewerService`, `/api/v1/viewer/*` JSON shapes, `X-16` sprint analytics (`e43_f02_analytics_test.go`), and `X-17` `FeatureTasks()` (`e43_interactions_test.go`) remain unchanged.

### 3.3 Consolidated Aggregate Transitions, Set-Oriented Cascade Hierarchy, and Workflow Status Queries

- **Parent-reopen & transition retirement matrix (sole coordinator: `AggregateMutationCoordinator`):**

| Legacy Symbol / Path | Disposition | Notes |
|---|---|---|
| `cascadeParentReopens` (`cascade_reopen.go:183-398`) | Retired | `len(terminalSet) > 0` guard (`:444-456`) ported to `AggregateMutationCoordinator.resolveReopenTargetTx`. |
| `legacyMaybeReopenParentFeature` (`task_service_transition.go:306-348`) | Retired | Replaced by coordinator-backed task creation/transition tests. |
| `refreshLegacyTaskTransition` (`task_service_transition.go:204-219`) & `refreshLegacyTaskDependents` (`task_dependency_aggregate.go:138-152`) | Retired | Unreachable in all production CLI/Viewer wiring. |
| `deriveFeatureProgressStatus` (`aggregate_policy.go:51-82`) | Kept (fixed) | Hardcoded `models.FeatureStatusCompleted` (`:58,70`) replaced with `featureWorkflow.IsCompletionTerminalStatus(string(feature.Status))` (NOT `IsTerminalStatus`). Progress refresh reopens **only** the canonical completion terminal at `< 100%` and preserves all other terminal statuses (`cancelled`, `wont_fix`, manual `archived`). |
| `SetCascadeDeps`, `maybeReopenParentFeature`, `maybeReopenParentEpic` | Retired | Shared types (`cascadeTrigger`, `buildAutoReopenNotes`, `levelWorkflow`) move to `< 120`-LOC `aggregate_reopen_types.go`. |

- **Set-oriented cascade hierarchy (`PlanHierarchyService.DescribeDispatchableChildren`):**
  - Signature: `DescribeDispatchableChildren(ctx context.Context, entityType, key string) (CascadeChildrenState, error)`.
  - Uses `planhierarchy.Repository.ReadDirectChildren` (1 SQL query, already handling leaf `action:cascade` parents via `readLeafParent`). Preserves `shark run`'s non-claim-filtering child dispatch semantics and returns `(CascadeChildrenState{}, nil)` for leaf entities.
  - Updates `internal/cli/commands/run_session_prepare.go:47` (and `run_preflight.go`, `controller_cascade.go` call sites) to `cli.GetPlanHierarchyService()`; deletes `internal/services/cascade_service.go` and `cli.GetCascadeService()`.
- **Zero raw SQL in `internal/taskcreation/`:**
  - `creator.go:304-309`: replace `insertTaskHistory` with `EntityHistoryRepository.CreateTx`; narrow `Creator.historyRepo` to `EntityHistoryTxCreator`.
  - `keygen.go:109`: replace `SELECT key FROM tasks WHERE key LIKE ? ORDER BY key DESC LIMIT 1` with `TaskRepository.MaxKeyByPrefixTx(ctx, tx, prefix)`, wrapping errors with dual `%w: %w` (`repoerr.ErrDatabaseFailure, err`).
- **Canonical completion-terminal query (`internal/workflow/service.go`):**
  - Add `(*Service).CompletionTerminalStatus() (string, error)` and `(*Service).IsCompletionTerminalStatus(status string) (bool, error)` in `internal/workflow/service_completion.go` (leaving `794`-LOC `internal/workflow/service.go` untouched): route-based (`HasSteps()`) delegates directly to `s.ArchiveTerminalStatus()` (matching `validateTerminalProgressExclusion` at `internal/config/workflow/validator.go:296-319`); legacy `status_flow` (`O3`) returns the first `_complete_` status in declaration order without `ExcludeFromProgress`, falling back to `s.ArchiveTerminalStatus()`.
  - On `*config.NoCandidateError`, `IsCompletionTerminalStatus` returns `(false, nil)`; on `*config.AmbiguousSelectionError`, it returns the error; otherwise it returns `(strings.EqualFold(s.NormalizeStatus(status), s.NormalizeStatus(canonical)), nil)`.
  - Both existing preservation tests (`TestDeriveFeatureProgressStatus_Boundaries/other_terminal_feature_is_preserved` and `TestFeatureProgressService_RecalculateAndSetProgress_StatusDerivation/preserves_manual_terminal_archived`) **must pass unchanged**, plus a new custom route-based workflow test with renamed completion status (`"shipped"`, `terminal: true, primary: true`) alongside `"cancelled"` (`terminal: true, exclude_from_progress: true`) proving `"shipped"` reopens at `< 100%` while `"cancelled"` stays `"cancelled"`.
- **Hardcoded workflow statuses (`14` production service files — completion vs terminal audit):**
  - **Canonical completion terminal (`CompletionTerminalStatus()` / `IsCompletionTerminalStatus`, NEVER `IsTerminalStatus`):** `aggregate_policy.go:58,70`, `completion_route.go:17`, `feature_completion_atomic.go:57,75,76,134`, `feature_service_completion.go:265,274,278,294,312,329,350`, `epic_service_crud.go:204,223,246,256`, `epic_service_helpers.go:191,198,228,244,250`, and `task_query_service.go:79` (`!filters.ShowAll` default hide).
  - **Phase / role / initial / blocked / aggregation queries:** review-ready counts (`epic_service_crud.go:205`, `epic_service_helpers.go:191,198`, `feature_service_completion.go:265,274`) → `taskWf.GetStatusesByPhase("review")` (with config-absent fallback `[]string{"ready_for_review"}` when empty per `O1` to preserve `b115_feature_completion_test.go`); default creation status (`epic_service_helpers.go:73`, `feature_service_progress_create.go:161`) → `wf.GetInitialStatusString()`; blocked filter (`task_query_service.go:75`) → `taskWf.IsBlockedStatus(...)`; completion metadata (`resume_service.go:374`, `O4`) → `taskWf.IsCompletionTerminalStatus(...)` or `GetStatusMetadata(...).Phase == "review"` (NOT `IsTerminalStatus`, so `"cancelled"` tasks keep `CompletionMeta == nil`); happy-path transition (`display_service.go:301`) → exclude `IsParkingStatus`, `IsBlockedStatus`, and `ExcludeFromProgress` terminals (with nil-workflow fallback); bug triage target (`bug_service.go:523,528`) → non-parking development/triage transition from `GetInitialStatusString()` (fallback `"triaged"` when unconfigured); epic base-commit stamp (`epic_base_commit.go:49,158`) → `epicWf.PrimaryAggregationStatus()` (fallback `"active"` on `*config.NoCandidateError` or nil workflow).
  - **Documented exemptions:** nil-workflow fallbacks in `epic_analytics_service.go:95,101` (`featureWorkflow == nil`) and `sprint_analytics_service.go:291` (`s.workflowSvc == nil`), config-absent defaults in `sprint_service.go` and `sprint_atomic_tx.go`, and fixed non-workflow `Idea` statuses.
- **`KeyService.Parse` widening (`internal/keys/service.go`), digit-leading slugs & Shipped-Consumer Re-Verification (`state-space-coverage.md`):**
  - Add `EntityTypeTechDebt EntityType = "tech_debt"` (`TD-###`, `ParsedKey.TechDebtNum`), `EntityTypeIdea EntityType = "idea"` (`I-YYYY-MM-DD-##`, `ParsedKey.IdeaDate`, `ParsedKey.IdeaNum`), `Parse` branches, and `Format` cases reusing regexes from `internal/keys/validation.go:28-30,229-248`.
  - Update all 5 slugged key patterns (`epicSlugPattern`, `featureFullSlugPattern`, `featureSuffixSlugPattern`, `taskFullSlugPattern`, `taskShortSlugPattern` at `internal/keys/service.go:88-100`) from `(?:-([A-Z](?:[A-Z0-9-]*[A-Z0-9])?))?$` to `(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$` while preserving `Parse` specificity (`taskFull > taskShort > featureFull > featureSuffix > epic`), so `E07-2fa-login` → `epic`, `F01-2fa` → `feature`, `E07-F01-2fa` → `feature`, `E07-F01-001-2fa` → `task`, `T-E07-F01-001-2fa` → `task`, and `E07-F01-001` → `task`, while `E07-`, `E07--foo`, and `E07-foo-` remain `unknown`.

| Shipped Consumer Caller Path | Owning Feature | Required Behavior / Affected Contract | Regression Test Obligation |
|---|---|---|---|
| `commands.DetectEntityType` (extracted from `helpers.go:742` in `E44-F01` unchanged; delegated here) | `E44-F03` | Sole owner of switching `commands.DetectEntityType` to 1-line delegation (`string(keys.NewKeyService().DetectEntityType(key))`) after widening + digit-leading slug fix | Expand `TestDetectEntityType_ParityWithKeyService` (`e18_dispatch_gaps_test.go:141`) covering all 9 entity types, all 5 digit-leading slug shapes, and malformed hyphen rejections |
| `SprintService.resolveEntityTypeAndID` (`internal/services/sprint_*.go`, orig `:736-773`) | `E19` / `E44-F02` | Add `EntityTypeTechDebt` to `byType` lookup; **changed error message** for `I-YYYY-MM-DD-##` from `"unsupported entity type \"unknown\" for sprint assignment"` (pre-widening) to `"unsupported entity type \"idea\" for sprint assignment"` (post-widening diagnostic improvement) | Sprint assignment unit tests for `TD-###` and rejected `I-YYYY-MM-DD-##` asserting the `"idea"` message |
| `sprint_admission_service.isStandaloneAdmissionEntityKey` (`:220-226`) | `E19` | Accept `TD-###` standalone admission; keep `I-YYYY-MM-DD-##` excluded if non-admissible | Standalone admission regression test for `TD-###` & `I-YYYY-MM-DD-##` |
| `keys.ClassifyQuestionLinkTarget` (`internal/keys/link_target.go:16-37`) | `E39` | `Idea` remains rejected as invalid question link target; `TechDebt` classified per existing contract | `link_target_test.go` covering `TD-###` and `I-YYYY-MM-DD-##` |
| `gateresult.Validate` / `ValidateRole` (`internal/gateresult/{gateresult,role}.go`) | `E38` / `E40` | Normalization only (`KeyService.Normalize` for syntactic self-target comparison: `TD-001` → `"TD-001"`, `I-2026-01-02-01` → `"I-2026-01-02-01"`); entity-type/workflow rejection stays in `gatepersist` | `gateresult` self-target normalization test for `TD-###` & `I-YYYY-MM-DD-##` |
| `gatepersist.kickbackEntityType` (`internal/gatepersist/kickback.go:59-70`) | `E38` / `E40` | Explicitly reject non-workflow `models.EntityTypeIdea` (`"idea"`); allow workflow-governed `models.EntityTypeTechDebt` (`"tech_debt"`) | Kickback rejection test for `I-YYYY-MM-DD-##` and workflow check for `TD-###` |

- **Excluded `KeyService` Callers Log (`skills/quality/workflows/state-space-coverage.md`):**
  1. `commands.ParseScope` (`internal/cli/commands/helpers_scope.go:231`) — compares `== keys.EntityTypeQuestion` only; other types follow existing positional scope parsing.
  2. `template.keyParser` (`internal/config/template/helpers.go:18`) — reads `EpicNum` / `FeatureNum` on hierarchical keys only (`TD-###` and `I-YYYY-MM-DD-##` leave both empty).
  3. `viewer.Handler` (`internal/api/viewer/handler.go:515`) — compares `DetectEntityType(...) == keys.EntityTypeQuestion` only.
  4. `viewer.MutationHandler` (`internal/api/viewer/mutation_handler.go:486`) — compares `DetectEntityType(...) == keys.EntityTypeQuestion` only.
  5. `viewer.MutationService` (`internal/api/viewer/mutation_service.go:254`) — compares `DetectEntityType(...) == keys.EntityTypeQuestion` only.

- **`ForceClaim` empty-`RETURNING` test (note `8570`):** Add a `BEFORE INSERT RAISE(IGNORE)` trigger test in `internal/repository/claim/claim_repository_test.go` verifying `ForceClaim` returns wrapped `sql.ErrNoRows` instead of `(nil, nil)`.

### 3.4 Bundle Validation, Shared Envelope Bounds, and Runner Preflight/Outcome Contracts

- **`internal/sharkdata/` 5-file split (from `embed.go` 1,553 LOC):**
  1. `embed_fs.go` (~274 LOC): `//go:embed`, `Init`/copy/resolve helpers
  2. `validate_core.go` (~361 LOC): `ValidationReport`, `Validate`, directory orchestration
  3. `validate_workflow.go` (~315 LOC): `expectedWorkflowFiles` (adding `"question.yaml"` so all 8 workflow YAMLs — `epic`, `feature`, `task`, `bug`, `change`, `tech-debt`, `question`, `sprint` — are checked), `validateWorkflowYAML`, `validateWorkflowAgentRefs`
  4. `validate_templates.go` (~280 LOC): prompt/skill/agent include & status-literal checks
  5. `validate_refs.go` (~312 LOC): cross-reference & override checks
  - Deduplicate `includeDirectivePattern` (`templates/includes.go:34`), `defaultSharkDataDirName` (`templates/orchestrator_renderer.go:23`), and align `expectedWorkflowFiles` with `config/workflow/yaml_loader.go:21-33`.
- **Shared leaf package `internal/envelopeguards/` (zero Shark domain imports, cycle-free):**
  - Exported constants: `SummaryMaxBytes = 1000`, `PointerMaxBytes = 2048`, `IdentityMaxBytes = 256`, `MaxCollectionItems = 100`, `MaxPayloadBytes = 256 * 1024`.
  - Exported helpers: `CredentialLabelPatterns`, `ForbiddenSubstrings`, bounded-text validator, and duplicate-JSON-key scanner.
  - Consumers: `internal/models/question.go:30-39`, `internal/gateresult/{gateresult,text}.go`, and `internal/workercontrol/envelope.go`.
- **Widened `runner.DispatchPreflighter` (note `8584`):**
  - Signature: `Preflight(input DispatchInput) error` (`internal/runner/dispatcher.go:69-71`).
  - Validates: (1) local binary availability via `lookPath` (`claude` / `codex`), (2) normalized `input.Effort` (`strings.ToLower(strings.TrimSpace(input.Effort))`) is either `""` or in `action.ValidEffortLevels` (`low`, `medium`, `high`, `xhigh`), and (3) `d.BuildCommand(DispatchInput{Model: input.Model, Effort: input.Effort})` succeeds (rejecting NUL bytes and unquotable inputs).
  - Updated callers: `ClaudeDispatcher`, `CodexDispatcher`, `internal/cli/commands/run_leases.go:159-170` (passing `runner.DispatchInput{Model: action.Model, Effort: action.Effort}`, preserving `routeDiagnosticText` credential redaction), `internal/runner/dispatcher_preflight_test.go`, and `internal/cli/commands/b108_lease_execution_test.go:106`.
- **Formal `outcome_routing.go` deprecation boundary & `B127`/`B128` guards:**
  - Add formal deprecation boundary doc comments in `internal/runner/outcome_routing.go` marking non-`gate_result_v1` line-scanned outcome parsing (`RECOMMENDED OUTCOME:` and trailing JSON outcome objects) as deprecated-for-new-workflows while preserving shipped legacy `spawn_agent` steps (17 of 32), existing `internal/runner/` and `tests/contracts/` test suites, and all 3 active `guardedTransitionOptions` callers (`controller_advance.go:48`, `controller_cascade.go:230`, `controller_spawn_result.go:302`). In `internal/runner/controller_question.go`, document `QUESTION_RESPONSE_JSON:` as the active Question-entity handoff boundary (not for non-Question workflows).
  - Keep `B127` (`codex_dispatcher_test.go`) and `B128` (`b128_feature_rework_test.go`) regression tests green untouched (both already `resolved` in PR #338, `e3337845`).

## 4. Data Model & Integration Approach

- **No database schema changes:** `E44` executes zero schema migrations and consumes `E43`'s Schema `v37` (`CurrentSchemaVersion = 37`), `entity_history`, `dbinit.LoadDatabaseConfig`, and `repoerr` contracts as delivered under `X-15` (PR #343 & PR #345).
- **Intra-epic wiring (`E44-interaction-map.md`, all `live`):**
  - `I-01` (`E44-F01` → `E44-F02`, `E44-F03`): typed `*cli.ExitError`, post-init timeouts, `atomic.Pointer[T]` singletons, `helpers.go` (`DetectEntityType`), `cmd/server`/`wire.go` single config load (§3.1).
  - `I-02` (`E44-F01` → `E44-F04`): typed CLI exit-code propagation & singleton lifecycle (§3.1) consumed by `shark admin validate-data` and `run_leases.go` pre-claim preflight (§3.4).
  - `I-03` (`E44-F02` → `E44-F03`): decomposed `sprint_*.go` / `viewer_*.go` files and shared `file_scope_policy.go` seams (§3.2).
  - `I-04` (`E44-F03` → `E44-F04`): widened `KeyService.Parse` (incl. `gatepersist` rejecting `idea`) and `PlanHierarchyService.DescribeDispatchableChildren` in `shark run` (§3.3).
- **Cross-epic integrations (`E44-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`):**
  - `X-15` (`E43` → `E44`, `assigned`): consumed by `E44-F01`–`E44-F03`, closed under `X-15-E44-persistence-consumer-contract-coverage`.
  - `X-18` (`E44` → `E45`, `assigned`): produced by `E44-F01` and `E44-F02` (§3.1, §3.2); consumer deferred to `E45` decomposition (`E45` is `draft` with `0` features) under `X-18-E45-viewer-spa-consumer-coverage`.
  - Preserved: `X-06`–`X-14` (`make test-bench`), `X-16` (`e43_f02_analytics_test.go`), `X-17` (`e43_interactions_test.go`).

## 5. Migration, Sequencing & Quality Invariants

- **Execution order:** `E44-F01` (`size: 5`) → `E44-F02` (`size: 5`) → `E44-F03` (`size: 5`) → `E44-F04` (`size: 3`). Zero cycles and zero reverse build-order dependencies.
- **Unresolved decisions:** None material requiring a linked `Q###` Question. In-package `internal/services/` decomposition (ADR-004) and staged `outcome_routing.go` deprecation (ADR-007) are recorded above with rationale.
- **Dual-backend verification:** All `X-15` consumer contract tests run cleanly against both pure-Go SQLite (`modernc.org/sqlite`) and `sqld 0.24.32` (`make test-sqld`) with `0` skipped tests.
- **Quality gate invariants:** `make fmt && make lint && make lint-sqld && make test && make test-sqld && make test-bench` and `make check-file-length BASELINE=<base>`; every new/refactored `.go` file `<= 500` LOC, `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, `0` new `//nolint` directives.
