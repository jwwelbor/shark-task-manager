---
feature_key: E44-F01
epic_key: E44
title: CLI Decoupling, Exit-Code Unification & Singleton Modernization — Test Plan
last_updated: 2026-12-23
---

# E44-F01 Test Plan: CLI Decoupling, Exit-Code Unification & Singleton Modernization

## 1. AC Test Matrix

Technique for `REQ-F-001` (`AC-01`): **decision-table / state-transition** (`state-space-coverage.md`), covering every value in the closed exit-code table (`0`, `1`, `2`, `3`, `4`), `--json` vs human mode, `Silent: true/false`, invalid/misclassified timeout recovery, and unknown-code regression.

| TC ID | AC / REQ | Technique | Test Case Description | Input / Setup | Expected Outcome & Edge Cases |
|---|---|---|---|---|---|
| TC-F01-001 | AC-01 / REQ-F-001 | Decision table | `handleExecuteError` / `extractExitCode` maps every closed-table value (`0`, `1`, `2`, `3`, `4`) | `nil`, `*services.NotFoundError`, `ExitError{1}`, `repoerr.ErrDatabaseFailure`, `context.DeadlineExceeded`, `context.Canceled`, `ExitError{2}`, `ExitError{3}`, `*cli.FieldNotFoundError`, legacy `"exit code 3: bad"`, and wrapped `ExitError` | Exact exit codes `0, 1, 2, 3, 4`; `FieldNotFoundError` beats `ExitError`; DB/timeout beats fallback `1`; `Silent: true` suppresses duplicate stderr/stdout output |
| TC-F01-002 | AC-01 / NFR-002 | Decision table | `--json` stdout purity on error paths (`X-08`) | `GlobalConfig.JSON = true` with `Silent: true` after `cli.Error` and with `Silent: false` | Exactly one valid JSON object on stdout, zero `cli.Info` lines, valid `error: true` and `code` |
| TC-F01-003 | AC-01 / REQ-F-001 | Unit | `saveAndRestoreDBFlag` reports restore failure (note `8572`) | `cmd/shark/main_test.go` cleanup helper | Checks `dbFlag.Value.Set(origVal)` error and fails test via `t.Errorf` if non-nil |
| TC-F01-004 | AC-02 / REQ-F-002 | Static AST/text | Zero `os.Exit(` calls in production files under `internal/cli/commands/` | Walk all non-`_test.go` files in `internal/cli/commands/` | Count == `0`; touched files (`change.go`, `change_helpers.go`, `workflow_validate_actions.go`, `workflow_validate_helpers.go`, `next.go`) all `<= 500` LOC |
| TC-F01-005 | AC-02 / REQ-F-002 | Integration | `cli.Execute()` runs metrics/OTel shutdown/`CloseDB()` on returned command error | Failing Cobra command returning `*cli.ExitError{Code: 2}` via `cmd/shark/main_test.go` | `CloseDB()` runs, metrics record error, no `os.Exit` bypassed cleanup |
| TC-F01-006 | AC-03 / REQ-F-003 | Decision table | `classifyCommandError` / `handleServiceError` prioritizes DB/timeout (`2`) over not-found (`1`) and validation (`3`) | `repoerr.ErrDatabaseFailure`, `context.DeadlineExceeded`, `context.Canceled`, `repository.ErrNotFound`, `"already exists"`, `"invalid transition"`, generic DB error | DB/timeout returns `ExitError{Code: 2}`; genuine not-found returns `ExitError{Code: 1}` (`!JSON`-guarded hint); validation returns `ExitError{Code: 3}`; never calls `os.Exit` |
| TC-F01-007 | AC-03 / REQ-F-003 | Integration (mock) | `runEpicGet` and all `7` other formerly unconditional not-found handlers distinguish timeout/DB vs not-found (note `9761`) | Mock services returning `context.DeadlineExceeded`, `repoerr.ErrDatabaseFailure`, and `repository.ErrNotFound` | Timeout/DB yields exit `2` without `"does not exist"`; genuine not-found yields exit `1`; all `29` handlers call service init before `context.WithTimeout` |
| TC-F01-008 | AC-04 / REQ-F-004 | Static + `-race` | Zero `"unsafe"` imports / `unsafe.Pointer` in `internal/cli/` + concurrent `atomic.Pointer[T]` safety | AST scan on `internal/cli/*.go` + parallel goroutine `Get*`/`Reset*` stress test under `-race` | Zero `"unsafe"` imports; zero races; `services_global*.go` each `<= 450` LOC |
| TC-F01-009 | AC-05 / REQ-F-005 | Static + Unit | Monolith split, unchanged `commands.DetectEntityType`, and `idea.go` stub removal | File-length check on `helpers*.go`, `epic_*_helpers.go`, `idea*.go`; grep for `"E15"`, `"E10-F03"`, `"T-E10-F02-005"`; `helpers_test.go` + rewritten `idea_convert_test.go` | Every file `<= 450` LOC; `DetectEntityType` unchanged (all existing tests pass); stubs gone; real `runIdeaConvert*` handlers tested with mocked services |
| TC-F01-010 | AC-06 / REQ-F-006 | Unit | `cmd/server` `loadObservabilityConfig(root)` & `StartServer` resolve `projectroot` | Temp dir containing `.sharkconfig.json` and nested cwd; also empty-root fallback | Config loaded from discovered `projectroot` (never wrong cwd); `InitProviderWithRoot`, `InitLoggerWithRoot`, and `Options.ProjectRoot` receive resolved root (fallback `"."`) |
| TC-F01-011 | AC-07 / REQ-F-007 | Unit | `dbinit.ParseDatabaseConfig` + `WireServicesWithConfig` single project-config load & auth-token path (note `8561`) | Valid config with `auth_token_file`, leading-space `" eyJ..."`, direct `"eyJ..."`, missing `.sharkconfig.json`, malformed `{not-json}`, and non-object `"database": []` | Missing file returns empty/default SQLite; malformed JSON fails `WireServicesWithConfig` and `StartServer` (before closing `opts.Ready`, even with `opts.DB != nil`); `config.Manager.Load()` invoked once across all 6 readers; `WithAuthTokenFile` receives configured **path** (not token contents, no pre-`"eyJ"` `TrimSpace`); `WireServices` wrapper passes existing tests |

