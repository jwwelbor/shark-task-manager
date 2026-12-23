---
feature_key: E44-F01
epic_key: E44
title: CLI Decoupling, Exit-Code Unification & Singleton Modernization
order: 1
size: 5
description: Replace all 75 direct os.Exit calls across 19 production files in internal/cli/commands/ with typed *cli.ExitError, move context.WithTimeout post-init across 29 handlers and fix 8 unconditional not-found classifiers, migrate 4 unsafe.Pointer singletons to atomic.Pointer[T], split helpers.go/epic_helpers.go/idea.go (<=500 LOC, removing production test stubs), align cmd/server and viewerserver.StartServer with projectroot and InitProviderWithRoot, retire loadAuthTokenFileConfig in wire.go onto a single dbinit.LoadDatabaseConfig load (note 8561), and check cleanup errors in cmd/shark/main_test.go (note 8572).
---

# CLI Decoupling, Exit-Code Unification & Singleton Modernization

Triggered by any `shark` CLI command execution, `cmd/server` / `viewerserver.StartServer` startup, or `WireServices` configuration loading along `cmd/shark/main.go`, `internal/cli/*_global.go`, `internal/cli/commands/*`, `cmd/server/main.go`, and `internal/viewer/server/{server,wire,wire_helpers}.go`, this feature replaces all `75` direct `os.Exit(` calls across `19` production files in `internal/cli/commands/` with returned typed `*cli.ExitError` handled centrally in `cmd/shark/main.go` (exit `1` genuine not-found, `2` DB/timeout, `3` invalid input, `4` missing `--field`, preserving `X-08` `--json` stdout purity), moves `context.WithTimeout` strictly post-init across all `29` handlers and classifies all `8` unconditional not-found handlers via `repoerr.IsNotFound` / `*services.NotFoundError` (fixing the live `runEpicGet` cutover timeout bug, note `9761`), migrates all `4` production `unsafe.Pointer` singletons in `internal/cli/*_global.go` to `atomic.Pointer[T]`, decomposes `helpers.go` (1,077 LOC), `epic_helpers.go` (1,065 LOC), and `idea.go` (1,007 LOC) to `<= 500` LOC (deleting production-compiled test stubs `"E15"`, `"E10-F03"`, `"T-E10-F02-005"`), aligns `cmd/server/main.go` and `viewerserver.StartServer` with `projectroot.FindProjectRoot()` and `InitProviderWithRoot`, retires `loadAuthTokenFileConfig` in `internal/viewer/server/wire.go` onto a single `dbinit.LoadDatabaseConfig` load per `WireServices` (note `8561`), and checks `dbFlag.Value.Set(origVal)` cleanup errors in `cmd/shark/main_test.go` (note `8572`). Execution order: 1. Prerequisites: `E43` `X-15` delivered on `main` (PR #343 & #345). Complete UAT: `UAT-01`, `UAT-05` (`X-15` CLI/server slice). Outputs for consumers: typed `*cli.ExitError`, `atomic.Pointer[T]` singletons, `commands.DetectEntityType` seam, and unified server/viewer config wiring. Produces: I-01 (shape source: `architecture.md §3.1 CLI Typed Exit-Code, Atomic Singletons, and Unified Server/Viewer Config Wiring`), I-02 (shape source: `architecture.md §3.4 Bundle Validation, Shared Envelope Bounds, and Runner Preflight/Outcome Contracts`), X-18 (shape source: `E44 architecture.md §3.1, §3.2`). Consumes: X-15 (shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`; closure key: `X-15-E44-persistence-consumer-contract-coverage`).

- **Epic PRD**: [epic.md](../epic.md)
- **E44 Architecture**: [architecture.md](../architecture.md)
- **Interaction Map**: [E44-interaction-map.md](../E44-interaction-map.md)
- **Cross-Epic Map**: [E44-cross-epic-map.md](../E44-cross-epic-map.md)
- **Producer Architecture (`X-15`)**: [E43 architecture.md](../../E43-persistence-schema-v37-modernization/architecture.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
