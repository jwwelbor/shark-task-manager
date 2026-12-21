# Maintenance Burden Analysis

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:58:00-06:00

This document details the areas of **Shark Task Manager** that impose the highest ongoing engineering cost: high complexity, duplicated code paths, tight coupling, testing gaps, stale documentation, and manual operational overhead.

---

## 1. Overly Complex & Oversized Code (Grandfathered Past Quality Limits)

While `.golangci-limits.yml` enforces `funlen: 50` and `gocyclo: 10` and `scripts/check_file_length.go` enforces a 500-line ceiling on files changed since commit `4745edab`, **32 production Go files still exceed 500 LOC (8 exceed 1,000 LOC)**, **211 production functions exceed cyclomatic complexity 10 (48 exceed 20)**, and **275 functions exceed 50 LOC (54 exceed 100 LOC)**.

| Hotspot File | LOC | Peak Function Complexity / Length | Maintenance Burden |
|---|---:|---|---|
| `internal/viewer/assets/viewer.html` | 8,841 | 314 KB single HTML/CSS/JS file | Zero modularity, zero TypeScript/linting, fragile inline DOM string interpolation (`innerHTML`) |
| `internal/db/db.go` | 5,379 | `runPreQuestionMigrations` (**C=81, 416 LOC**), `createSchema` (301 LOC), `migrateSprintTables` (228 LOC) | Every schema change requires navigating 4,400+ LOC of inline migrations and keeping 36 versions idempotently replayable |
| `internal/services/sprint_service.go` | 3,941 | `BulkAddToSprint` (C=42, 213 LOC), `AddEntityToSprint` (C=39, 211 LOC), `CloseSprintWithCarryover` (C=38, 189 LOC, N=5) | Packs 8 distinct domains (CRUD, assignments, ordering, backlog, selection, capacity, readiness, close/carryover) into one file |
| `internal/services/viewer_service.go` | 2,867 | `Hierarchy` (C=45, 281 LOC, N=5), `FeatureTasks` (C=34, 140 LOC), `resolveFilePath` (C=31, N=5), `WorkflowMeta` (N=6) | Depends on 16+ repository interfaces and mixes hierarchy assembly, tag filtering, file security, and folder browsing |
| `internal/sharkdata/embed.go` | 1,553 | `extractWorkflowRefs` (N=6, C=16), `collectPromptRefsFromNode` (N=6) | Mixes `//go:embed`, `Init`/`Upgrade`, and 8 untyped `map[string]interface{}` YAML validators |
| `internal/db/migrate.go` & `migrate_slug_backfill.go` | 1,493 + 628 | `extractFeatureSlugFromPath` (C=55, N=5), `extractEpicSlugFromPath` (C=48), `BackfillSlugsFromFilePaths` (C=48, 274 LOC) | Historical `*_old` FK-repair code and complex regex/path-parsing backfill logic |
| `internal/cli/commands/helpers.go` & `epic_helpers.go` & `idea.go` | 1,077 + 1,065 + 1,007 | `ParseScope` (C=34), `ParseListArgs` (C=33), `performEpicUpdate` (C=32), `printResumeContext` (C=59, 207 LOC in `task_resume.go`) | Mixes argument parsing, formatting, file generation, DB backups, 60+ `os.Exit` calls, and production-compiled test helpers |

---

## 2. Duplicated & Parallel Implementations

| Duplicated Mechanism | Competing Implementations | Cost |
|---|---|---|
| **Parent-Entity Auto-Reopen (3x)** | `cascade_reopen.go:cascadeParentReopens` · `aggregate_mutation_coordinator.go:RefreshFeatureAndEpic` · `task_service_transition.go:legacyMaybeReopenParentFeature` | Bugfixes to reopen target resolution (`resolveReopenTarget` vs `resolveReopenTargetTx`) must be applied in 3 places |
| **Task Transition & Progress Rollup (2x)** | Atomic `AggregateMutationCoordinator` TX path vs. non-atomic `legacyTaskTransition` fallback (`task_service_transition.go:130-206`) | Dual testing and divergent consistency guarantees |
| **Child Enumeration (2x)** | `PlanHierarchyService.DescribeChildren` (1 set-oriented SQL query) vs. `CascadeService.DescribeDispatchableChildren` (N+1 `GetTaskDependencies`) | Performance & behavior drift between `shark plan`/`next` and `runner` |
| **Runner Outcome & Transcript Paths (2x)** | Structured `gate_result_v1` (`controller_gate.go` + `gatepersist`) vs. legacy `RECOMMENDED OUTCOME:` text parsing (`applyLegacyResult`); dual transcript naming & harness resolution | `internal/runner/` spans 59 production files (13,294 LOC) with intertwined routed and legacy branches |
| **History Tables (2x)** | Polymorphic `entity_history` vs. legacy `task_history` (still read/written by `task`, `epic`, `feature`, `templateenrich`, `sprint/analytics`) | `sprint/analytics.go` explicitly cannot compute cycle time for non-task entities because it reads `task_history` |
| **HTTP Update Endpoints (2x)** | `PATCH /api/v1/{epics,features,tasks}/{key}` vs. `PATCH /api/v1/viewer/{epics,features,tasks}/{key}` (divergent fields: viewer supports `size`/`clear_size`/`priority`, core REST does not) | Schema drift between REST API and viewer UI |
| **Cross-Package Constants (3x)** | `sharkdata/embed.go` copies `includeRegexp` & `expectedWorkflowFiles`; `workercontrol` copies `gateresult` byte bounds & secret patterns; `routing/frozen_bundle.go` & `runner/controller_route_render.go` duplicate `ParseHarnessPermissions` | Silent divergence risk when bounds or regexes change |
| **Database Config Loaders (2x)** | `internal/dbinit/init.go` and `internal/cli/db_helper.go` both parse `.sharkconfig.json` `"database"` + `os.ExpandEnv` | Drift risk (e.g., `"local"` backend handling) |