## 2. Caller-Path Contracts

| TC ID | Production Entrypoint | Lowest Allowed Mock Seam | Forbidden Mocks | Counter-Factual |
|---|---|---|---|---|
| TC-F01-001, TC-F01-002 | `handleExecuteError(err)` / `extractExitCode(err, 1)` (`cmd/shark/main.go`) | Direct `*cli.ExitError` / `repoerr.ErrDatabaseFailure` / `context.DeadlineExceeded` values | Bypassing `handleExecuteError` to test only `ExitError.Code` | Catches precedence bugs where `ExitError` shadows `FieldNotFoundError` or `Silent: false` emits duplicate JSON on stdout |
| TC-F01-003 | `saveAndRestoreDBFlag(t)` (`cmd/shark/main_test.go`) | `pflag.Value` test double returning error | Ignoring return value of `Set` | Catches silent flag-restore failures polluting subsequent tests |
| TC-F01-004, TC-F01-008 | Static AST/file-length scanner (`exit_code_sweep_test.go`) | Justification: static structural invariants (`0` `os.Exit`, `0` `"unsafe"`, `<= 500` LOC) have no runtime seam | Regex skipping files in `internal/cli/commands/` | Catches any missed `os.Exit(`, `unsafe.Pointer`, or oversized split file |
| TC-F01-005 | `runCLI()` / `cli.Execute()` (`cmd/shark/main.go`) | Failing Cobra subcommand attached to `cli.RootCmd` | Calling `os.Exit` directly | Catches error paths that skip `RecordCommandMetrics`, `ShutdownObservability()`, or `CloseDB()` |
| TC-F01-006 | `classifyCommandError(err, entityType, key)` / `handleServiceError` (`helpers_error.go`) | Direct error values (`repoerr.ErrDatabaseFailure`, `context.DeadlineExceeded`, `repository.ErrNotFound`) | Mocking `handleServiceError` itself | Catches classifying DB/timeout errors as exit `1` `"not found"` |
| TC-F01-007 | Real command handlers (`runEpicGet`, `performEpicDelete`, `performEpicUpdate`, `runFeatureList`, `performFeatureDelete`, `featureCompletionError`, `runContextGet`, `runTaskResume`) | Service interface / mock service getter | Live database; calling `classifyCommandError` in isolation | Catches handlers that still swallow timeout/DB errors into `"does not exist"` or create `context.WithTimeout` before lazy init |
| TC-F01-009 | `runIdeaConvertEpic/Feature/Task`, `commands.DetectEntityType` | Mocked `IdeaService` / `EpicService` / `FeatureService` / `TaskService` | Deleted `convertIdeaTo*` test stubs | Catches regressions if production conversion handlers fail or `DetectEntityType` drifts before `E44-F03` |
| TC-F01-010 | `loadObservabilityConfig(root)` (`cmd/server/main.go`) & `viewerserver.StartServer` | Temp dir + `opts.DB` + `opts.Ready` channel | Hardcoding `"."` in test | Catches `cmd/server` reading CWD instead of `projectroot` |
| TC-F01-011 | `dbinit.ParseDatabaseConfig`, `viewerserver.WireServicesWithConfig`, `viewerserver.StartServer` | Temp dir `.sharkconfig.json` + in-memory `:memory:` test DB | Calling retired `loadAuthTokenFileConfig` | Catches silent drop of malformed JSON, double reads, or passing token contents instead of path to `WithAuthTokenFile` |

