# Request Flow Diagrams (CLI & HTTP)

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:54:00-06:00

## 1. CLI Command Request Pipeline (`cmd/shark`)

```mermaid
flowchart LR
    A["CLI Invocation<br/>shark <cmd> [args] [--json] [--field]"] --> B["cmd/shark/main.go<br/>cli.SetVersion() -> RootCmd.Execute()"]
    B --> C["PersistentPreRunE (internal/cli/root.go)<br/>Load .sharkconfig.json + Viper PM_* + SHARK_OUTPUT<br/>Init OTel & slog logger"]
    C --> D["Command Handler (internal/cli/commands/*)<br/>Parse args & keys (internal/keys)"]
    D --> E["Global Service Locator (internal/cli/*_global.go)<br/>atomic/unsafe.Pointer -> sync.Once DB & Services"]
    E --> F["Service Layer (internal/services/*)<br/>Workflow validation, guards, transactions"]
    F --> G["Repository & DB (internal/repository/* -> dbconn.DB)"]
    G --> H{"Success or Error?"}
    H -->|Success| I["Output Pipeline<br/>--field -> OutputField (dot-path / envelope unwrap)<br/>--json -> OutputJSON (stdout)<br/>text -> pterm table/summary"]
    I --> J["PersistentPostRunE<br/>RecordCommandMetrics, ShutdownObservability, CloseDB"]
    H -->|Error| K["handleExecuteError (cmd/shark/main.go)<br/>Map to exit code 1/2/3/4 + ErrorJSON or stderr<br/>(DEFECT: skips cli.Execute() cleanup!)"]
```

---

## 2. HTTP API & Viewer Request Pipeline (`cmd/server` / `shark web`)

```mermaid
flowchart LR
    REQ["HTTP Request<br/>(Browser SPA or API Client)"] --> OTEL["otelhttp.NewHandler<br/>(HTTP tracing span)"]
    OTEL --> MUX["Go 1.22+ http.ServeMux<br/>(internal/viewer/server/server.go)"]

    MUX -->|"GET /{$}"| SPA["Embedded viewer.html<br/>(8,841-line SPA)"]
    MUX -->|"GET /health"| HLTH["DB PingContext<br/>(200 OK / 503)"]
    MUX -->|"/api/v1/{epics,features,tasks,questions}"| API["Core REST Handlers (internal/api)<br/>(No Auth, No CORS middleware)"]
    MUX -->|"/api/v1/viewer/* & /api/v1/edit/file"| CORS["WithLocalCORS<br/>(localhost / 127.0.0.1 any port)"]

    CORS --> VAPI["ViewerHandler / MutationHandler / EditHandler<br/>(2 MiB body cap, strict JSON on mutations)"]
    API --> SVC["ServiceContainer (internal/services)<br/>(Shared wired services)"]
    VAPI --> SVC
    SVC --> REPO["internal/repository/* -> SQLite/Turso"]
    SVC -->|"EditService / ViewerService"| FS["Project Filesystem<br/>(EvalSymlinks containment, atomic rename)"]
```
