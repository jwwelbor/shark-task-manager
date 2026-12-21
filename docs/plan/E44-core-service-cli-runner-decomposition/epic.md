---
epic_key: E44
title: Core Service, CLI & Runner Decomposition
description: Decompose SprintService (3,941 LOC) and ViewerService (2,867 LOC), remove 60+ CLI os.Exit calls and 4 unsafe.Pointer singletons, consolidate parallel legacy paths and hardcoded workflow statuses, and modularize sharkdata/embed.go (1,553 LOC). Plan: dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md (Epic B).
---

# Core Service, CLI & Runner Decomposition

**Epic Key**: E44

---

## Goal

### Problem
While >95% of Shark's 5,849 functions comply with `.golangci-limits.yml` (`funlen <= 50`, `gocyclo <= 10`), complexity and maintenance burden are heavily concentrated in grandfathered god modules and parallel legacy/modern code paths (`docs/brownfield-docs/analysis/complexity-analysis.md`, `maintenance-burden.md`):
- **God services:** `internal/services/sprint_service.go` (3,941 LOC, C=42) and `internal/services/viewer_service.go` (2,867 LOC, C=45, 16+ repo interfaces).
- **CLI coupling & testability blockers:** 60+ direct `os.Exit` calls in `internal/cli/commands/` bypassing Cobra cleanup/error formatting; 4 legacy `unsafe.Pointer` singleton containers in `internal/cli/*_global.go`; oversized `helpers.go` (1,077 LOC), `epic_helpers.go` (1,065 LOC with direct `db.BackupDatabase`/fileops calls), and `idea.go` (1,007 LOC with production-compiled test stubs referencing `"T-E10-F02-005"`); `cmd/server/main.go` initialization drift (`InitProvider` vs `InitProviderWithRoot`).
- **Parallel legacy paths & leaks:** 3 duplicate parent-reopen implementations, dual `legacyTaskTransition` vs `AggregateMutationCoordinator`, N+1 `CascadeService` vs set-oriented `PlanHierarchyService`, raw SQL in `taskcreation/creator.go`, concrete `repository.NewTaskRepository(s.db)` in `sprint_service.go:3337`, hardcoded `"completed"`/`"ready_for_review"` literals in 4 service files, and `keys.KeyService.Parse` omitting `TD-###`/`I-YYYY-MM-DD-##`.
- **Bundle & runner hotspots:** `internal/sharkdata/embed.go` (1,553 LOC) duplicates validator constants; `internal/runner/` maintains parallel legacy text outcome parsing alongside `gate_result_v1`.

### Solution
Decompose and consolidate the Go application core after `E43` (`depends_on E43`):
1. **CLI Decoupling & Exit-Code Unification:** Replace 60+ `os.Exit` calls with returned typed errors, migrate 4 `unsafe.Pointer` singletons to `atomic.Pointer[T]`, split `helpers.go`/`epic_helpers.go`/`idea.go` (stripping production test stubs), and align `cmd/server` with `projectroot` + `InitProviderWithRoot`.
2. **Decompose `SprintService` & `ViewerService`:** Split into cohesive `<= 500` LOC services obeying `C <= 10`, eliminating concrete repo instantiation.
3. **Retire Parallel Legacy Paths & Hardcoded Statuses:** Consolidate onto `AggregateMutationCoordinator` and `PlanHierarchyService`, remove raw SQL from `taskcreation/creator.go`, query `workflow.Service` instead of hardcoded status literals, and complete `keys.KeyService.Parse`.
4. **Modularize `sharkdata/embed.go` & Runner Cleanup:** Split `embed.go` into cohesive validator files, extract shared bounds constants across `workercontrol`/`gateresult`, and plan deprecation of legacy runner text outcome parsing.

### Impact
- Eliminates all remaining >1,000-LOC Go monoliths across `internal/services/`, `internal/cli/`, and `internal/sharkdata/`.
- Removes `"unsafe"` from `internal/cli/` and makes all CLI handlers cleanly unit-testable in-process.
- Eliminates triple-maintenance bugs across parent-reopen, task transitions, and custom workflows while preserving `make test-bench` contracts (`X-07`–`X-16`).

---

## Business Value

**Rating**: High

Reduces ongoing change cost and regression risk in the highest-churn areas of Shark (`internal/services` fan-out 32, `internal/cli/commands` fan-out 35) and creates clean service contracts for `E45` (HTTP API Parity & Modular Web SPA).

---

## Supporting Research & References

- Brownfield Modernization Plan (Epic B, `dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md`, gitignored local planning artifact)
- [Maintenance Burden](../../brownfield-docs/technical-debt/maintenance-burden.md)
- [Complexity Analysis](../../brownfield-docs/analysis/complexity-analysis.md)
- [Technical Debt Summary (`TD-08`, `TD-12`, `TD-13`, `TD-15`, `TD-16`, `TD-18`, `TD-19`, `TD-21`)](../../brownfield-docs/technical-debt/summary.md)
- [Component Migration Order (Waves 3–5)](../../brownfield-docs/migration/component-order.md)
