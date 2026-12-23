---
research_schema: 2
rigor: complex
categories:
  - backend
  - api
related_work: true
---

# E44-F01 Research Report: CLI Decoupling, Exit-Code Unification & Singleton Modernization

## Scope

Survey `cmd/shark/`, `internal/cli/`, `internal/cli/commands/`, `cmd/server/`, `internal/dbinit/config_loader.go`, and `internal/viewer/server/` at commit `2e0f890a` to drive `E44-F01` specification, test planning, and TDD task generation. Primary scope: [feature.md](feature.md), [epic.md](../epic.md), and [architecture.md](../architecture.md) §3.1.

**Shared vocabulary:**
- **`*cli.ExitError`:** Typed error carrying `Code int`, `Err error`, and `Silent bool` returned from Cobra `RunE` handlers to `cmd/shark/main.go`.
- **Post-init timeout:** Initializing lazy `cli.Get*Service()` / `GetDB` **before** calling `context.WithTimeout` so long DB init/migration does not expire the per-query timer and misclassify as not-found.
- **Atomic singleton:** `atomic.Pointer[T]` replacing `unsafe.Pointer` in `internal/cli/*_global.go`.
- **`WireServicesWithConfig`:** Error-returning viewer/server composition root performing a single `config.Manager.Load()` across all 6 project-config readers and delegating `"database"` parsing to `dbinit.ParseDatabaseConfig`.

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E44-core-service-cli-runner-decomposition/E44-F01-cli-decoupling-exit-code-unification-singleton-mod/feature.md; docs/plan/E44-core-service-cli-runner-decomposition/epic.md; docs/plan/E44-core-service-cli-runner-decomposition/architecture.md
- [x] `affected_implementation_or_contract` — Evidence: cmd/shark/main.go; cmd/shark/main_test.go; internal/cli/cli_error.go; internal/cli/root.go; internal/cli/db_global.go; internal/cli/services_global.go; internal/cli/observability_global.go; internal/cli/workflow_global.go; cmd/server/main.go; internal/dbinit/config_loader.go; internal/viewer/server/server.go; internal/viewer/server/wire.go; internal/viewer/server/wire_helpers.go
- [x] `related_work` — Evidence: docs/plan/E44-core-service-cli-runner-decomposition/research-report.md; docs/plan/E43-persistence-schema-v37-modernization/E43-F03-unified-db-init-backend-registry-immediate-dsn-h/spec.md; docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md
- [x] `pattern_contract` — Evidence: cmd/shark/main.go:32-105; internal/cli/root.go:125-150,191-192,461-495; internal/cli/cli_error.go:14-51; internal/dbinit/config_loader.go:13-100; internal/db/auth.go:11-39; internal/config/manager.go:31-56
- [x] `dependency_impact` — Evidence: internal/cli/commands/helpers.go:721-835,997-1035; internal/cli/commands/epic_helpers.go:584-1038; internal/cli/commands/idea.go:472-631,728-734; internal/cli/commands/idea_convert_test.go; internal/viewer/server/wire_test.go; internal/viewer/server/wire_auth_token_test.go; cmd/server/services.go
- [x] `cross_boundary_risks` — Evidence: internal/cli/root.go:461-495; internal/cli/commands/epic.go:246-260; internal/cli/commands/epic_helpers.go:866-934; internal/cli/commands/feature_helpers_part02.go:176-186; internal/cli/commands/feature_helpers_part03.go:122-133; internal/cli/commands/feature_helpers_part04.go:127-143; internal/cli/commands/context.go:124-134; internal/cli/commands/task_resume.go:60-70
- [x] `alternatives` — Evidence: internal/viewer/server/wire.go:365-424; internal/config/config_loader.go; internal/filelength/filelength.go

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| Exit-code mapping (`cmd/shark/main.go`, `internal/cli/cli_error.go`) | EXTEND | `extractExitCode` (`main.go:32-54`), `handleExecuteError` (`main.go:70-105`), `repoerr.IsDatabaseFailure`, and `*cli.FieldNotFoundError` already exist. Extend with `*cli.ExitError{Code, Err, Silent}` (`NewExitError`, `NewSilentExitError`). |
| Cobra error cleanup & output (`internal/cli/root.go:125-150,191-192,461-495`) | REUSE | `Execute()` already records error-path metrics, calls `ShutdownObservability()`, and runs `CloseDB()`; `SilenceErrors`/`SilenceUsage` are already `true`. Guard `cli.Info` hints with `!cli.GlobalConfig.JSON` and use `Silent: true` when `cli.Error` already printed output so `--json` stdout never emits duplicate JSON objects (`X-08`). |
| CLI global singletons (`internal/cli/*_global.go`) | EXTEND | `db_global.go` (95 LOC), `services_global.go` (918 LOC), `observability_global.go` (201 LOC), and `workflow_global.go` (80 LOC) already wrap load/store/reset behind helpers. Migrate `unsafe.Pointer` to `atomic.Pointer[T]` and split `services_global.go` to `<= 450` LOC per file. |
| Direct `os.Exit(` calls (`internal/cli/commands/*.go`) | CONTRADICTS | `75` call sites across `19` production files (`0` in tests) bypass `cli.Execute()` metrics/shutdown/`CloseDB()`. Replace every call with returned `*cli.ExitError` / `handleServiceError(...) error`. |
| Pre-init `context.WithTimeout` & unconditional not-found (`internal/cli/commands/`) | CONTRADICTS | `32` total `context.WithTimeout` sites (`29` command handlers + `3` non-init sites `init.go:88`, `run_leases.go:268`, `run_session.go:67`). `8` handlers unconditionally emit `"does not exist"` / `"not found"` on any error (live `runEpicGet` cutover bug, note `9761`). |
| Touched >500-LOC CLI monoliths | EXTEND | `helpers.go` (1,077 LOC), `epic_helpers.go` (1,065 LOC), `idea.go` (1,007 LOC), `change.go` (651 LOC), `workflow_validate_actions.go` (506 LOC), and `services_global.go` (918 LOC) exceed the `500`-LOC cap; `next.go` (477 LOC) must stay `<= 500`. |
| `cmd/server` & `viewerserver.StartServer` root resolution | REUSE | `internal/cli/observability_global.go:78-87` and `web.go:150-162` already use `projectroot.FindProjectRoot()`. Reuse in `cmd/server/main.go` and `internal/viewer/server/server.go:101-104`. |
| `dbinit.LoadDatabaseConfig` & `WireServicesWithConfig` (note `8561`) | EXTEND | `internal/dbinit/config_loader.go:24-51` already implements `LoadDatabaseConfig(configPath, defaultDir, LoadConfigOptions{FallbackOnLoadError})`. Extract pure `dbinit.ParseDatabaseConfig(cfg, configPath)` and add `WireServicesWithConfig` in `wire.go` performing 1 `config.Manager.Load()` across all 6 project-config readers; retire `loadAuthTokenFileConfig` (`wire.go:406-424`), passing path-only `dbConfig.AuthTokenFile` (matching `internal/db/auth.go:22`, no pre-check `TrimSpace`). |
| Test cleanup error check (`cmd/shark/main_test.go:30`, note `8572`) | EXTEND | `saveAndRestoreDBFlag` ignores `dbFlag.Value.Set(origVal)` via `_ =`. Report cleanup errors via `t.Errorf`. |
| `commands.DetectEntityType` (`helpers.go:742`) | REUSE | Keep exact existing implementation when splitting `helpers.go` in `E44-F01`; `E44-F03` owns `KeyService` delegation after widening + digit-leading slug support. |