---

## 3. Tightly Coupled Components & Boundary Violations

- **`internal/cli/commands` (fan-out = 35 packages, 38,024 LOC):** Directly imports `internal/db` (for `db.BackupDatabase` in `epic_helpers.go`), `internal/fileops`, `internal/templates`, `internal/runner`, `internal/routing`, and `internal/gatepersist` alongside services.
- **Concrete Repository & SQL Leakage:** `internal/services/sprint_service.go:3337` instantiates `repository.NewTaskRepository(s.db)` directly; `internal/taskcreation/creator.go:26-41,331-334` takes concrete `*repository.*` pointers and executes raw `INSERT INTO task_history` SQL.
- **Process-Global Mutable State:** 4 `unsafe.Pointer` singleton containers in `internal/cli/*_global.go`, global workflow caches in `internal/config/workflow/parser.go:17-25`, global template engine in `internal/templates/orchestrator_renderer.go:40-59`, and mutable command hook vars in `next_adapters.go` / `plan.go` restrict parallel test execution across packages.
- **Untyped `any` Schema Fields in `internal/routing/types.go`:** `HarnessDescriptor.Permissions` and `VersionConstraints` are typed as `any`, forcing runtime map-parsing helpers across packages.

---

## 4. Testing Gaps & Fragility

Despite an impressive **2.14x overall test-to-production LOC ratio** (333,951 test LOC / 156,059 prod LOC), specific blind spots exist:

| Gap | Evidence | Risk |
|---|---|---|
| **Zero-test packages** | `internal/repository/worksession` (615 LOC), `internal/searchindex` (205 LOC), `internal/repository/document` (145 LOC), `internal/progress` (101 LOC), `internal/config/validation` (28 LOC), `internal/api/transitionerror` (26 LOC) | `worksession` and `document` rely only on indirect root `internal/repository/*_test.go` coupled to shared `test.GetTestDB()` |
| **`os.Exit` blocks unit testing** | 60+ `os.Exit(...)` calls in `internal/cli/commands/` | Handlers cannot be unit-tested in-process without subprocess hacks |
| **Test helpers in production code** | `internal/cli/commands/idea.go` compiles `convertIdeaTo*` and `ideaConvertRepo` (hardcoded `"T-E10-F02-005"`) into the `shark` binary | Dead production code and confusing maintenance surface |
| **Stale analytics TODO** | `internal/repository/worksession/repository.go:500-650` hardcodes `MedianDuration = AverageDuration` (`// TODO`) and ignores non-task entity sessions added in schema v26 | Incorrect metrics for epic/feature/non-task work sessions |
| **Release workflow serialized tests** | `.github/workflows/release.yml:39` runs `go test -v -p=1 ./...` (serial) with a 10-minute timeout (whereas `ci.yml` allows 25 minutes parallel) | Release pipeline timeout risk as the 1,065-file test suite grows |

---

## 5. Documentation & Manual Process Debt

- **Stale `docs/architecture/` Baseline:** Existing architecture docs (`SYSTEM_DESIGN.md`, `architecture-overview.md`, `tech-stack.md`, `integration-map.md`, `file-system.md`) predate or lag behind E38–E42 (Question lifecycle, Multi-Harness Routing, GateResult v1, Viewer Mutation/Edit APIs, Schema v36), making this fresh brownfield documentation suite essential.
- **No Automated Log Rotation / Cleanup:** Developers must manually delete `./shark.log` (145.9 MB) and stray root test binaries (~243 MB).
- **Manual `schemaHealthQuery` Synchronization:** Adding a new table or column requires manually updating `CurrentSchemaVersion`, `runMigrations`, and potentially `schemaHealthQuery` (which currently validates only 5 structural checks).

---

## Related Documents

- [Technical Debt Summary](summary.md)
- [Code Metrics](../analysis/code-metrics.md)
- [Complexity Analysis](../analysis/complexity-analysis.md)
- [Remediation Plan](remediation-plan.md)
