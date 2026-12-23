---
feature_key: E44-F01
epic_key: E44
title: CLI Decoupling, Exit-Code Unification & Singleton Modernization — Specification
last_updated: 2026-12-23
---

# E44-F01 Specification: CLI Decoupling, Exit-Code Unification & Singleton Modernization

## Upstream Context & Critical-Path Guard

- **Business context & epic goals:** See [epic.md](../epic.md) §1–§2 (#1, #5) and §6 (`UAT-01`, `UAT-05`).
- **System architecture & ADRs:** See [architecture.md](../architecture.md) §1, §2 (ADR-001, ADR-002, ADR-003), and §3.1.
- **Research report & verified inventory:** See [research-report.md](research-report.md) (schema v2, `rigor: complex`).
- **Schema boundary:** **Zero database schema changes, zero new tables, zero new migrations.** `CurrentSchemaVersion` remains `37` (`E43` `X-15`).
- **Product critical-path guard (advisory — missing files do not block):**
  - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
  - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
  - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
  - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Requirements

Incremental over [epic.md](../epic.md) §2 #1/#5, §6 `UAT-01`/`UAT-05`, and [uat-plan.md](../uat-plan.md) `UAT-01`/`UAT-05`.

### Functional Requirements

- **REQ-F-001 (Typed `*cli.ExitError` & Central Exit-Code Classification — `CONTRACT-F01-001`):**
  Define `ExitError{Code int; Err error; Silent bool}` with `Error() string`, `Unwrap() error`, `NewExitError(code int, err error) *ExitError`, and `NewSilentExitError(code int, err error) *ExitError` in `internal/cli/cli_error.go`. Update `extractExitCode` and `handleExecuteError` in `cmd/shark/main.go` to classify errors per the closed table below while preserving `--json` stdout purity (`X-08`: when `Silent == true`, suppress duplicate stderr/stdout output because the handler already emitted via `cli.Error` / `cli.ErrorJSON`; guard all `cli.Info` hints with `!cli.GlobalConfig.JSON`). Also check `dbFlag.Value.Set(origVal)` cleanup error via `t.Errorf` in `cmd/shark/main_test.go:30` (`saveAndRestoreDBFlag`, note `8572`).

  **Closed Exit-Code Classification Table (`state-space-coverage.md`):**

  | Value | Meaning | Entry Transitions | Exit Transitions | Terminal / No-Exit Marker | Invalid-Transition List | Failure / Recovery Behavior |
  |---|---|---|---|---|---|---|
  | `0` | Success (`err == nil`) | `RunE` returns `nil` | Process exits `0` | Terminal (no exit transition) | Returning non-nil `err` must not emit `0`; `--json` stdout must not carry error text | `PersistentPostRunE` records metrics, flushes OTel, and closes DB |
  | `1` | Business error or genuine not-found | `repoerr.ErrNotFound`, `*services.NotFoundError`, `*cli.ExitError{Code: 1}`, or unclassified non-DB/non-timeout fallback | Process exits `1` | Terminal (no exit transition) | Must not emit `1` for `repoerr.ErrDatabaseFailure`, `context.DeadlineExceeded`, `context.Canceled`, or `*cli.FieldNotFoundError` | `cli.Execute()` runs error-path metrics/shutdown/`CloseDB()`; `Silent: true` prevents duplicate JSON stdout |
  | `2` | Database, timeout, cancellation, or system error | `repoerr.IsDatabaseFailure(err)`, `context.DeadlineExceeded`, `context.Canceled`, or `*cli.ExitError{Code: 2}` | Process exits `2` | Terminal (no exit transition) | Must never map timeout/DB errors to `"does not exist"` or exit `1` | `cli.Execute()` flushes metrics/OTel and closes DB; caller receives exit `2` for retry/ops triage |
  | `3` | Invalid arguments, validation, or invalid-state rule violation | `*cli.ExitError{Code: 3}` or conflict/validation markers in `classifyCommandError` | Process exits `3` | Terminal (no exit transition) | Must not override `repoerr.IsDatabaseFailure` or timeout precedence | `cli.Execute()` runs cleanup; user corrects flags/state and re-invokes |
  | `4` | Missing JSON `--field` path | `errors.As(err, &fieldErr)` (`*cli.FieldNotFoundError`) | Process exits `4` | Terminal (no exit transition) | Must never be shadowed by `*cli.ExitError` or default fallback `1` | Checked first in `handleExecuteError`; emits `ErrCodeNotFound` JSON in `--json` mode |

- **REQ-F-002 (Zero `os.Exit` Across `19` Command Files & `<= 500`-LOC Compliance):**
  Replace all `75` direct `os.Exit(` calls across the `19` production files listed in [research-report.md](research-report.md) §1 with returned `*cli.ExitError` / `handleServiceError(err, entityType, key) error` so `cli.Execute()` (`internal/cli/root.go:125-150`) always runs error-path metrics, OTel shutdown, and `CloseDB()`. Split touched grandfathered files `change.go` (651 LOC → `change.go` + `change_helpers.go` `<= 450` LOC) and `workflow_validate_actions.go` (506 LOC → `workflow_validate_actions.go` + `workflow_validate_helpers.go` `<= 480` LOC), and keep `next.go` (477 LOC) `<= 500` LOC.
- **REQ-F-003 (Post-Init `context.WithTimeout` Across `29` Handlers & `8` Not-Found Classifiers — `CONTRACT-F01-002`, Note `9761`):**
  Across all `29` pre-init command handlers listed in [research-report.md](research-report.md) §2 (leaving non-GetDB/init-specific sites `init.go:88`, `run_leases.go:268`, and `run_session.go:67` unchanged), initialize the handler's service / lazy DB connection **before** starting `context.WithTimeout` (using injectable service getters in tests so unit tests never touch `cli.GetDB`, while production lazy DB/migration init runs outside the 30s query timer and surfaces DB init errors as exit `2`). Replace all `8` unconditional not-found blocks (`epic.go:253`, `epic_helpers.go:869,926`, `feature_helpers_part02.go:179`, `feature_helpers_part03.go:125`, `feature_helpers_part04.go:130`, `context.go:128`, `task_resume.go:64`) with `classifyCommandError(err, entityType, key)` checking `repoerr.IsDatabaseFailure` / `context.DeadlineExceeded` / `context.Canceled` → exit `2` **first**, genuine `repoerr.IsNotFound` / `*services.NotFoundError` / `"not found"` / `"does not exist"` → exit `1` (`!cli.GlobalConfig.JSON`-guarded `cli.Info`), conflict/validation → exit `3`, default → exit `2`.
- **REQ-F-004 (`atomic.Pointer[T]` Singletons & `services_global.go` Split):**
  Migrate `internal/cli/{db,services,observability,workflow}_global.go` from `unsafe.Pointer` to stdlib `atomic.Pointer[T]` (`0` `"unsafe"` imports in production files under `internal/cli/`), preserving all exported `Get*`, `CloseDB`, and `Reset*` signatures. Split `services_global.go` (918 LOC) into `services_global.go`, `services_task_accessors.go`, and `services_domain_accessors.go` (`<= 450` LOC each).
- **REQ-F-005 (`helpers.go`, `epic_helpers.go`, and `idea.go` Monolith Decomposition & Stub Removal):**
  - Split `helpers.go` (1,077 LOC) → `helpers.go`, `helpers_scope.go`, `helpers_error.go` (`<= 450` LOC each), keeping `commands.DetectEntityType` behavior **100% unchanged** (`E44-F03` owns `KeyService` delegation).
  - Split `epic_helpers.go` (1,065 LOC) → `epic_display_helpers.go`, `epic_json_helpers.go`, `epic_mutation_helpers.go` (`<= 450` LOC each) returning typed errors with `0` `os.Exit`.
  - Split `idea.go` (1,007 LOC) → `idea.go`, `idea_convert.go` (`<= 450` LOC each), deleting production-compiled test stubs (`convertIdeaToEpic` `"E15"`, `convertIdeaToEpicWithKey`, `convertIdeaToFeature` `"E10-F03"`, `convertIdeaToFeatureWithKey`, `convertIdeaToTask` `"T-E10-F02-005"`, `priorityPtr`, `ideaConvertRepo` at `:472-631,728-734`) and rewriting `idea_convert_test.go` against real production `runIdeaConvert*` handlers with mocked services.
- **REQ-F-006 (`cmd/server` & `viewerserver.StartServer` `projectroot` Alignment):**
  Resolve `root, _ := projectroot.FindProjectRoot()` (falling back to `"."` only when empty) in `cmd/server/main.go` and `internal/viewer/server/server.go:101-104` (`StartServer`), passing `root` to `loadObservabilityConfig(root)`, `observability.InitProviderWithRoot(cfg, root)`, `observability.InitLoggerWithRoot(cfg, root)`, and `viewerserver.Options{ProjectRoot: root}`.
- **REQ-F-007 (`dbinit.ParseDatabaseConfig` & `WireServicesWithConfig` Single Project-Config Load, Note `8561`):**
  Extract pure `dbinit.ParseDatabaseConfig(cfg *config.Config, configPath string) (db.DatabaseConfig, error)` in `internal/dbinit/config_loader.go` (reused by `dbinit.LoadDatabaseConfig(configPath, defaultDir, LoadConfigOptions{FallbackOnLoadError: false})`). Retire `loadAuthTokenFileConfig` (`internal/viewer/server/wire.go:406-424`) and add `WireServicesWithConfig(db *repository.DB, projectRoot string) (*ServiceContainer, error)` loading `filepath.Join(projectRoot, ".sharkconfig.json")` **once** via `config.NewManager(cfgPath).Load()` across all 6 project-config readers (`applyTemplateConfigFromConfig`, `cfg.GetAdvanceGuard()`, `tagEnforcementFromConfig`, `claimTTLFromConfig`, `cfg.GetBrowsableFolders()`, `dbinit.ParseDatabaseConfig`; `config.LoadMultiLevelWorkflow` remains separate for legacy workflow-level `template_directory` fallback). Derive the auth-token deny-list **path** string from `dbConfig.AuthTokenFile` (pass `""` when empty or `strings.HasPrefix(val, "eyJ")` with no pre-check `TrimSpace`, matching `internal/db/auth.go:22`; pass the path — never token contents from `db.LoadAuthToken` — to `ViewerService.WithAuthTokenFile` and `EditService.WithAuthTokenFile`). On `mgr.Load()` or `ParseDatabaseConfig` failure (including malformed JSON when `opts.DB != nil`), `StartServer` calls `closeOwnedListener()` and returns the wrapped error before route setup or closing `opts.Ready`. Keep `WireServices(db, projectRoot)` (and `cmd/server.WireServices`) as a backward-compatible fallback wrapper for existing tests.

### Non-Functional Requirements

- **NFR-001 (Code limits & lint):** Every touched/new production `.go` file is `<= 500` LOC (`make check-file-length BASELINE=<base>`), `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, `0` new `//nolint` directives.
- **NFR-002 (`--json` stdout purity, `X-08`):** Error paths under `--json` emit exactly one valid JSON object on stdout and zero human hint lines.
- **NFR-003 (Test isolation & dual-backend safety):** CLI command unit tests use mocked services (never live DBs); `X-15` contract tests run cleanly on isolated temp/`:memory:` SQLite and `sqld 0.24.32` with `0` skips.
- **NFR-004 (Secret safety):** Auth-token deny-list errors never echo raw inline tokens or token contents.

### Acceptance Criteria

- **AC-01 (`REQ-F-001`):** `handleExecuteError` / `extractExitCode` returns exact codes `0, 1, 2, 3, 4` per the closed table, suppresses duplicate output when `Silent == true`, preserves `--json` stdout purity, and `saveAndRestoreDBFlag` (`cmd/shark/main_test.go:30`) checks cleanup errors.
- **AC-02 (`REQ-F-002`):** Static AST/text scan finds `0` `os.Exit(` calls in production files under `internal/cli/commands/`; `cli.Execute()` runs cleanup on error paths; `change.go`, `workflow_validate_actions.go`, and `next.go` are all `<= 500` LOC.
- **AC-03 (`REQ-F-003`):** All `29` command handlers initialize services/DB before `context.WithTimeout`; all `8` formerly unconditional not-found handlers emit exit `2` for injected DB failure / `context.DeadlineExceeded` / `context.Canceled` and exit `1` only for genuine not-found (incl. `runEpicGet` note `9761`).
- **AC-04 (`REQ-F-004`):** Static scan finds `0` `"unsafe"` imports / `unsafe.Pointer` references in production files under `internal/cli/`; concurrent `Get*`/`Reset*` tests pass with `-race`; `services_global*.go` files are each `<= 450` LOC.
- **AC-05 (`REQ-F-005`):** `helpers*.go`, `epic_*_helpers.go`, and `idea*.go` are each `<= 450` LOC; `commands.DetectEntityType` behavior is unchanged; zero `"E15"`, `"E10-F03"`, or `"T-E10-F02-005"` stubs remain in `internal/cli/commands/` production code; `idea_convert_test.go` passes against real `runIdeaConvert*` handlers.
- **AC-06 (`REQ-F-006`):** `cmd/server` `loadObservabilityConfig(root)` and `viewerserver.StartServer` resolve `projectroot.FindProjectRoot()` (falling back to `"."` when empty) and pass `root` to observability and `WireServicesWithConfig`.
- **AC-07 (`REQ-F-007`):** `dbinit.ParseDatabaseConfig` parses `"database"` from an already-loaded `*config.Config`; `WireServicesWithConfig` loads `.sharkconfig.json` once across all 6 project-config readers; `loadAuthTokenFileConfig` is deleted; malformed JSON fails `StartServer` before closing `opts.Ready` while missing config loads cleanly; `WithAuthTokenFile` receives the path string (not token contents, no pre-`"eyJ"` `TrimSpace`); `WireServices` wrapper keeps existing unit tests green.

### Out of Scope

- `commands.DetectEntityType` delegation to `keys.KeyService` (`E44-F03`).
- `SprintService` / `ViewerService` decomposition and `file_scope_policy.go` (`E44-F02`).
- `DispatchPreflighter` `Effort` validation and `sharkdata` split (`E44-F04`).
- Viewer SPA modularization and strict CSP (`E45`).

## Architecture

### Internal Contracts

- **`CONTRACT-F01-001` (`internal/cli/cli_error.go`, `cmd/shark/main.go`):** `ExitError{Code int; Err error; Silent bool}`, `NewExitError`, `NewSilentExitError`, `handleExecuteError(err error) int`, `extractExitCode(err error, fallback int) int`. Contract test: `cmd/shark/main_test.go#TestHandleExecuteError_ExitErrorAndDatabaseClassification`.
- **`CONTRACT-F01-002` (`internal/cli/commands/helpers_error.go`):** `classifyCommandError(err error, entityType, key string) error` and `handleServiceError(err error, entityType, key string) error` (never calling `os.Exit`, checking DB/timeout errors before not-found). Contract test: `internal/cli/commands/helpers_error_test.go#TestClassifyCommandError_NotFoundVsTimeoutAndDB`.

### File Modification & Creation Inventory

- **Modify:** `internal/cli/cli_error.go`, `internal/cli/db_global.go`, `internal/cli/services_global.go`, `internal/cli/observability_global.go`, `internal/cli/workflow_global.go`, `cmd/shark/main.go`, `cmd/shark/main_test.go`, `cmd/server/main.go`, `cmd/server/main_test.go`, `internal/dbinit/config_loader.go`, `internal/dbinit/config_loader_test.go`, `internal/viewer/server/server.go`, `internal/viewer/server/server_test.go`, `internal/viewer/server/wire.go`, `internal/viewer/server/wire_helpers.go`, `internal/viewer/server/wire_auth_token_test.go`, all `19` `os.Exit` command files, remaining pre-init timeout command files (`change_card_commands.go`, `claim.go`, `progress.go`, `status_advance.go`, `status_resume.go`, `task_get.go`, `validate.go`), `internal/cli/commands/idea.go`, `idea_test.go`, `idea_convert_test.go`, `helpers_test.go`, `context_test.go`.
- **Create:** `internal/cli/cli_error_test.go`, `internal/cli/services_task_accessors.go`, `internal/cli/services_domain_accessors.go`, `internal/cli/commands/helpers_scope.go`, `internal/cli/commands/helpers_error.go`, `internal/cli/commands/helpers_error_test.go`, `internal/cli/commands/epic_display_helpers.go`, `internal/cli/commands/epic_mutation_helpers.go`, `internal/cli/commands/epic_mutation_helpers_test.go`, `internal/cli/commands/idea_convert.go`, `internal/cli/commands/change_helpers.go`, `internal/cli/commands/workflow_validate_helpers.go`, `internal/cli/commands/exit_code_sweep_test.go`, `tests/contracts/e44_interactions_test.go`, `tests/contracts/e44_f01_x15_consumer_test.go`, `tests/contracts/e44_f01_x15_sqld_test.go`.

### Integration & Decisions

Follows `architecture.md` ADR-001, ADR-002, ADR-003, and §3.1 verbatim. No unresolved material `Q###` questions remain; `WireServicesWithConfig` preserves `WireServices` for backward test compatibility while closing note `8561`.

## Cross-feature interactions

- **Produces**: `I-01` (`live`) — CLI typed exit-code classification, `atomic.Pointer[T]` singletons, unchanged `commands.DetectEntityType` seam, `cmd/server` `projectroot`, and `WireServicesWithConfig` single project-config load; consumers: `E44-F02`, `E44-F03`; shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring`.
- **Produces**: `I-02` (`live`) — typed CLI exit-code propagation and `atomic.Pointer[T]` container lifecycle consumed by `shark validate` and `run_leases.go` pre-claim preflight; consumer: `E44-F04`; shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`; contract test: `tests/contracts/e44_interactions_test.go#TestTC_I02_ValidateAndPreflightExitPropagation`.

## Cross-epic integrations

- **Consumes**: `X-15` (staged `contract-only`) — decomposed `internal/db/` + `internal/dbinit/` persistence layer, Schema `v37`, `entity_history`, unified backend/config loader, and `repoerr` repositories; producer: `E43-F01..F04` (`completed`); consumer activation owners: `E44-F01`, `E44-F02`, `E44-F03`; closure key: `X-15-E44-persistence-consumer-contract-coverage`; contract / shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`; review basis: `E43` `integration_review` R1, `E44` `architecture.md` / `uat-plan.md`; CX note: not applicable (internal persistence-to-service refactor); test coverage: `tests/contracts/e44_f01_x15_consumer_test.go#TestX15_F01_CLIServerDBInitAndConfigLoader`, `tests/contracts/e44_f01_x15_sqld_test.go#TestSQLD_X15_F01_TursoServerConfigAndTimeoutClassification`.
- **Produces**: `X-18` (staged `contract-only`) — `cmd/server` `projectroot`, `viewerserver.StartServer` error propagation, and `WireServicesWithConfig` single project-config load + `dbinit.ParseDatabaseConfig` seams; producer owners: `E44-F01`, `E44-F02`; consumer: deferred to `E45` decomposition (`E45` `draft`, `0` features, verified live via `shark feature list E45 --json`); closure key: `X-18-E45-viewer-spa-consumer-coverage`; contract / shape source: `E44 architecture.md §3.1, §3.2`; review basis: `E44` `architecture.md` §3.1–§3.2, `uat-plan.md` `UAT-01`/`UAT-02`, `docs/product/progress.md`; CX note: internal-to-viewer (identical HTTP/JSON/file-scope semantics with corrected `projectroot`); test coverage: `internal/viewer/server/wire_auth_token_test.go#TestWireServicesWithConfig_SingleLoadAndAuthTokenPath`, `cmd/server/main_test.go#TestLoadObservabilityConfig_UsesProjectRoot`.