## Findings

### 1. Exact `75` `os.Exit(` Call Sites Across `19` Production Files
- `epic_helpers.go`: 28 (`584, 595, 605, 618, 624, 636, 694, 706, 721, 727, 749, 774, 822, 830, 837, 873, 879, 886, 893, 900, 912, 930, 953, 965, 1003, 1010, 1015, 1038`)
- `feature_helpers_part03.go`: 8 (`129, 135, 142, 272, 278, 349, 354, 364`)
- `epic.go`: 5 (`207, 214, 257, 273, 314`)
- `feature_helpers_part04.go`: 4 (`83, 89, 123, 140`)
- `helpers.go`: 4 (`1006, 1015, 1026, 1034`)
- `change.go`: 3 (`466, 471, 474`)
- `feature_part01.go`: 3 (`25, 39, 47`)
- `next_status_generic.go`: 3 (`95, 230, 234`)
- `workflow_show_actions.go`: 3 (`117, 137, 176`)
- `feature.go`: 2 (`183, 327`)
- `status_group.go`: 2 (`257, 261`)
- `task_next_status.go`: 2 (`112, 124`)
- `workflow_validate_actions.go`: 2 (`127, 184`)
- `context.go`: 1 (`130`)
- `feature_helpers_part02.go`: 1 (`183`)
- `history.go`: 1 (`123`)
- `next.go`: 1 (`406`)
- `status_inspect.go`: 1 (`95`)
- `task_resume.go`: 1 (`66`)

### 2. Exact `32` `context.WithTimeout` Sites (`29` Command Handlers + `3` Non-Init Sites)
- **29 command handlers (initialize service/DB before timer):** `change_card_commands.go:24,76`, `claim.go:132,181,216,250`, `epic.go:197,247,329,336,344,352`, `feature.go:177,229`, `feature_part01.go:19,59,77,98`, `history.go:110`, `next_status_generic.go:84,194`, `progress.go:59`, `status_advance.go:97`, `status_group.go:269`, `status_inspect.go:18,73`, `status_resume.go:38`, `task_get.go:17`, `validate.go:49`.
- **3 non-init sites (leave unchanged):** `init.go:88` (explicit DB init timeout), `run_leases.go:268` (`Release`), `run_session.go:67` (`cleanup`).

