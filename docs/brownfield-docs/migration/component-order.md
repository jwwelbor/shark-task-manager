# Component Modernization & Migration Sequence

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:05:00-06:00

Under the **`modernize`** initiative posture, Shark Task Manager does **not** require a ground-up rewrite — its 15-layer acyclic Go package graph, consumer-side narrow interfaces, and 2.14x test-to-production ratio make incremental, bottom-up modernization low-risk. This document defines the dependency-ordered sequence for refactoring and upgrading subsystems safely.

---

## 1. Dependency Chain Governing Modernization Order

```mermaid
flowchart LR
    W0["Wave 0: Security & Leaf Fixes<br/>(viewer.html XSS/CDN, CORS/CSRF,<br/>EditService allowlist, main.go cleanup,<br/>log rotation, deps)"]
    W1["Wave 1: Leaf Contracts & Shared Primitives<br/>(models, keys, fileops, shared constants,<br/>atomic.Pointer singletons)"]
    W2["Wave 2: Persistence & Schema v37+<br/>(db.go split, cascade triggers,<br/>retire task_history, repoerr uniformity)"]
    W3["Wave 3: Core Services Consolidation<br/>(SprintService & ViewerService split,<br/>retire legacyTaskTransition & CascadeService,<br/>atomic mutations)"]
    W4["Wave 4: Runner, Routing & Shark-Data<br/>(sharkdata/embed.go split,<br/>typed routing permissions,<br/>legacy outcome deprecation)"]
    W5["Wave 5: CLI & HTTP API Unification<br/>(remove 60+ os.Exit, epic_helpers/idea split,<br/>full /api/v1/ parity, unified PATCH)"]
    W6["Wave 6: Web Viewer SPA Modularization<br/>(decompose 8,841-LOC viewer.html<br/>into ES modules + Playwright E2E)"]

    W0 --> W1
    W1 --> W2
    W2 --> W3
    W1 --> W4
    W3 --> W5
    W4 --> W5
    W5 --> W6
```

---

## 2. Independent vs. Dependent Modernization Tracks

### Components That Can Be Modernized Immediately (Zero Upstream Dependencies)
- **Web Viewer Security Containment** (`internal/viewer/assets/viewer.html`, `internal/api/viewer/cors.go`, `internal/services/edit_service.go`, `internal/viewer/server/server.go`) — self-contained presentation/security boundary.
- **Observability & CLI Entrypoint Cleanup** (`cmd/shark/main.go`, `internal/observability/logger.go`, `provider.go`, `file_jsonl_exporter.go`) — leaf telemetry and process-exit wrapper.
- **Go Dependency Upgrades & CI Hardening** (`go.mod`, `.github/workflows/ci.yml`, `.goreleaser.yml`) — drop-in minor upgrades plus `govulncheck`.
- **`internal/sharkdata/embed.go` Decomposition** (`fan-out = 0`) — zero internal dependencies; can be split into cohesive validator files without touching callers.
- **`internal/cli/*_global.go` `unsafe.Pointer → atomic.Pointer[T]`** — internal implementation change preserving all `cli.Get*` signatures.

### Components Strictly Ordered by Dependency Chain
1. **`internal/db` & `internal/repository/*` MUST precede `internal/services` consolidation:** Retiring `task_history` and fixing missing cascade triggers/views (`viewer_task_relationships`) unblocks unifying `SprintAnalyticsService`, `TaskService`, and `AggregateMutationCoordinator`.
2. **`internal/services` decomposition MUST precede `internal/cli/commands` & `internal/api` cleanup:** Extracting `EpicService` file/backup operations out of `epic_helpers.go`, fixing non-atomic `SprintService` writes, and converging update DTOs gives CLI and HTTP handlers stable contracts.
3. **HTTP API unification MUST precede `viewer.html` modularization:** Converging `/api/v1/` and `/api/v1/viewer/` schemas ensures the modularized SPA builds against the final API contract rather than duplicating legacy viewer mutation routes. *(Superseded 2026-12-21 by [E45 epic.md](../../plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md): non-viewer `/api/v1/` CRUD parity is deferred to `I-2026-12-21-01`, so `E45` modularizes `viewer.html` directly against the stable `/api/v1/viewer/*` and `/api/v1/edit/file` contracts.)*

