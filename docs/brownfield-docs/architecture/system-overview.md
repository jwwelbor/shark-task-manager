# System Overview

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:42:00-06:00

## Architecture Style

**Shark Task Manager** is a **Layered Modular Monolith** implemented in Go (`go 1.25.0`, 93 internal/cmd packages, 156,059 production LOC) with a strict 15-layer acyclic internal package hierarchy (`Layer 0` pure models/primitives up to `Layer 14` `cmd/shark`). Two primary user-facing entry points — a Cobra CLI (`cmd/shark`) and a loopback HTTP API + embedded SPA viewer (`cmd/server` / `shark web`) — share the same `internal/services`, `internal/workflow`, `internal/repository`, and `internal/db` core.

Key architectural characteristics evident directly from the codebase:

1. **Data-Plane vs. Host-Orchestration Separation:** Shark owns entity state, route-based YAML workflows, claim leases, prompt assembly (`internal/templates` + `internal/sharkdata`), and quality-gate persistence (`internal/gatepersist`). External AI agent execution is performed either by Shark's built-in `RunController` (`internal/runner`) spawning subprocess CLIs (`claude`, `codex`, `copilot`) or by host-side coordinators (`skills/shark-rider`, `skills/shark-attack`) invoking `shark next <key> --json`.
2. **Polymorphic Entity Engine:** Epics, Features, Tasks, Bugs, Change-Cards, Tech-Debt, Questions, and Sprints share a unified `EntityService` (`internal/services/entity_service.go`), `EntityRegistry` (`internal/services/entity_registry.go`), and polymorphic persistence tables (`entity_notes`, `entity_history`, `entity_relationships`, `entity_documents`, `entity_tags`, `entity_claims`, `entity_search_fts`), though `Idea` and legacy `task_history` remain outside full unification.
3. **Config-Driven Route-Based Workflow 2.x:** Per-entity YAML workflows (`shark-data/workflow/*.yaml`, embedded via `//go:embed` in `internal/sharkdata/embed.go`) define statuses, `outcomes` (`pass`/`fail`/`blocked`), `rework_outcomes`, `result_contract` (`legacy` vs `gate_result_v1`), parking states, and orchestrator actions (`spawn_agent`, `cascade`, `advance_status`, `pause`, `archive`).
4. **Dual-Backend Raw SQL Persistence:** Zero ORM. All 25 repository subpackages under `internal/repository/` execute parameterized `database/sql` queries through `*dbconn.DB`, targeting either local pure-Go SQLite (`modernc.org/sqlite v1.47.0` with WAL + `IMMEDIATE` locking) or remote Turso/libSQL (`github.com/tursodatabase/libsql-client-go`).
5. **Zero-Build Single-File Web SPA:** `internal/viewer/assets/viewer.html` (8,841 LOC / 314 KB) is embedded into the Go binary via `//go:embed`, loading `marked`, `mermaid@10`, and `svg-pan-zoom@3.6.2` from `cdn.jsdelivr.net` at runtime.

---

## High-Level Component & Layer Topology

