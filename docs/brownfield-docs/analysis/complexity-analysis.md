# Complexity Analysis

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:02:00-06:00

Quantitative complexity metrics were extracted across all **5,849 production Go functions** using Go's `go/ast` parser and compared against the repository's own quality limits (`.golangci-limits.yml`: `funlen <= 50` lines, `gocyclo <= 10`; `scripts/check_file_length.go`: `<= 500` lines per file).

---

## 1. Quality Gate Compliance Summary

| Threshold | Count of Violations | % of Total (5,849 funcs / 689 files) | Repo Policy |
|---|---:|---:|---|
| Functions with Cyclomatic Complexity `C > 10` | **211** | 3.6% | `.golangci-limits.yml` (`gocyclo: 10`, new files since `4745edab`) |
| Functions with Cyclomatic Complexity `C > 20` | **48** | 0.8% | High-risk refactor targets |
| Functions with Length `L > 50` lines | **275** | 4.7% | `.golangci-limits.yml` (`funlen: 50`) |
| Functions with Length `L > 100` lines | **54** | 0.9% | High-risk refactor targets |
| Functions with Nesting Depth `N >= 5` | **19** | 0.3% | Deep control-flow targets |
| Production Go files `> 500` LOC | **32** | 4.6% | `scripts/check_file_length.go` (500-LOC cap) |
| Production Go files `> 1,000` LOC | **8** | 1.2% | God files |

*Interpretation:* Over **95% of production functions** already comply with the strict `funlen <= 50` and `gocyclo <= 10` gates — complexity debt is **heavily concentrated** in a small set of ~15 legacy god files.

---

## 2. God Files & Oversized Modules (Top 15 by LOC)

| Rank | File | LOC | Peak Function (`C` / `L` / `N`) | Architectural Role & Smell |
|---:|---|---:|---|---|
| 1 | `internal/viewer/assets/viewer.html` | **8,841** | 314 KB single-file SPA | Monolithic CSS + HTML + vanilla JS; no modules or HTML sanitizer |
| 2 | `internal/db/db.go` | **5,379** | `runPreQuestionMigrations` (C=81, L=416) | Mixes schema DDL, connection pool, view builders, and 36 versions of migrations |
| 3 | `internal/services/sprint_service.go` | **3,941** | `BulkAddToSprint` (C=42, L=213) | 8 sprint subdomains in one file + direct concrete `TaskRepository` instantiation |
| 4 | `internal/services/viewer_service.go` | **2,867** | `Hierarchy` (C=45, L=281, N=5) | 16+ repository interfaces; mixes hierarchy, tag filter, file security, folder browse |
| 5 | `internal/sharkdata/embed.go` | **1,553** | `extractWorkflowRefs` (C=16, N=6) | Embedding + lifecycle + 8 untyped YAML validators |
| 6 | `internal/db/migrate.go` | **1,493** | `migrateTasksStatusConstraint` (L=186, C=19) | Legacy `*_old` table-rebuild & FK-repair migrations |
| 7 | `internal/cli/commands/helpers.go` | **1,077** | `ParseScope` (C=34, L=177) | Catch-all CLI parsing, JSON shaping, size helpers, `os.Exit` error handler |
| 8 | `internal/cli/commands/epic_helpers.go` | **1,065** | `performEpicUpdate` (C=32, L=128) | Presentation DTOs + direct file writes + DB backups + ~29 `os.Exit` calls |
| 9 | `internal/cli/commands/idea.go` | **1,007** | Commands + converters + test helpers | Contains production-compiled test stubs (`"T-E10-F02-005"`) |
| 10 | `internal/cli/services_global.go` | **913** | Global container + service factories | Monolithic CLI DI wiring with `unsafe.Pointer` |
| 11 | `internal/cli/commands/plan.go` | **899** | Multi-mode `shark plan` dispatcher | Portfolio, sprint, standalone, and keyed preview dispatch in one file |
| 12 | `internal/workflow/service.go` | **794** | Centralized workflow service | High fan-in (10) facade over workflow configs |
| 13 | `internal/services/sprint_analytics_service.go` | **692** | `GetSummary` (C=37, L=217) | Complex velocity & burndown aggregations |
| 14 | `internal/cli/commands/task_deps.go` | **680** | Dependency tree CLI commands | Formatting + traversal mixed in CLI layer |
| 15 | `internal/cli/commands/bug.go` | **656** | Bug CLI subcommands | Subcommands + flag globals + formatting |

---

## 3. Top 15 Functions by Cyclomatic Complexity