---

## 3. Detailed Wave Breakdown & Rationale

| Wave | Target Components | Concrete Scope | Rationale & Safety Property |
|---|---|---|---|
| **Wave 0** | `viewer.html`, `api/viewer/cors.go`, `edit_service.go`, `viewer/server/server.go`, `cmd/shark/main.go`, `observability/`, `go.mod` | Close Critical XSS/CSRF/file-scope vulns; vendor CDN scripts; fix `cli.Execute()` cleanup leak; add log rotation; bump `sqlite`/`otel`/`libsql` | Eliminates all actively exploitable local security risks and operational log bloat in week 1 without altering domain schemas |
| **Wave 1** | `internal/keys`, `internal/fileops`, `internal/cli/*_global.go`, `internal/services/task_service.go` | Add `TD-###`/`I-*` to `KeyService.Parse`; add `ProjectRoot` containment to `fileops`; swap `unsafe.Pointer` → `atomic.Pointer[T]`; fix `TaskService` setter ordering bug; extract shared `gateresult`/`workercontrol` bounds | Hardens Layer 0–1 foundations before touching database or service monoliths |
| **Wave 2** | `internal/db/db.go` (5,379 LOC), `migrate.go` (1,493 LOC), `dbinit/`, `repository/{task,sprint,worksession,document}` | Schema v37 cascade triggers + `change_cards` FK `ON DELETE`; migrate remaining `task_history` consumers to `entity_history`; split baseline DDL from ordered versioned migrations; unify `dbinit` & `cli/db_helper`; standardize `repoerr` | Removes the highest-complexity hotspot (`C=81`) and fixes silent orphan-row data integrity defects |
| **Wave 3** | `internal/services/{sprint_service,viewer_service,cascade_reopen,cascade_service,task_service_transition}.go`, `taskcreation/creator.go` | Split `SprintService` (3,941 LOC) into 4 cohesive services and `ViewerService` (2,867 LOC) into 3; remove `legacyTaskTransition`, duplicate parent-reopen paths, and N+1 `CascadeService`; replace hardcoded `"completed"`/`"ready_for_review"` literals; make sprint shift/carryover/force-claim/tech-debt atomic | Eliminates all service god-files and dual-path maintenance overhead while keeping all existing service unit tests green |
| **Wave 4** | `internal/sharkdata/embed.go` (1,553 LOC), `internal/routing/types.go`, `internal/runner/` | Split `embed.go` validators; strongly type `HarnessDescriptor.Permissions`/`VersionConstraints`; deprecate legacy runner text outcome path once all embedded/project workflows declare `gate_result_v1` | Simplifies the 59-file runner and removes untyped `any` schema parsing |
| **Wave 5** | `internal/cli/commands/{helpers,epic_helpers,idea}.go`, `internal/api/`, `cmd/server/main.go` | Replace 60+ `os.Exit` calls with returned typed errors; strip production test helpers from `idea.go`; align `cmd/server` with `InitProviderWithRoot`; add `/api/v1/` CRUD for `bug`, `change`, `tech_debt`, `idea`, `sprint` with strict JSON decoding | Achieves full API parity, 100% testable CLI handlers, and clean separation between presentation and persistence |
| **Wave 6** | `internal/viewer/assets/viewer.html` (8,841 LOC) | Split CSS/JS into modular ES files embedded via `//go:embed assets/*`; wire Playwright E2E regression suite (`playwright.config.js`) | Removes the last >1,000-LOC monolith while retaining Shark's zero-CDN single-binary distribution |

---

## Related Documents

- [Test Specifications](test-specifications.md)
- [Validation Criteria](validation-criteria.md)
- [Remediation Plan](../technical-debt/remediation-plan.md)
- [Package Dependency Graph](../diagrams/structural/package-dependencies.md)
