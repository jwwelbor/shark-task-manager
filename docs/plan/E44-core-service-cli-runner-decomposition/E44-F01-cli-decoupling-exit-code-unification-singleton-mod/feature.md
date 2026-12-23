---
feature_key: E44-F01
epic_key: E44
title: CLI Decoupling, Exit-Code Unification & Singleton Modernization
order: 1
size: 5
description: Replace 60+ direct os.Exit calls in internal/cli/commands/ with returned typed errors, migrate 4 unsafe.Pointer singletons to atomic.Pointer[T], split helpers.go/epic_helpers.go/idea.go (stripping production test stubs), and align cmd/server with projectroot and InitProviderWithRoot on top of E43's unified backend/config loader.
---

# CLI Decoupling, Exit-Code Unification & Singleton Modernization

Replace 60+ direct `os.Exit` calls in `internal/cli/commands/` with returned typed errors, migrate the 4 legacy `unsafe.Pointer` singletons in `internal/cli/*_global.go` to `atomic.Pointer[T]`, split oversized `helpers.go`, `epic_helpers.go`, and `idea.go` (removing production-compiled test stubs), and align `cmd/server/main.go` with `projectroot` and `InitProviderWithRoot` on top of `E43`'s unified `internal/dbinit/` config loader and `"local"`/`"sqlite"`/`"turso"` backend registry. This feature makes CLI handlers cleanly unit-testable in-process and removes `"unsafe"` from `internal/cli/`; it stays `draft` until `E43` delivers `X-15` and `E44` enters active planning/decomposition. Execution order: 1 (sequenced after `E43`). Consumer test-planning obligation: `X-15-E44-persistence-consumer-contract-coverage` (closure owner for CLI/server init & shared config loader consumption). Consumes: X-15 (shape source: `E43 architecture.md §1, §3.1–§3.3, §4.1–§4.2`).

- **Epic PRD**: [epic.md](../epic.md)
- **Producer Architecture (`X-15`)**: [E43 architecture.md](../../E43-persistence-schema-v37-modernization/architecture.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