## 3. Integration Scenarios

- **Cross-feature `I-01` (`E44-F01` → `E44-F02`, `E44-F03`):** `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring` exercises typed `*cli.ExitError`, `atomic.Pointer[T]` reset isolation, unchanged `commands.DetectEntityType`, and `WireServicesWithConfig` wiring `SprintService`/`ViewerService`/`TaskService`/`FeatureService`.
- **Cross-feature `I-02` (`E44-F01` → `E44-F04`):** `tests/contracts/e44_interactions_test.go#TestTC_I02_ValidateAndPreflightExitPropagation` exercises `shark validate` / pre-claim exit propagation through the unified `*cli.ExitError` path while preserving `--json` stdout purity (`X-08`).
- **Epic UAT traceability:** `TC-F01-001`–`TC-F01-011` satisfy `uat-plan.md` `UAT-01`; `X-15` and `X-18` satisfy `UAT-05`.

## 4. Test Infrastructure

- Reuse `internal/test/testdb.go` (`:memory:` SQLite), `internal/testcapture` (`NewDrainingPipe`), `cmd/shark/main_test.go` (`saveAndRestoreDBFlag`), `internal/cli/commands/helpers_test.go`, `internal/viewer/server/wire_test.go`, and `tests/contracts/` `sqld 0.24.32` harness (`make test-sqld`).
- Add `internal/cli/commands/exit_code_sweep_test.go` (static AST checks + in-process timeout/not-found/DB-error matrix).

## 5. Cross-feature contract tests (I-##)

- **`I-01` (`live`, producer: `E44-F01`, consumers: `E44-F02`, `E44-F03`):** `tests/contracts/e44_interactions_test.go#TestTC_I01_CLITypedExitSingletonsAndServerWiring` — shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`. Verifies `*cli.ExitError` precedence, `atomic.Pointer[T]` reset isolation, unchanged `commands.DetectEntityType`, and `WireServicesWithConfig` single project-config load.
- **`I-02` (`live`, producer: `E44-F01`, consumer: `E44-F04`):** `tests/contracts/e44_interactions_test.go#TestTC_I02_ValidateAndPreflightExitPropagation` — shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`. Verifies unified exit-code propagation and `--json` stdout purity (`X-08`) across `shark validate` / pre-claim error paths.
- **Internal contracts:** `CONTRACT-F01-001` → `cmd/shark/main_test.go#TestHandleExecuteError_ExitErrorAndDatabaseClassification`; `CONTRACT-F01-002` → `internal/cli/commands/helpers_error_test.go#TestClassifyCommandError_NotFoundVsTimeoutAndDB`.

## 6. Cross-epic integration tests (X-##)

- **`X-15` (`Consumes`, staged `contract-only`, counterpart status: `E43` `completed` read live in Shark, activation owners: `E44-F01`, `E44-F02`, `E44-F03`, closure key: `X-15-E44-persistence-consumer-contract-coverage`, review_basis: `E43 integration_review R1`, `E44 architecture.md`/`uat-plan.md`):**
  - `tests/contracts/e44_f01_x15_consumer_test.go#TestX15_F01_CLIServerDBInitAndConfigLoader` (pure-Go SQLite): exercises `dbinit.LoadDatabaseConfig(..., LoadConfigOptions{FallbackOnLoadError: false})`, `dbinit.ParseDatabaseConfig`, `WireServicesWithConfig`, and `StartServer` against Schema `v37`.
  - `tests/contracts/e44_f01_x15_sqld_test.go#TestSQLD_X15_F01_TursoServerConfigAndTimeoutClassification` (`sqld 0.24.32`, `0` skips): verifies Turso backend startup via `dbinit` + `WireServicesWithConfig` and exit-code `2` classification on DB/timeout errors.
- **`X-18` (`Produces`, staged `contract-only`, consumer: deferred to `E45` decomposition, counterpart status: `E45` `draft` with `0` features read live in Shark, closure key: `X-18-E45-viewer-spa-consumer-coverage`, review_basis: `E44 architecture.md §3.1–§3.2`, `uat-plan.md UAT-01/UAT-02`, `docs/product/progress.md`):**
  - `internal/viewer/server/wire_auth_token_test.go#TestWireServicesWithConfig_SingleLoadAndAuthTokenPath`
  - `cmd/server/main_test.go#TestLoadObservabilityConfig_UsesProjectRoot`