| Rank | Complexity (`C`) | Lines (`L`) | Max Nesting (`N`) | Location | Function |
|---:|---:|---:|---:|---|---|
| 1 | **81** | 416 | 2 | `internal/db/db.go:735` | `runPreQuestionMigrations` |
| 2 | **59** | 207 | 5 | `internal/cli/commands/task_resume.go:91` | `printResumeContext` |
| 3 | **55** | 94 | 5 | `internal/db/migrate_slug_backfill.go:482` | `extractFeatureSlugFromPath` |
| 4 | **48** | 124 | 4 | `internal/db/migrate_slug_backfill.go:313` | `extractEpicSlugFromPath` |
| 5 | **48** | 274 | 3 | `internal/db/migrate_slug_backfill.go:31` | `BackfillSlugsFromFilePaths` |
| 6 | **45** | 281 | 5 | `internal/services/viewer_service.go:1177` | `(*ViewerService).Hierarchy` |
| 7 | **43** | 145 | 2 | `internal/services/recent_service.go:100` | `(*RecentService).ListRecent` |
| 8 | **42** | 285 | 4 | `internal/taskcreation/creator.go:124` | `(*Creator).CreateTask` |
| 9 | **42** | 213 | 4 | `internal/services/sprint_service.go:2397` | `(*SprintService).BulkAddToSprint` |
| 10 | **39** | 211 | 4 | `internal/services/sprint_service.go:838` | `(*SprintService).AddEntityToSprint` |
| 11 | **38** | 189 | 5 | `internal/services/sprint_service.go:2720` | `(*SprintService).CloseSprintWithCarryover` |
| 12 | **37** | 217 | 4 | `internal/services/sprint_analytics_service.go:300` | `(*SprintAnalyticsService).GetSummary` |
| 13 | **34** | 177 | 3 | `internal/cli/commands/helpers.go:396` | `(*scopeInterpreterImpl).ParseScope` |
| 14 | **34** | 140 | 4 | `internal/services/viewer_service.go:2345` | `(*ViewerService).FeatureTasks` |
| 15 | **34** | 234 | 3 | `internal/services/cascade_reopen.go:183` | `cascadeParentReopens` |

---

## 4. Deeply Nested Logic (`MaxNesting >= 5`)

| Nesting (`N`) | Complexity (`C`) | Lines (`L`) | Location | Function |
|---:|---:|---:|---|---|
| **6** | 10 | 69 | `internal/services/viewer_service.go:2525` | `(*ViewerService).WorkflowMeta` |
| **6** | 16 | 46 | `internal/sharkdata/embed.go:533` | `extractWorkflowRefs` |
| **6** | 8 | 19 | `internal/sharkdata/embed.go:1324` | `collectPromptRefsFromNode` |
| **6** | 21 | 62 | `internal/projectroot/projectroot.go:52` | `FindProjectRootFrom` |
| **6** | 21 | 98 | `internal/cli/commands/epic_helpers.go:284` | `renderEpicAggregationSpecific` |
| **5** | 59 | 207 | `internal/cli/commands/task_resume.go:91` | `printResumeContext` |
| **5** | 55 | 94 | `internal/db/migrate_slug_backfill.go:482` | `extractFeatureSlugFromPath` |
| **5** | 45 | 281 | `internal/services/viewer_service.go:1177` | `(*ViewerService).Hierarchy` |
| **5** | 38 | 189 | `internal/services/sprint_service.go:2720` | `(*SprintService).CloseSprintWithCarryover` |
| **5** | 31 | 100 | `internal/services/viewer_service.go:2234` | `(*ViewerService).resolveFilePath` |

---

## 5. High-Risk Hotspots (Complex × Frequently Referenced)

Combining high cyclomatic complexity / file size with architectural centrality (fan-in / blast radius) isolates **four primary modernization hotspots**:

1. **`internal/db/db.go`** (`fan-in = 8`, 5,379 LOC, C=81): Touched by every schema feature; breaks startup latency on Turso and blocks clean DDL evolution.
2. **`internal/services/sprint_service.go` & `viewer_service.go`** (`internal/services` `fan-in = 10`, `fan-out = 32`, 6,808 LOC combined): Core business/UI hubs carrying both the highest complexity and active non-atomic mutation bugs.
3. **`internal/cli/commands/{helpers,epic_helpers,idea}.go` & `internal/cli/services_global.go`** (`fan-out = 35` / `23`, 4,062 LOC combined): Coupling bottleneck preventing clean unit testing and error-path telemetry flushing.
4. **`internal/viewer/assets/viewer.html`** (8,841 LOC): Front-end monolith combining highest maintenance friction with the Critical Stored XSS finding.

---

## Related Documents

- [Code Metrics](code-metrics.md)
- [Maintenance Burden](../technical-debt/maintenance-burden.md)
- [Component Migration Order](../migration/component-order.md)
