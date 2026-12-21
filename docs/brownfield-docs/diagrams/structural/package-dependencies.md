# Package Dependency Graph

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:52:00-06:00

Topological dependency graph across Shark's **93 Go packages** (`0` circular dependencies, **15 dependency depth layers**). Numbers in parentheses denote `(fan-in / fan-out)` measured directly from `go list -json ./...`. See also: [Dependencies](../../architecture/dependencies.md).

```mermaid
flowchart TD
    CMD_SHARK["cmd/shark (0/4)"] --> CLI_CMD["internal/cli/commands (1/35)"]
    CMD_SHARK --> CLI["internal/cli (3/23)"]
    CMD_SHARK --> REPOERR["internal/repository/repoerr (15/0)"]

    CMD_SRV["cmd/server (0/4)"] --> VSRV["internal/viewer/server (2/21)"]
    CMD_SRV --> OBS["internal/observability (2/1)"]
    CMD_SRV --> CFG["internal/config (17/6)"]

    CLI_CMD --> CLI
    CLI_CMD --> SVC["internal/services (10/32)"]
    CLI_CMD --> RUNNER["internal/runner (3/16)"]
    CLI_CMD --> ROUTING["internal/routing (4/1)"]
    CLI_CMD --> GATEP["internal/gatepersist (3/6)"]
    CLI_CMD --> VSRV

    VSRV --> API["internal/api (2/4)"]
    VSRV --> VAPI["internal/api/viewer (1/5)"]
    VSRV --> VIEWER["internal/viewer (1/0)"]
    VSRV --> SVC
    VSRV --> DBINIT["internal/dbinit (2/4)"]

    CLI --> SVC
    CLI --> DBINIT
    CLI --> REPO["internal/repository (10/22)"]
    CLI --> WF["internal/workflow (10/4)"]
    CLI --> OBS

    API --> SVC
    VAPI --> SVC

    RUNNER --> ROUTING
    RUNNER --> GATEP
    RUNNER --> SVC
    RUNNER --> GATERES["internal/gateresult (6/1)"]
    RUNNER --> ATTJ["internal/attemptjournal (3/0)"]
    RUNNER --> ATTEST["internal/inlineattest (2/0)"]
    RUNNER --> WCTRL["internal/workercontrol (2/0)"]
    RUNNER --> GITUTIL["internal/gitutil (3/0)"]

    GATEP --> SVC
    GATEP --> GATERES
    GATEP --> GATERUN["internal/gaterun (3/0)"]

    SVC --> WF
    SVC --> REPO
    SVC --> TMPL["internal/templates (7/2)"]
    SVC --> TASKCR["internal/taskcreation (4/8)"]
    SVC --> STATUS["internal/status (3/4)"]
    SVC --> KEYS["internal/keys (11/1)"]
    SVC --> MODELS["internal/models (44/0)"]
    SVC --> SHARKDATA["internal/sharkdata (5/0)"]

    TASKCR --> REPO
    STATUS --> REPO
    WF --> CFG
    TMPL --> SHARKDATA
    CFG --> CFGW["internal/config/workflow (4/5)"]
    CFG --> CFGA["internal/config/action (5/3)"]
    CFG --> SHARKDATA

    DBINIT --> DB["internal/db (8/2)"]
    DBINIT --> REPO
    REPO --> SUBREPOS["internal/repository/* (25 subpkgs)"]
    SUBREPOS --> DBCONN["internal/repository/dbconn (23/0)"]
    SUBREPOS --> REPOERR
    SUBREPOS --> MODELS
    DB --> SEARCHIDX["internal/searchindex (2/1)"]
```
