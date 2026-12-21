# Deployment Architecture Diagram

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:54:00-06:00

Shark has **no container orchestration or Kubernetes manifests** — it is deployed as native multi-platform binaries (`shark`, plus optional `server`, `dbdump`, `dbrestore`) running on developer workstations and CI runners, optionally backed by Turso cloud SQLite.

```mermaid
flowchart TB
    subgraph Workstation["Developer Workstation / CI Runner (Linux / macOS / Windows)"]
        SHARK_BIN["shark CLI Binary<br/>(cmd/shark + embedded shark-data + viewer.html)"]
        WEB_SRV["Loopback HTTP Server<br/>(shark web 127.0.0.1:7777-7790<br/>or cmd/server 127.0.0.1:8080)"]
        BROWSER["Local Web Browser<br/>(Loads SPA from 127.0.0.1)"]
        LOCAL_DB[("Local SQLite DB<br/>shark-tasks.db + WAL/SHM<br/>+ .shark-backups/")]
        WT["Git Repo & Worktrees<br/>(docs/plan/, .shark/runs/,<br/>.shark-run-worktrees/)"]
        AGENT_CLIS["Local AI Harness CLIs<br/>(claude / codex / copilot)"]
    end

    subgraph CloudOptional["Optional External Services"]
        TURSO[("Turso Cloud (libSQL)<br/>libsql://... + TURSO_AUTH_TOKEN")]
        CDN["jsDelivr CDN<br/>(marked, mermaid@10, svg-pan-zoom)"]
        OTLP["OTLP gRPC Collector<br/>(localhost:4317 or remote, insecure gRPC)"]
        LLM["LLM Provider APIs<br/>(Anthropic / OpenAI / GitHub)"]
    end

    SHARK_BIN --> LOCAL_DB
    SHARK_BIN -.->|"if backend=turso"| TURSO
    SHARK_BIN --> WT
    SHARK_BIN -->|"os/exec Setpgid"| AGENT_CLIS
    SHARK_BIN -.->|"optional OTel"| OTLP
    AGENT_CLIS --> LLM

    BROWSER -->|"HTTP JSON"| WEB_SRV
    BROWSER -.->|"External CDN scripts"| CDN
    WEB_SRV --> LOCAL_DB
    WEB_SRV -.->|"if backend=turso"| TURSO
    WEB_SRV --> WT
```