```mermaid
flowchart TB
    subgraph EntryPoints["Entry Points (cmd/)"]
        CLI["cmd/shark<br/>(Cobra CLI)"]
        SRV["cmd/server<br/>(Standalone HTTP Server)"]
        DBUTIL["cmd/dbdump & cmd/dbrestore<br/>(Turso/SQLite Backup Tools)"]
    end

    subgraph Presentation["Presentation Layer"]
        CLICMD["internal/cli + commands + scope<br/>(205 Cobra cmds, global locators)"]
        RESTAPI["internal/api<br/>(/api/v1/epics, features, tasks, questions)"]
        VIEWAPI["internal/api/viewer<br/>(/api/v1/viewer/*, /api/v1/edit/file)"]
        VIEWSRV["internal/viewer/server + assets<br/>(net/http ServeMux + viewer.html SPA)"]
    end

    subgraph Orchestration["Orchestration & Execution Layer"]
        RUNNER["internal/runner<br/>(RunController, worktrees, dispatchers)"]
        ROUTING["internal/routing + inventory<br/>(Multi-harness 7-level resolver, Gate A/B)"]
        GATES["internal/gatepersist + gateresult + gaterun<br/>(GateResult v1, atomic TX ingest)"]
        ATTEST["internal/attemptjournal + inlineattest + workercontrol<br/>(Dual flock, Ed25519 receipts, envelopes)"]
    end

    subgraph Services["Business Services & Workflow Core"]
        SVC["internal/services<br/>(EntityService, Task/Epic/Feature/Sprint/Question/Viewer)"]
        WF["internal/workflow + config/workflow + config/action"]
        TMPL["internal/templates + taskcreation + status + progress"]
        SHARKDATA["internal/sharkdata<br/>(//go:embed default_data/)"]
    end

    subgraph Data["Domain & Persistence Layer"]
        MODELS["internal/models + keys + slug + entitytype"]
        REPOS["internal/repository/* (25 subpackages)"]
        DB["internal/db + dbinit<br/>(Schema v36, SQLite/Turso drivers)"]
        OBS["internal/observability + config<br/>(OTel traces/metrics, slog, .sharkconfig.json)"]
    end

    subgraph External["External Runtime & Storage"]
        SQLITE[("Local SQLite<br/>shark-tasks.db (WAL)")]
        TURSO[("Turso Cloud<br/>libSQL HTTP/WS")]
        AGENTS["External AI CLIs<br/>(claude, codex, copilot)"]
        GIT["Git CLI & Worktrees<br/>(.shark-run-worktrees/)"]
        OTLP["OTLP Collector /<br/>shark.log / events.jsonl"]
    end

    CLI --> CLICMD
    SRV --> VIEWSRV
    CLICMD --> VIEWSRV
    VIEWSRV --> RESTAPI
    VIEWSRV --> VIEWAPI

    CLICMD --> RUNNER
    CLICMD --> SVC
    RESTAPI --> SVC
    VIEWAPI --> SVC

    RUNNER --> ROUTING
    RUNNER --> GATES
    RUNNER --> ATTEST
    RUNNER --> SVC
    RUNNER --> AGENTS
    RUNNER --> GIT
    GATES --> SVC

    SVC --> WF
    SVC --> TMPL
    SVC --> REPOS
    SVC --> MODELS
    TMPL --> SHARKDATA
    WF --> SHARKDATA

    REPOS --> DB
    DB --> SQLITE
    DB --> TURSO
    DBUTIL --> SQLITE
    DBUTIL --> TURSO

    CLICMD --> OBS
    VIEWSRV --> OBS
    OBS --> OTLP
```

---

## Deployment Topology

Shark is distributed as a **single statically/natively compiled CLI binary** (`shark`) — plus optional standalone `server`, `dbdump`, and `dbrestore` binaries — running directly on developer workstations or CI/CD runners with no required container orchestration or daemon infrastructure:

- **Developer Workstation (Primary Mode):**
  - `shark` CLI reads `.sharkconfig.json` from the project root (`internal/projectroot/projectroot.go`) and connects directly to local `shark-tasks.db` (SQLite WAL mode) or remote Turso cloud (`libsql://...`).
  - `shark web` (or standalone `cmd/server`) starts an ephemeral loopback HTTP server (`127.0.0.1:7777–7790` for `shark web`; `127.0.0.1:8080` or `$PORT` for `cmd/server`) serving the embedded SPA and REST/viewer endpoints.
  - `shark run <key>` orchestrates local AI CLI subprocesses (`claude`, `codex`, `copilot`), optionally isolating edits in Git worktrees under `.shark-run-worktrees/` and journaling attempts/transcripts under `.shark/runs/<run_id>/`.
- **Distribution Channels (`.goreleaser.yml`):**
  - Multi-platform binaries: `linux/amd64` (CGO=1), `linux/arm64` (CGO=1 cross-compiled), `darwin/amd64` & `darwin/arm64` (CGO=0), `windows/amd64` (CGO=0).
  - Packages: GitHub Release archives (`.tar.gz`/`.zip` + SHA256 `checksums.txt`), Linux `.deb` & `.rpm` (`nfpms`), Homebrew tap (`jwwelbor/homebrew-shark`), and Scoop bucket (`jwwelbor/scoop-shark`).

