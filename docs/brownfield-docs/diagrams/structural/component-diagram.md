# Structural Component Diagram

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:52:00-06:00

System-level component architecture showing all major Go subsystems, embedded bundles, and external runtime dependencies. See also: [System Overview](../../architecture/system-overview.md) and [Components](../../architecture/components.md).

```mermaid
flowchart TB
    subgraph Clients["Clients & Host Coordinators"]
        DEV["Developer Terminal"]
        BROWSER["Web Browser"]
        RIDER["Host AI Coordinator<br/>(Shark Rider / Shark Attack)"]
    end

    subgraph Binaries["Compiled Go Binaries"]
        SHARK["shark CLI (cmd/shark)"]
        SERVER["HTTP Server (cmd/server / shark web)"]
        DBTOOLS["dbdump & dbrestore"]
    end

    subgraph Presentation["Presentation Layer"]
        CLICMD["internal/cli + commands (205 cmds)"]
        REST["internal/api (REST CRUD)"]
        VAPI["internal/api/viewer (Viewer + Edit)"]
        VSPA["internal/viewer (Embedded 8.8k LOC SPA)"]
    end

    subgraph Execution["Autonomous Execution & Routing"]
        RUNNER["internal/runner (RunController + Dispatchers)"]
        ROUTING["internal/routing + inventory (7-Level Resolver)"]
        GATE["internal/gatepersist + gateresult + gaterun"]
        ATTEST["internal/attemptjournal + inlineattest + workercontrol"]
    end

    subgraph Core["Business Services & Workflow Engine"]
        SVC["internal/services (Entity, Task, Sprint, Question, Viewer)"]
        WF["internal/workflow + config/workflow + config/action"]
        TMPL["internal/templates + sharkdata (Embedded Bundle)"]
    end

    subgraph Persistence["Persistence & Telemetry"]
        REPOS["internal/repository/* (25 Subpackages)"]
        DB["internal/db + dbinit (Schema v36)"]
        OBS["internal/observability (OTel + slog)"]
    end

    subgraph External["Storage & External Tools"]
        SQLITE[("Local SQLite (WAL)")]
        TURSO[("Turso Cloud (libSQL)")]
        FS["Project Filesystem & Git Worktrees"]
        CLIS["AI CLIs (claude, codex, copilot)"]
    end

    DEV --> SHARK
    RIDER --> SHARK
    BROWSER --> SERVER
    SHARK --> CLICMD
    SERVER --> VSPA
    SERVER --> REST
    SERVER --> VAPI
    CLICMD --> SERVER

    CLICMD --> RUNNER
    CLICMD --> SVC
    REST --> SVC
    VAPI --> SVC

    RUNNER --> ROUTING
    RUNNER --> GATE
    RUNNER --> ATTEST
    RUNNER --> SVC
    RUNNER --> CLIS
    RUNNER --> FS
    GATE --> SVC

    SVC --> WF
    SVC --> TMPL
    SVC --> REPOS
    SVC --> FS
    REPOS --> DB
    DB --> SQLITE
    DB --> TURSO
    DBTOOLS --> SQLITE
    DBTOOLS --> TURSO

    CLICMD --> OBS
    SERVER --> OBS
```