### 3. Exact `8` Unconditional Not-Found Sites
- `epic.go:253` (`runEpicGet`), `epic_helpers.go:869` (`performEpicDelete`), `epic_helpers.go:926` (`performEpicUpdate`), `feature_helpers_part02.go:179` (`ListFeaturesByEpicKey`), `feature_helpers_part03.go:125` (`performFeatureDelete`), `feature_helpers_part04.go:130` (`featureCompletionError`), `context.go:128` (`GetContext`), `task_resume.go:64` (`GetTaskResume`).

### 4. Production Test Stubs in `internal/cli/commands/idea.go`
- Lines `472-631` and `728-734`: `convertIdeaToEpic` (`"E15"`), `convertIdeaToEpicWithKey`, `convertIdeaToFeature` (`"E10-F03"`), `convertIdeaToFeatureWithKey`, `convertIdeaToTask` (`"T-E10-F02-005"`), `priorityPtr`, and `ideaConvertRepo`. Sole callers are `internal/cli/commands/idea_convert_test.go` (`:54,114,133,190,249,312,381`).

### 5. `WireServices` Project-Config Readers (`internal/viewer/server/wire.go`)
- 6 separate `.sharkconfig.json` reads: `applyTemplateConfig`, `loadAdvanceGuardConfig`, `loadTagEnforcementConfig`, `loadClaimTTL`, `loadBrowsableFoldersConfig`, and `loadAuthTokenFileConfig` (`:406-424`, note `8561`). `config.LoadMultiLevelWorkflow` stays separate for legacy workflow-level `template_directory` fallback.
- `config.Manager.Load()` (`internal/config/manager.go:34-37`) returns empty `*config.Config, nil` when `.sharkconfig.json` does not exist, so `FallbackOnLoadError: false` handles missing files cleanly while surfacing malformed JSON and read errors.

### 6. Cross-Boundary Risks & Alternatives
- **Risk — Duplicate JSON output on stdout (`X-08`):** `cli.Error()` calls `ErrorJSON()` on stdout in `--json` mode (`root.go:461-467`). Returning a non-silent error after calling `cli.Error()` would emit **two** JSON objects. **Mitigation:** return `cli.NewSilentExitError(code, err)` whenever the handler already printed via `cli.Error`, and guard all `cli.Info` hints with `!cli.GlobalConfig.JSON`.
- **Risk — `make check-file-length` on grandfathered files:** `internal/filelength` rejects any changed file `> 500` LOC that grows (`newCount > oldCount`). Splitting `services_global.go` (918 LOC), `helpers.go` (1,077 LOC), `epic_helpers.go` (1,065 LOC), `idea.go` (1,007 LOC), `change.go` (651 LOC), and `workflow_validate_actions.go` (506 LOC) guarantees compliance regardless of edit size.
- **Alternative — Changing `WireServices` signature in place vs adding `WireServicesWithConfig`:** Changing `WireServices` directly would churn 15+ test files and `cmd/server.WireServices`. Adding `WireServicesWithConfig` called by `StartServer` gives production fast-fail error propagation while preserving test compatibility.

## Decisions

1. Introduce `*cli.ExitError{Code, Err, Silent}` in `internal/cli/cli_error.go` with central handling in `cmd/shark/main.go`.
2. Initialize lazy services/DB before `context.WithTimeout` across all `29` command handlers and check DB/timeout errors (`exit 2`) before not-found (`exit 1`) across all `8` unconditional not-found handlers.
3. Extract `dbinit.ParseDatabaseConfig` and add `WireServicesWithConfig` called by `StartServer`, keeping `WireServices` as a backward-compatible wrapper and passing path-only `dbConfig.AuthTokenFile` (no pre-check `TrimSpace`).
4. Keep `commands.DetectEntityType` behavior unchanged in `E44-F01` (delegation owned exclusively by `E44-F03`).
5. Split every touched >500-LOC file (`services_global.go`, `helpers.go`, `epic_helpers.go`, `idea.go`, `change.go`, `workflow_validate_actions.go`) to `<= 500` LOC and delete `idea.go` test stubs.

## Sources

- [feature.md](feature.md), [epic.md](../epic.md), [architecture.md](../architecture.md), [E44-interaction-map.md](../E44-interaction-map.md), [E44-cross-epic-map.md](../E44-cross-epic-map.md)
- Verified Go source files cited above at commit `2e0f890a`.