---

## Technology Choices & Rationale (Evident from Code)

| Decision | Chosen Technology | Evidence & Discernible Rationale |
|---|---|---|
| Pure-Go SQLite driver | `modernc.org/sqlite v1.47.0` | Enables CGO-free cross-compilation on macOS/Windows (`.goreleaser.yml:59-67`) while keeping zero external runtime dependencies. *(Note: `.goreleaser.yml` still sets `CGO_ENABLED=1` on Linux even though `modernc.org/sqlite` is pure Go — legacy artifact.)* |
| Cloud DB option | `libsql-client-go` | Allows teams to share a single Shark database over HTTPS/WebSocket via Turso without switching SQL dialect (`internal/db/turso_driver.go`). |
| Stdlib HTTP router | Go 1.22+ `http.ServeMux` | Eliminates third-party web framework bloat while supporting method + path-parameter routing (`GET /api/v1/epics/{key}`, `internal/api/epic_handler.go:47-53`). |
| Embedded content & UI | `//go:embed` (`internal/sharkdata`, `internal/viewer`) | Guarantees zero-config out-of-the-box workflows, agent personas, skills, and web viewer inside a single binary, with disk override layering (`overrides/` -> disk -> embedded). |
| Raw `database/sql` | No ORM | Full control over SQLite JSON aggregation views (`epic_display_data`, `task_display_data`), FTS5 virtual tables (`entity_search_fts`), partial unique indexes, and explicit `*sql.Tx` boundaries (`internal/repository/`). |
| OpenTelemetry + `slog` | `go.opentelemetry.io/otel v1.42.0`, stdlib `log/slog` | Vendor-neutral tracing/metrics (OTLP gRPC, stderr stdout, local `events.jsonl`) with structured logging isolated from `--json` stdout. |
| Pure-Go routing core | `internal/routing` (zero I/O) | Separates deterministic 7-level route resolution, digest verification, and Gate A static analysis from OS subprocess probing (`internal/routing/inventory/prober.go`) for deterministic replay and testing. |

---

## Key Architectural Decisions & Modernization Tensions

1. **Global Service Locator in CLI vs. Explicit DI in Services/Server:**
   - `internal/services`, `internal/runner`, `internal/gatepersist`, and `internal/viewer/server/wire.go` use clean constructor-based dependency injection with narrow consumer-side interfaces.
   - Conversely, `internal/cli/` wires commands via four process-global `unsafe.Pointer`-swapped singleton containers (`db_global.go`, `services_global.go`, `workflow_global.go`, `observability_global.go`), and `internal/cli/commands/` uses mutable package-level test seam vars (`next_adapters.go`, `plan.go`).
2. **Unified Polymorphic Core vs. Legacy Parallel Paths:**
   - Newer architecture (E21–E42) converged on `EntityService`, `entity_history`, `entity_notes`, `entity_relationships`, `gate_result_v1`, `AggregateMutationCoordinator`, and `PlanHierarchyService`.
   - Legacy code still runs alongside it: `task_history` dual-writes, `legacyTaskTransition` (non-atomic fallback), `CascadeService` (N+1 queries), legacy text outcome parsing in `runner`, and 3 separate parent-reopen implementations.
3. **Strict Modern Quality Gates Applied Incrementally:**
   - `.golangci-limits.yml` (`funlen: 50`, `gocyclo: 10`) and `scripts/check_file_length.go` (500-LOC cap) enforce high modularity on all newly touched files (since commit `4745edab`), leaving older monoliths (`db.go` 5,379 LOC, `sprint_service.go` 3,941 LOC, `viewer_service.go` 2,867 LOC, `viewer.html` 8,841 LOC) grandfathered until refactored.

---

## Related Documents

- [Components](components.md)
- [Dependencies](dependencies.md)
- [Design Patterns](patterns.md)
- [Component Diagram](../diagrams/structural/component-diagram.md)
- [Deployment Diagram](../diagrams/architecture/deployment-diagram.md)
