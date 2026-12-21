# Environment Topology

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:54:00-06:00

Shark operates across four distinct operational environments configured via `.sharkconfig.json` and environment variables (`SHARK_DB_*`, `TURSO_AUTH_TOKEN`, `SHARK_OTEL_*`, `PM_*`).

```mermaid
flowchart LR
    subgraph LocalDev["1. Local Development (Default)"]
        LD_CFG[".sharkconfig.json<br/>backend: sqlite (default)<br/>shark-tasks.db (WAL + IMMEDIATE)"]
        LD_AIR[".air.toml hot-reload<br/>or make shark / make test"]
        LD_BAK[".shark-backups/ (daily, keep 7)"]
    end

    subgraph CloudShared["2. Shared Team / Turso Cloud"]
        TC_CFG[".sharkconfig.json<br/>backend: $SHARK_DB_BACKEND (turso)<br/>url: $SHARK_DB_URL<br/>auth_token_file / TURSO_AUTH_TOKEN<br/>skip_migrations: true (recommended)"]
        TC_DB[("Turso libSQL Cloud DB")]
        TC_SYNC["cmd/dbdump & cmd/dbrestore<br/>(Snapshot / Restore)"]
    end

    subgraph BenchEval["3. Benchmark & Replay (bench/ — E40)"]
        BE_FIX["bench/fixture-repo & fixture-py<br/>Isolated temp SQLite & git worktrees"]
        BE_PROF["bench/profiles & FrozenPlanBundle<br/>(Deterministic route-plan/v1)"]
        BE_TEST["make test-bench<br/>(-tags=benchcontracts, 103 test files)"]
    end

    subgraph CIEnv["4. GitHub Actions CI & Release"]
        CI_MAT["Linux / macOS / Windows Runners<br/>Isolated per-test SQLite DBs<br/>(test.NewIsolatedTestDB)"]
        CI_REL["GoReleaser Draft Releases<br/>Homebrew & Scoop Distribution"]
    end

    LocalDev -.->|"dbdump / dbrestore"| CloudShared
    LocalDev -->|"Push / PR"| CIEnv
    BenchEval -->|"make test-bench"| CIEnv
```
